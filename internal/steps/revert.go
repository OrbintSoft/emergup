// SPDX-License-Identifier: GPL-3.0-or-later

package steps

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/OrbintSoft/emergup/internal/config"
	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/runner"
)

// catProgram prints a file, which a command run as root reads where only
// root can.
const catProgram = "cat"

// errNothingToUndo is the error of a revert that finds no upgrade to undo,
// and errUndoingTheRunning that of one whose upgrade installed the running
// kernel.
var (
	errNothingToUndo     = errors.New("there is nothing to undo")
	errUndoingTheRunning = errors.New("is the one the upgrade to undo installed")
)

// KernelRevert finds the running kernel and the upgrade to undo, and
// returns the plan of `emergup kernel revert`: the steps that cfg sets up,
// in the order it performs them. The upgrade to undo is that of the newest
// backup in the backup directory of the upgrade's backup step whose
// record names a new release, an upgrade stopped before the build passed
// over. The backups are root's alone, so their records are read as root;
// a pretend, whose RunDir is "", reads none and says that it would. It
// fails when there is no such upgrade, when the running kernel is the
// one the upgrade installed, on a bootloader step that cannot run
// (ErrBootloaderNotSetUp), and when it cannot find the running kernel's
// release or read the backups.
func KernelRevert(ctx context.Context, env pipeline.Env, cfg config.Config, options Options) (Plan, error) {
	release, err := runningRelease(ctx, env.Runner)
	if err != nil {
		return Plan{}, err
	}

	if err := checkBootloader(env, cfg.Kernel.Steps.Bootloader); err != nil {
		return Plan{}, err
	}

	var unread upgradeRecordFile

	revert := &kernelRevert{
		running: runningKernel{release: release, tree: "", pkg: "", unknown: ""}, backup: "", record: unread,
		listed: false,
	}
	revert.running.tree, revert.running.unknown = builtFrom(env.Root, release)

	backups := cfg.Kernel.Steps.Backup.BackupDir

	_, err = fs.Stat(env.Root, strings.TrimPrefix(backups, "/"))
	if errors.Is(err, fs.ErrNotExist) {
		return Plan{}, fmt.Errorf("%w: there is no %s", errNothingToUndo, backups)
	}

	if options.RunDir == "" {
		env.Printer.Info("would read, as root, the records of the backups in " + backups +
			", to undo the last upgrade that built a kernel")

		return revertPlan(env, cfg, revert), nil
	}

	dir, record, listed, err := lastUpgrade(ctx, env.Runner, backups)
	if err != nil {
		return Plan{}, err
	}

	if release == record.New.Release {
		return Plan{}, fmt.Errorf("the running kernel, %s, %w: boot another, such as %s, the one it started from, "+
			"and run emergup kernel revert again", release, errUndoingTheRunning, record.Running.Release)
	}

	env.Printer.Info("the upgrade to undo is the last one that built a kernel, from " + record.Running.Release +
		" to " + record.New.Release + ": its backup is in " + dir)

	if release != record.Running.Release {
		env.Printer.Notice("the running kernel, " + release + ", is not the one the upgrade started from: " +
			"the revert goes back to it")
	}

	revert.backup, revert.record, revert.listed = dir, record, listed

	return revertPlan(env, cfg, revert), nil
}

// kernelRevert is the revert that the steps of `emergup kernel revert`
// share: the running kernel, and the upgrade to undo, by the directory of
// its backup, the record there, and whether there is the listing of the
// files under the listed directories that install saved; a pretend, which
// reads no record, knows none of them.
type kernelRevert struct {
	running runningKernel
	backup  string
	record  upgradeRecordFile
	listed  bool
}

// revertPlan returns the plan of the revert, on the system of env, whose
// steps take the configuration of the upgrade's steps in cfg.
func revertPlan(env pipeline.Env, cfg config.Config, revert *kernelRevert) Plan {
	all := []pipeline.Step{
		revertSelectStep{config: cfg.Kernel.Steps.Select, revert: revert},
		revertModulesStep{config: cfg.Kernel.Steps.Modules, revert: revert},
		revertUninstallStep{listed: cfg.Kernel.Steps.Install.ListedDirs, revert: revert},
		revertBootloaderStep{config: cfg.Kernel.Steps.Bootloader, revert: revert},
	}

	return Plan{Steps: all, Failures: FailureScope{
		Conversation: nil,
		Directories:  func() []string { return treesOn(env.Root, revert.record.New.Tree, revert.running.tree) },
	}}
}

