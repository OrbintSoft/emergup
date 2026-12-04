// SPDX-License-Identifier: GPL-3.0-or-later

package steps

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/OrbintSoft/emergup/internal/config"
	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/runner"
)

// Where the running kernel's configuration is: in the kernel itself, when
// it was built with it, or else beside the kernel in /boot; and the names
// of what an upgrade's backup holds.
const (
	procConfig       = "/proc/config.gz"
	bootConfigPrefix = "/boot/config-"
	savedConfig      = "config"
	upgradeRecord    = "upgrade.toml"
)

// errNoTree is the error of a step that needs the tree to build, when
// select chose none.
var errNoTree = errors.New("no tree was chosen to build")

// errNoRunningConfig is the error of a running kernel whose configuration
// is found nowhere.
var errNoRunningConfig = errors.New("the running kernel's configuration is in neither")

// backupStep saves what the revert of an upgrade needs, in a directory of
// its own that only root can read: the running kernel's configuration, and
// the record of the upgrade.
type backupStep struct {
	config  config.KernelBackup
	upgrade *kernelUpgrade
}

// upgradeRecordFile is the record of an upgrade, which its backup keeps
// and the revert reads.
type upgradeRecordFile struct {
	// Started is when the backup was made.
	Started time.Time `toml:"started"`
	// Config is where the running kernel's configuration was read.
	Config  string         `toml:"config"`
	Running recordedKernel `toml:"running"`
	New     recordedKernel `toml:"new"`
}

// recordedKernel is a kernel of an upgrade's record; what is not known is
// left out.
type recordedKernel struct {
	Release string `toml:"release,omitempty"`
	Tree    string `toml:"tree,omitempty"`
	// Package owns the tree, with its version, and Slot is its slot,
	// without a subslot.
	Package string `toml:"package,omitempty"`
	Slot    string `toml:"slot,omitempty"`
}

// Name implements pipeline.Step.
func (backupStep) Name() string { return "backup" }

// Title implements pipeline.Step.
func (backupStep) Title() string { return "save what the revert needs" }

// Enabled implements pipeline.Step.
func (s backupStep) Enabled() bool { return s.config.Enabled }

// Pretend implements pipeline.Step. It reads the running kernel's
// configuration, and saves nothing.
func (s backupStep) Pretend(_ context.Context, env pipeline.Env) ([]string, error) {
	source, _, err := runningConfig(env.Root, s.upgrade.running.release)

	switch {
	case errors.Is(err, errNoRunningConfig):
		return []string{err.Error() + ": the step would fail"}, nil
	case err != nil:
		return nil, err
	}

	return []string{
		"would save, as root, in " + s.dir(env.Now()) + ": the running kernel's configuration, from " + source +
			", and the record of the upgrade",
	}, nil
}

// Run implements pipeline.Step.
func (s backupStep) Run(ctx context.Context, env pipeline.Env) pipeline.Outcome {
	if s.upgrade.tree.name == "" {
		return pipeline.Fail(errNoTree.Error())
	}

	source, content, err := runningConfig(env.Root, s.upgrade.running.release)
	if err != nil {
		return pipeline.Fail(err.Error())
	}

	started := env.Now()

	record, err := s.record(ctx, env, started, source)
	if err != nil {
		return pipeline.Fail(err.Error())
	}

	dir := s.dir(started)

	made := makeBackupDir(ctx, env, dir)
	if made.Status != pipeline.Succeeded {
		return made
	}

	saved := saveAsRoot(ctx, env, content, path.Join(dir, savedConfig), ownerOnly)
	if saved.Status != pipeline.Succeeded {
		return saved
	}

	s.upgrade.backup, s.upgrade.record = dir, &record

	saved = s.upgrade.saveRecord(ctx, env)
	if saved.Status != pipeline.Succeeded {
		return saved
	}

	env.Printer.Info("the running kernel's configuration and the record of the upgrade are in " + dir)

	return pipeline.Success()
}

// dir returns the directory of the backup of an upgrade started at
// started.
func (s backupStep) dir(started time.Time) string {
	return upgradeBackupDir(s.config.BackupDir, started)
}

// upgradeBackupDir returns the directory, in backupDir, of the backup of
// an upgrade started at started, named after the time on its clock.
func upgradeBackupDir(backupDir string, started time.Time) string {
	return path.Join(backupDir, started.Format(backupLayout))
}

// makeBackupDir makes dir, the directory of an upgrade's backup, which
// only root can read, as root.
func makeBackupDir(ctx context.Context, env pipeline.Env, dir string) pipeline.Outcome {
	return runElevated(ctx, env, []string{"mkdir", "--parents", "--mode=0700", dir}, "mkdir")
}

