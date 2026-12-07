// SPDX-License-Identifier: GPL-3.0-or-later

package steps

import (
	"bytes"
	"context"
	"path"
	"slices"
	"strings"

	"github.com/OrbintSoft/emergup/internal/config"
	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/runner"
)

// installName is the name of the install step, from which on a failure
// rules clean out and puts the bootloader's files back.
const installName = "install"

// filesBeforeInstall is the listing, in the upgrade's backup, of the files
// under the listed directories before the install, and bootloaderFiles the
// directory where the bootloader's files are kept, each under its full
// path.
const (
	filesBeforeInstall = "files-before-install"
	bootloaderFiles    = "bootloader"
)

// installStep installs the kernel built, as root, once it has saved into
// the upgrade's backup what the revert needs: the listing of the files
// under the directories where the kernel is installed, so that the revert
// finds those the install added, and the bootloader's files, which the
// install may change. It makes the backup's directory when backup did
// not.
type installStep struct {
	config     config.KernelInstall
	backup     config.KernelBackup
	bootloader config.KernelBootloader
	upgrade    *kernelUpgrade
}

// Name implements pipeline.Step.
func (installStep) Name() string { return installName }

// Title implements pipeline.Step.
func (installStep) Title() string { return "install the new kernel" }

// Enabled implements pipeline.Step.
func (s installStep) Enabled() bool { return s.config.Enabled }