// runningTree returns the running kernel's tree, which must be in srcDir,
// where eselect kernel finds the trees; or "" and why it is not known or
// not there.
func (r *kernelRevert) runningTree() (string, string) {
	switch tree := r.running.tree; {
	case tree == "":
		return "", "the running kernel's tree is not known: " + r.running.unknown
	case path.Dir(tree) != srcDir:
		return "", "the running kernel's tree, " + tree + ", is not in " + srcDir +
			", where eselect kernel finds the trees"
	default:
		return tree, ""
	}
}

// eselectedTree returns the tree that eselect kernel names, "" for none.
func eselectedTree(root fs.FS) string {
	target, _ := linkTarget(root, eselectLink, "a tree")

	return target
}

// lastUpgrade returns the directory of the newest backup in backups whose
// record names a new release, that record, read as root, and whether the
// backup has the listing that install saved. The backups are named after
// the time they were made, so that the newest is the last by name; a
// directory named otherwise is not one.
func lastUpgrade(ctx context.Context, run runner.Runner, backups string,
) (string, upgradeRecordFile, bool, error) {
	var none upgradeRecordFile

	names, listed, err := backupsWithRecord(ctx, run, backups)
	if err != nil {
		return "", none, false, err
	}

	for _, name := range slices.Backward(names) {
		dir := path.Join(backups, name)

		record, err := readUpgradeRecord(ctx, run, path.Join(dir, upgradeRecord))
		if err != nil {
			return "", none, false, err
		}

		if record.New.Release != "" {
			return dir, record, slices.Contains(listed, name), nil
		}
	}

	return "", none, false, fmt.Errorf("%w: no backup in %s has the record of an upgrade that built a kernel",
		errNothingToUndo, backups)
}

// backupsWithRecord returns the names of the backups in backups that have
// a record, named after the time they were made, oldest first, and those
// that have the listing that install saved. They are listed as root;
// backups may be a link, which is followed.
func backupsWithRecord(ctx context.Context, run runner.Runner, backups string) ([]string, []string, error) {
	result, err := run.Run(ctx, runner.Command{
		Args: []string{
			findProgram, "-H", backups, "-mindepth", "2", maxDepthOption, "2", "-type", "f",
			"(", nameOption, upgradeRecord, "-o", nameOption, filesBeforeInstall, ")", printfOption, `%P\n`,
		},
		Mode: runner.Capture, Root: true, Env: nil, Watch: nil, Into: nil, Stdin: nil, Dir: "",
	})

	switch {
	case err != nil:
		return nil, nil, fmt.Errorf("could not list the backups in %s: %w", backups, err)
	case result.ExitCode != 0:
		return nil, nil, fmt.Errorf("could not list the backups in %s: %w", backups,
			exitError{command: findProgram, code: result.ExitCode})
	}

	var names, listed []string

	for file := range strings.Lines(string(result.Output)) {
		name, base := path.Split(strings.TrimSuffix(file, "\n"))
		name = strings.TrimSuffix(name, "/")

		if _, err := time.Parse(backupLayout, name); err != nil {
			continue
		}

		if base == upgradeRecord {
			names = append(names, name)
		} else {
			listed = append(listed, name)
		}
	}

	slices.Sort(names)

	return names, listed, nil
}

// readUpgradeRecord reads the record of an upgrade in file, as root.
func readUpgradeRecord(ctx context.Context, run runner.Runner, file string) (upgradeRecordFile, error) {
	result, err := run.Run(ctx, runner.Command{
		Args: []string{catProgram, "--", file},
		Mode: runner.Capture, Root: true, Env: nil, Watch: nil, Into: nil, Stdin: nil, Dir: "",
	})

	switch {
	case err != nil:
		return upgradeRecordFile{}, fmt.Errorf("could not read %s: %w", file, err)
	case result.ExitCode != 0:
		return upgradeRecordFile{}, fmt.Errorf("could not read %s: %w", file,
			exitError{command: catProgram, code: result.ExitCode})
	}

	var record upgradeRecordFile
	if err := toml.Unmarshal(result.Output, &record); err != nil {
		return upgradeRecordFile{}, fmt.Errorf("could not read %s: %w", file, err)
	}

	return record, nil
}