// runningConfig returns where the configuration of the running kernel,
// whose release is release, is, and that configuration, uncompressed.
func runningConfig(root fs.FS, release string) (string, []byte, error) {
	compressed, err := fs.ReadFile(root, strings.TrimPrefix(procConfig, "/"))

	switch {
	case err == nil:
		content, err := gunzip(compressed)
		if err != nil {
			return "", nil, fmt.Errorf("could not read %s: %w", procConfig, err)
		}

		return procConfig, content, nil
	case !errors.Is(err, fs.ErrNotExist):
		return "", nil, fmt.Errorf("could not read %s: %w", procConfig, err)
	}

	boot := bootConfigPrefix + release

	content, err := fs.ReadFile(root, strings.TrimPrefix(boot, "/"))

	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "", nil, fmt.Errorf("%w %s nor %s", errNoRunningConfig, procConfig, boot)
	case err != nil:
		return "", nil, fmt.Errorf("could not read %s: %w", boot, err)
	}

	return boot, content, nil
}

// gunzip returns data uncompressed.
func gunzip(data []byte) ([]byte, error) {
	reader, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("%w", err)
	}

	content, err := io.ReadAll(reader)
	if err != nil {
		return nil, fmt.Errorf("%w", err)
	}

	return content, nil
}

// record returns the record of the upgrade, started at started from the
// configuration in source, as its backup keeps it.
func (s backupStep) record(ctx context.Context, env pipeline.Env, started time.Time, source string) (
	upgradeRecordFile, error,
) {
	running, tree := s.upgrade.running, s.upgrade.tree

	slots, err := slotsOf(ctx, env, running.pkg, tree.pkg)
	if err != nil {
		return upgradeRecordFile{}, err
	}

	return upgradeRecordFile{
		Started: started,
		Config:  source,
		Running: recordedKernel{Release: running.release, Tree: running.tree, Package: running.pkg, Slot: slots[running.pkg]},
		New:     recordedKernel{Release: "", Tree: tree.path(), Package: tree.pkg, Slot: slots[tree.pkg]},
	}, nil
}

// saveRecord writes the record of the upgrade into its backup, as root.
func (u *kernelUpgrade) saveRecord(ctx context.Context, env pipeline.Env) pipeline.Outcome {
	data, err := toml.Marshal(u.record)
	if err != nil {
		return pipeline.Fail(fmt.Sprintf("could not write the record of the upgrade: %v", err))
	}

	return saveAsRoot(ctx, env, data, path.Join(u.backup, upgradeRecord), ownerOnly)
}

// slotsOf returns the slot of each of the installed packages, as Portage
// recorded it, without its subslot; "" stands for no package. The package
// database is asked for only when there is a package.
func slotsOf(ctx context.Context, env pipeline.Env, packages ...string) (map[string]string, error) {
	slots := map[string]string{}

	var database string

	for _, pkg := range packages {
		if pkg == "" {
			continue
		}

		if database == "" {
			found, err := packageDatabase(ctx, env.Runner)
			if err != nil {
				return nil, err
			}

			database = found
		}

		slot, err := slotOf(env.Root, database, pkg)
		if err != nil {
			return nil, err
		}

		slots[pkg] = slot
	}

	return slots, nil
}

// slotOf returns the slot of pkg, an installed package of the package
// database at database on root, as Portage recorded it, without its
// subslot.
func slotOf(root fs.FS, database, pkg string) (string, error) {
	data, err := fs.ReadFile(root, path.Join(strings.TrimPrefix(path.Clean(database), "/"), pkg, "SLOT"))
	if err != nil {
		return "", fmt.Errorf("could not read the slot of %s: %w", pkg, err)
	}

	slot, _, _ := strings.Cut(strings.TrimSpace(string(data)), "/")

	return slot, nil
}

// The modes of the files a step writes: for their owner alone, or for
// everyone to read.
const (
	ownerOnly = "0600"
	readable  = "0644"
)

// saveAsRoot writes data into the file target as root, with mode, making
// its directory if needed.
func saveAsRoot(ctx context.Context, env pipeline.Env, data []byte, target, mode string) pipeline.Outcome {
	return save(ctx, env, data, target, mode, true)
}

// saveAsUser writes data into the file target as the invoking user, for
// them alone, making its directory if needed.
func saveAsUser(ctx context.Context, env pipeline.Env, data []byte, target string) pipeline.Outcome {
	return save(ctx, env, data, target, ownerOnly, false)
}

// save writes data into the file target with mode, as root or not, making
// its directory if needed.
func save(ctx context.Context, env pipeline.Env, data []byte, target, mode string, root bool) pipeline.Outcome {
	return runCommand(ctx, env, runner.Command{
		Args: []string{"install", "-D", "--mode=" + mode, "/dev/stdin", target},
		Mode: runner.Stream, Root: root, Env: nil, Watch: nil, Into: nil, Stdin: bytes.NewReader(data), Dir: "",
	}, "install")
}
