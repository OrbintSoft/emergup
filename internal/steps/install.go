// SPDX-License-Identifier: GPL-3.0-or-later

package steps

import (
	"bytes"
	"context"
	"path"
	"strings"

	"github.com/OrbintSoft/emergup/internal/config"
	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/runner"
)

// filesBeforeInstall is the listing, in the upgrade's backup, of the files
// under the listed directories before the install.
const filesBeforeInstall = "files-before-install"

// installStep installs the kernel built, as root, once it has listed into
// the upgrade's backup the files under the directories where the kernel
// is installed, so that the revert finds those the install added. It
// makes the backup's directory when backup did not.
type installStep struct {
	config  config.KernelInstall
	backup  config.KernelBackup
	upgrade *kernelUpgrade
}

// Name implements pipeline.Step.
func (installStep) Name() string { return "install" }

// Title implements pipeline.Step.
func (installStep) Title() string { return "install the new kernel" }

// Enabled implements pipeline.Step.
func (s installStep) Enabled() bool { return s.config.Enabled }

// Pretend implements pipeline.Step. It runs nothing.
func (s installStep) Pretend(_ context.Context, env pipeline.Env) ([]string, error) {
	var lines []string

	if len(s.config.ListedDirs) > 0 {
		into := "the upgrade's backup"
		if !s.backup.Enabled {
			into = upgradeBackupDir(s.backup.BackupDir, env.Now()) +
				", without the record of the upgrade: backup is turned off"
		}

		lines = append(lines, "would list, as root, the files under "+s.listedDirs()+" into "+into)
	}

	return append(lines, "would run in the chosen tree, as root: "+runner.CommandLine(s.config.Command)), nil
}

// Run implements pipeline.Step.
func (s installStep) Run(ctx context.Context, env pipeline.Env) pipeline.Outcome {
	tree := s.upgrade.tree
	if tree.name == "" {
		return pipeline.Fail(errNoTree.Error())
	}

	release, err := builtRelease(env.Root, tree)
	if err != nil {
		return pipeline.Fail(err.Error())
	}

	if len(s.config.ListedDirs) > 0 && !s.upgrade.listed {
		listed := s.list(ctx, env)
		if listed.Status != pipeline.Succeeded {
			return listed
		}
	}

	outcome := runCommand(ctx, env, runner.Command{
		Args: s.config.Command, Mode: runner.Stream, Root: true, Env: nil, Watch: nil, Into: nil, Stdin: nil,
		Dir: tree.path(),
	}, path.Base(s.config.Command[0]))
	if outcome.Status != pipeline.Succeeded {
		return outcome
	}

	env.Printer.Info("the new kernel, " + release + ", is installed")

	return pipeline.Success()
}

// list lists the files under the listed directories into the upgrade's
// backup, which it makes when backup did not, all as root: a directory
// such as the EFI system partition may be root's alone. Once listed, they
// are not listed again, so that a second attempt of the install does not
// count among them the files the first one added.
func (s installStep) list(ctx context.Context, env pipeline.Env) pipeline.Outcome {
	if s.upgrade.backup == "" {
		dir := upgradeBackupDir(s.backup.BackupDir, env.Now())

		made := makeBackupDir(ctx, env, dir)
		if made.Status != pipeline.Succeeded {
			return made
		}

		s.upgrade.backup = dir
	}

	var listing bytes.Buffer

	outcome := runCommand(ctx, env, runner.Command{
		Args: append([]string{findProgram}, s.config.ListedDirs...), Mode: runner.Save, Root: true, Env: nil,
		Watch: nil, Into: &listing, Stdin: nil, Dir: "",
	}, findProgram)
	if outcome.Status != pipeline.Succeeded {
		return outcome
	}

	file := path.Join(s.upgrade.backup, filesBeforeInstall)

	saved := saveAsRoot(ctx, env, listing.Bytes(), file, ownerOnly)
	if saved.Status != pipeline.Succeeded {
		return saved
	}

	s.upgrade.listed = true

	listed := "the files under " + s.listedDirs() + " are listed in " + file
	if s.upgrade.record == nil {
		env.Printer.Notice(listed + "; backup did not run, so there is no record of the upgrade, which the revert needs")
	} else {
		env.Printer.Info(listed)
	}

	return pipeline.Success()
}

// listedDirs names the listed directories.
func (s installStep) listedDirs() string {
	return strings.Join(s.config.ListedDirs, ", ")
}