// Pretend implements pipeline.Step. It runs nothing.
func (s installStep) Pretend(_ context.Context, env pipeline.Env) ([]string, error) {
	into := "the upgrade's backup"
	if !s.backup.Enabled {
		into = upgradeBackupDir(s.backup.BackupDir, env.Now()) +
			", without the record of the upgrade: backup is turned off"
	}

	var lines []string

	if len(s.config.ListedDirs) > 0 {
		lines = append(lines, "would list, as root, the files under "+s.listedDirs()+" into "+into)
	}

	if s.bootloader.Enabled {
		lines = append(lines, "would save, as root, the bootloader's files of "+
			strings.Join(s.bootloader.CheckFiles, ", ")+" that are there into "+into+
			"; if it fails, would put them back at the end of the run, and, if initramfs, bootloader or clean "+
			"fails, would ask whether to: --yes would after initramfs or bootloader, not after clean")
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

	if !s.upgrade.saved {
		saved := s.save(ctx, env)
		if saved.Status != pipeline.Succeeded {
			return saved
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
	s.sayOldBuild(env, release)

	s.upgrade.installed = release

	return pipeline.Success()
}

// sayOldBuild names the files of release, the new kernel's, that end in
// .old in the listed directories, as the invoking user finds them, and
// that the listing before the install does not have: the earlier build of
// a release installed again, which installkernel keeps, and which a boot
// menu such as GRUB's lists as a kernel of its own.
func (s installStep) sayOldBuild(env pipeline.Env, release string) {
	var kept []string

	for _, file := range releaseFiles(env.Root, s.config.ListedDirs, release) {
		if strings.HasSuffix(file, ".old") && !slices.Contains(s.upgrade.listing, file) {
			kept = append(kept, file)
		}
	}

	if len(kept) > 0 {
		env.Printer.Info("the install kept the earlier build of " + release + ", which a boot menu such as " +
			"GRUB's lists as a kernel of its own: " + strings.Join(kept, ", "))
	}
}

// save saves into the upgrade's backup, which it makes when backup did
// not, the listing of the files under the listed directories and the
// bootloader's files that are there. Once saved, they are not saved
// again, so that a second attempt of the install neither counts the files
// the first one added nor keeps the bootloader's files it changed.
func (s installStep) save(ctx context.Context, env pipeline.Env) pipeline.Outcome {
	var files, missing []string
	if s.bootloader.Enabled {
		files, missing = presentFiles(env.Root, s.bootloader.CheckFiles)
	}

	if len(s.config.ListedDirs) > 0 || len(files) > 0 {
		outcome := s.makeBackup(ctx, env)
		if outcome.Status == pipeline.Succeeded && len(s.config.ListedDirs) > 0 {
			outcome = s.list(ctx, env)
		}

		if outcome.Status == pipeline.Succeeded && len(files) > 0 {
			outcome = s.saveBootloader(ctx, env, files, missing)
		}

		if outcome.Status != pipeline.Succeeded {
			return outcome
		}
	}

	s.upgrade.saved = true

	return pipeline.Success()
}

// makeBackup makes the directory of the upgrade's backup, for root alone,
// when backup did not make it, and says that the upgrade then has no
// record.
func (s installStep) makeBackup(ctx context.Context, env pipeline.Env) pipeline.Outcome {
	if s.upgrade.backup != "" {
		return pipeline.Success()
	}

	dir := upgradeBackupDir(s.backup.BackupDir, env.Now())

	made := makeBackupDir(ctx, env, dir)
	if made.Status != pipeline.Succeeded {
		return made
	}

	s.upgrade.backup = dir
	env.Printer.Notice("backup did not run, so there is no record of the upgrade, which the revert needs: " +
		"what install saves goes in " + dir)

	return pipeline.Success()
}

// list lists the files under the listed directories into the upgrade's
// backup, as root: a directory such as the EFI system partition may be
// root's alone.
func (s installStep) list(ctx context.Context, env pipeline.Env) pipeline.Outcome {
	listing, outcome := listUnder(ctx, env, s.config.ListedDirs)
	if outcome.Status != pipeline.Succeeded {
		return outcome
	}

	file := path.Join(s.upgrade.backup, filesBeforeInstall)

	saved := saveAsRoot(ctx, env, listing, file, ownerOnly)
	if saved.Status != pipeline.Succeeded {
		return saved
	}

	s.upgrade.listing = listedPaths(listing)

	env.Printer.Info("the files under " + s.listedDirs() + " are listed in " + file)

	return pipeline.Success()
}

// listUnder lists the files under dirs as root, as find prints them: a
// directory such as the EFI system partition may be root's alone. The
// listing goes neither to the terminal nor to the log.
func listUnder(ctx context.Context, env pipeline.Env, dirs []string) ([]byte, pipeline.Outcome) {
	var listing bytes.Buffer

	outcome := runCommand(ctx, env, runner.Command{
		Args: append([]string{findProgram}, dirs...), Mode: runner.Save, Root: true, Env: nil, Watch: nil,
		Into: &listing, Stdin: nil, Dir: "",
	}, findProgram)

	return listing.Bytes(), outcome
}

// saveBootloader copies files, the bootloader's files that are there, into
// the upgrade's backup, each under its full path, root to root: grub.cfg
// can hold GRUB's password hash, which neither emergup nor its log may
// see. It says which of the check files, missing, it left out.
func (s installStep) saveBootloader(ctx context.Context, env pipeline.Env, files, missing []string,
) pipeline.Outcome {
	if len(missing) > 0 {
		env.Printer.Notice("the check files that are not there are not saved: " + strings.Join(missing, ", "))
	}

	dir := path.Join(s.upgrade.backup, bootloaderFiles)

	made := makeBackupDir(ctx, env, dir)
	if made.Status != pipeline.Succeeded {
		return made
	}

	copied := runElevated(ctx, env,
		append(append([]string{"cp", "--archive", "--parents", "--"}, files...), dir), "cp")
	if copied.Status != pipeline.Succeeded {
		return copied
	}

	s.upgrade.bootloaderSaved = files
	env.Printer.Info("the bootloader's files are saved in " + dir + ": " + strings.Join(files, ", "))

	return pipeline.Success()
}

// listedDirs names the listed directories.
func (s installStep) listedDirs() string {
	return strings.Join(s.config.ListedDirs, ", ")
}
