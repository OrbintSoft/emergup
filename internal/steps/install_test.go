// SPDX-License-Identifier: GPL-3.0-or-later

package steps_test

import (
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/OrbintSoft/emergup/internal/config"
	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/runner/runnertest"
)

// The install step, what it lists before the install, where, and what it
// says once the kernel is installed.
const (
	installName   = "install"
	bootDir       = "/boot"
	bootListing   = "/boot\n/boot/vmlinuz-6.12.5-gentoo\n"
	listingFile   = upgradeBackup + "/files-before-install"
	listedInto    = "==> the files under /boot are listed in " + listingFile + "\n"
	kernelInstall = "==> the new kernel, " + newRelease + ", is installed\n"
	findFailed    = "find exited with status 1"
	efiDir        = "/efi"
	bootloaderDir = upgradeBackup + "/bootloader"
	savedGrub     = "==> the bootloader's files are saved in " + bootloaderDir + ": " + grubConfig + "\n"
	noRecord      = "==> backup did not run, so there is no record of the upgrade, which the revert needs: " +
		"what install saves goes in " + upgradeBackup + "\n"
)

// The commands of the install step of installRun.
//
//nolint:gochecknoglobals // The commands every install of installRun runs.
var (
	listBoot      = runner.Command{Args: []string{findProgram, bootDir}, Mode: runner.Save, Root: true}
	saveListing   = elevated(installProgram, "-D", "--mode=0600", "/dev/stdin", listingFile)
	installKernel = runner.Command{
		Args: []string{makeProgram, installName}, Mode: runner.Stream, Root: true, Dir: newTree,
	}
	makeBootloaderDir = elevated("mkdir", "--parents", "--mode=0700", bootloaderDir)
	saveGrub          = saveBootloader(grubConfig)
)

// saveBootloader is the copy, as root, of the bootloader's files into the
// upgrade's backup, each under its full path.
func saveBootloader(files ...string) runner.Command {
	return elevated(append(append([]string{"cp", "--archive", "--parents", "--"}, files...), bootloaderDir)...)
}

// installRun returns a kernelBackupRun whose tree linux-6.12.8-gentoo is
// built, for the release 6.12.8-gentoo.
func installRun(t *testing.T) *kernelRun {
	t.Helper()

	run := kernelBackupRun(t)
	run.root[newReleaseFile] = &fstest.MapFile{Data: []byte(newRelease + "\n")}

	return run
}

// installed runs the select step of run, which selects the newest tree,
// then, with backup, its backup step, then its install step, all of the
// same steps, once for each slice of answers, which answer the install's
// commands. It returns how the last install ended, the commands of all of
// them, without their input, and what each read; the output is theirs
// alone.
func installed(t *testing.T, run *kernelRun, backup bool, answers ...[]runnertest.Answer) (
	pipeline.Outcome, []runner.Command, []string,
) {
	t.Helper()

	all := run.steps(t)
	require.Equal(t, pipeline.Success(), stepNamed(t, all, selectName).Run(t.Context(), run.env()))

	if backup {
		run.runner.Script(printed(vdbPath))
		require.Equal(t, pipeline.Success(), stepNamed(t, all, backupName).Run(t.Context(), run.env()))
	}

	before := len(run.runner.Commands())
	run.out.Reset()

	var outcome pipeline.Outcome

	for _, each := range answers {
		run.runner.Script(each...)
		outcome = stepNamed(t, all, installName).Run(t.Context(), run.env())
	}

	return outcome, plain(run.runner.Commands()[before:]), run.runner.Inputs()[before:]
}

func TestInstallTakesItsConfiguration(t *testing.T) {
	t.Parallel()

	run := installRun(t)
	step := run.step(t, installName)

	assert.True(t, step.Enabled())
	assert.Equal(t, "install the new kernel", step.Title())

	_, isSelfConfirming := step.(pipeline.SelfConfirming)
	assert.False(t, isSelfConfirming, "the run asks whether to run it")

	disabled := installRun(t)
	disabled.cfg.Kernel.Steps.Install.Enabled = false
	assert.False(t, disabled.step(t, installName).Enabled())
}

func TestInstallListsTheFilesAndSavesTheBootloadersIntoTheBackupThenInstallsTheKernel(t *testing.T) {
	t.Parallel()

	run := installRun(t)

	outcome, commands, inputs := installed(t, run, true, []runnertest.Answer{printed(bootListing)})
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{listBoot, saveListing, makeBootloaderDir, saveGrub, installKernel}, commands,
		"listed and saved as root, GRUB's configuration copied root to root, the install in the tree as root")
	assert.Equal(t, bootListing, inputs[1], "the listing saved as find wrote it")
	assert.Empty(t, inputs[3], "the bootloader's files never through emergup")
	assert.Equal(t, listedInto+savedGrub+kernelInstall, run.out.String())
}

func TestInstallMakesTheBackupDirectoryWhenBackupDidNotRun(t *testing.T) {
	t.Parallel()

	run := installRun(t)

	outcome, commands, inputs := installed(t, run, false, []runnertest.Answer{exited(0), printed(bootListing)})
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{
		makeBackupDir, listBoot, saveListing, makeBootloaderDir, saveGrub, installKernel,
	}, commands, "the directory backup would have made, for root alone")
	assert.Equal(t, bootListing, inputs[2])
	assert.Equal(t, noRecord+listedInto+savedGrub+kernelInstall, run.out.String())
}

func TestInstallListsEveryListedDirectory(t *testing.T) {
	t.Parallel()

	run := installRun(t)
	run.cfg.Kernel.Steps.Install.ListedDirs = config.Entries{bootDir, efiDir}

	outcome, commands, _ := installed(t, run, true, nil)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{
		{Args: []string{findProgram, bootDir, efiDir}, Mode: runner.Save, Root: true},
		saveListing,
		makeBootloaderDir, saveGrub, installKernel,
	}, commands)
	assert.Equal(t, "==> the files under /boot, /efi are listed in "+listingFile+"\n"+savedGrub+kernelInstall,
		run.out.String())
}

// zinstall is the install of a kernel with make zinstall, in its tree.
//
//nolint:gochecknoglobals // The install of the tests that configure zinstall.
var zinstall = runner.Command{Args: zinstallCommand(), Mode: runner.Stream, Root: true, Dir: newTree}

// zinstallCommand is the command that installs a kernel with make
// zinstall.
func zinstallCommand() []string {
	return []string{makeProgram, "zinstall"}
}

func TestInstallWithoutListedDirectoriesSavesTheBootloadersFiles(t *testing.T) {
	t.Parallel()

	run := installRun(t)
	run.cfg.Kernel.Steps.Install = config.KernelInstall{
		Step: config.Step{Enabled: true, Command: zinstallCommand()}, ListedDirs: nil,
	}

	outcome, commands, _ := installed(t, run, false, nil)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{makeBackupDir, makeBootloaderDir, saveGrub, zinstall}, commands,
		"nothing listed")
	assert.Equal(t, noRecord+savedGrub+kernelInstall, run.out.String())
}

func TestInstallWithNothingToSaveOnlyInstalls(t *testing.T) {
	t.Parallel()

	run := installRun(t)
	run.cfg.Kernel.Steps.Install = config.KernelInstall{
		Step: config.Step{Enabled: true, Command: zinstallCommand()}, ListedDirs: nil,
	}
	run.cfg.Kernel.Steps.Bootloader.Enabled = false

	outcome, commands, _ := installed(t, run, false, nil)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{zinstall}, commands, "no directory made, nothing listed or saved")
	assert.Equal(t, kernelInstall, run.out.String())
}

func TestInstallSavesTheBootloadersFilesThatAreThere(t *testing.T) {
	t.Parallel()

	run := installRun(t)
	run.cfg.Kernel.Steps.Bootloader.CheckFiles = config.Entries{grubConfig, entriesDir, "/boot/loader.conf"}

	outcome, commands, _ := installed(t, run, true, []runnertest.Answer{printed(bootListing)})
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{listBoot, saveListing, makeBootloaderDir, saveGrub, installKernel}, commands)
	assert.Equal(t, listedInto+"==> the check files that are not there are not saved: "+entriesDir+
		", /boot/loader.conf\n"+savedGrub+kernelInstall, run.out.String())
}

func TestInstallSavesTheBootloadersFilesOnlyRootCanLookAt(t *testing.T) {
	t.Parallel()

	run := installRun(t)
	run.cfg.Kernel.Steps.Bootloader.CheckFiles = config.Entries{entriesDir, grubConfig}
	all := run.steps(t)

	env := run.env()
	env.Root = efiRefused(run)
	require.Equal(t, pipeline.Success(), stepNamed(t, all, selectName).Run(t.Context(), env))

	before := len(run.runner.Commands())
	run.runner.Script(exited(0), printed(bootListing))

	assert.Equal(t, pipeline.Success(), stepNamed(t, all, installName).Run(t.Context(), env))
	assert.Equal(t, saveBootloader(entriesDir, grubConfig), plain(run.runner.Commands()[before:])[4],
		"root copies what the user cannot look at")
}

func TestInstallSavesNothingOfATurnedOffBootloader(t *testing.T) {
	t.Parallel()

	run := installRun(t)
	run.cfg.Kernel.Steps.Bootloader.Enabled = false

	outcome, commands, _ := installed(t, run, true, []runnertest.Answer{printed(bootListing)})
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{listBoot, saveListing, installKernel}, commands)
	assert.Equal(t, listedInto+kernelInstall, run.out.String())
}

func TestInstallSavesTheFilesOnceForTheUpgrade(t *testing.T) {
	t.Parallel()

	run := installRun(t)

	outcome, commands, _ := installed(t, run, false,
		[]runnertest.Answer{exited(0), exited(1)},
		[]runnertest.Answer{printed(bootListing), exited(0), exited(0), exited(0), exited(2)},
		nil)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{
		makeBackupDir, listBoot,
		listBoot, saveListing, makeBootloaderDir, saveGrub, installKernel,
		installKernel,
	}, commands, "the directory made once; once saved, the files are not listed or saved again, "+
		"whatever the failed install added or changed")
}

// installFailure is a failure of the install of installRun: with or
// without a backup, the answers of its commands, its reason, and the
// commands it ran.
type installFailure struct {
	name     string
	backup   bool
	answers  []runnertest.Answer
	want     string
	commands []runner.Command
}

// installFailures are the ways the install of installRun fails.
func installFailures() []installFailure {
	return []installFailure{
		{
			"when the directory cannot be made", false,
			[]runnertest.Answer{exited(1)},
			mkdirFailed,
			[]runner.Command{makeBackupDir},
		},
		{
			"when the files cannot be listed", true,
			[]runnertest.Answer{exited(1)},
			findFailed,
			[]runner.Command{listBoot},
		},
		{
			"when find does not run", true,
			[]runnertest.Answer{{Err: errCannotStart}},
			errCannotStart.Error(),
			[]runner.Command{listBoot},
		},
		{
			"when the listing is not saved", true,
			[]runnertest.Answer{printed(bootListing), exited(1)},
			installFailed,
			[]runner.Command{listBoot, saveListing},
		},
		{
			"when the directory of the bootloader's files cannot be made", true,
			[]runnertest.Answer{printed(bootListing), exited(0), exited(1)},
			mkdirFailed,
			[]runner.Command{listBoot, saveListing, makeBootloaderDir},
		},
		{
			"when the bootloader's files are not saved", true,
			[]runnertest.Answer{printed(bootListing), exited(0), exited(0), exited(1)},
			"cp exited with status 1",
			[]runner.Command{listBoot, saveListing, makeBootloaderDir, saveGrub},
		},
		{
			"when make fails", true,
			[]runnertest.Answer{printed(bootListing), exited(0), exited(0), exited(0), exited(2)},
			makeFailed,
			[]runner.Command{listBoot, saveListing, makeBootloaderDir, saveGrub, installKernel},
		},
	}
}

func TestInstallFails(t *testing.T) {
	t.Parallel()

	for _, tt := range installFailures() {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := installRun(t)

			outcome, commands, _ := installed(t, run, tt.backup, tt.answers)
			assert.Equal(t, pipeline.Fail(tt.want), outcome)
			assert.Equal(t, tt.commands, commands)
		})
	}
}

func TestInstallFailsWithoutTheReleaseBuilt(t *testing.T) {
	t.Parallel()

	run := installRun(t)
	delete(run.root, newReleaseFile)

	outcome, commands, _ := installed(t, run, true, nil)
	assert.Equal(t, pipeline.Fail("could not read the release built in linux-6.12.8-gentoo: open "+newReleaseFile+
		": file does not exist"), outcome)
	assert.Empty(t, commands, "nothing listed, nothing installed")
}

func TestInstallFailsWithoutATreeToInstall(t *testing.T) {
	t.Parallel()

	run := installRun(t)
	step := run.step(t, installName)
	before := len(run.runner.Commands())

	assert.Equal(t, pipeline.Fail("no tree was chosen to build"), step.Run(t.Context(), run.env()))
	assert.Empty(t, run.runner.Commands()[before:])
}

func TestInstallPretend(t *testing.T) {
	t.Parallel()

	const (
		installLine   = "would run in the chosen tree, as root: make install"
		saveLine      = "would save, as root, the bootloader's files of " + grubConfig + " that are there into "
		withoutRecord = upgradeBackup + ", without the record of the upgrade: backup is turned off"
		putBackLater  = "; if it fails, would put them back at the end of the run, and, if initramfs, bootloader " +
			"or clean fails, would ask whether to: --yes would after initramfs or bootloader, not after clean"
	)

	tests := []struct {
		name       string
		backup     bool
		dirs       config.Entries
		bootloader bool
		lines      []string
	}{
		{
			"with backup", true,
			config.Entries{bootDir, efiDir},
			true,
			[]string{
				"would list, as root, the files under /boot, /efi into the upgrade's backup",
				saveLine + "the upgrade's backup" + putBackLater, installLine,
			},
		},
		{
			"without backup", false,
			config.Entries{bootDir},
			true,
			[]string{
				"would list, as root, the files under /boot into " + withoutRecord,
				saveLine + withoutRecord + putBackLater, installLine,
			},
		},
		{
			"without listed directories", true, nil, true,
			[]string{saveLine + "the upgrade's backup" + putBackLater, installLine},
		},
		{"with nothing to save", true, nil, false, []string{installLine}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := installRun(t)
			run.cfg.Kernel.Steps.Backup.Enabled = tt.backup
			run.cfg.Kernel.Steps.Install.ListedDirs = tt.dirs
			run.cfg.Kernel.Steps.Bootloader.Enabled = tt.bootloader
			step := run.step(t, installName)
			run.runner = runnertest.Fake{}

			lines, err := step.Pretend(t.Context(), run.env())
			require.NoError(t, err)
			assert.Equal(t, tt.lines, lines)
			assert.Empty(t, run.runner.Commands(), "nothing run")
		})
	}
}

// keptOld is what install says of the earlier build of the new kernel's
// release that the install kept as .old.
const keptOld = "==> the install kept the earlier build of " + newRelease + ", which a boot menu such as GRUB's " +
	"lists as a kernel of its own: "

// withOldFiles puts into the root of run the files that installkernel
// leaves once it installed the new release again: the earlier build's,
// as .old, beside the files of the running kernel's.
func withOldFiles(run *kernelRun) {
	for _, name := range []string{
		"vmlinuz-6.12.8-gentoo", "vmlinuz-6.12.8-gentoo.old", "config-6.12.8-gentoo.old",
		"System.map-6.12.8-gentoo.old", "vmlinuz-6.12.5-gentoo.old",
	} {
		run.root["boot/"+name] = &fstest.MapFile{Data: []byte(name + "\n")}
	}
}

func TestInstallSaysTheEarlierBuildOfTheReleaseItKeptAsOld(t *testing.T) {
	t.Parallel()

	run := installRun(t)
	withOldFiles(run)

	outcome, _, _ := installed(t, run, true, []runnertest.Answer{
		printed(bootListing + "/boot/System.map-6.12.8-gentoo.old\n/boot/config-6.12.8-gentoo.old\n"),
	})
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, listedInto+savedGrub+kernelInstall+keptOld+"/boot/vmlinuz-6.12.8-gentoo.old\n", run.out.String(),
		"neither a .old there before, nor another release's, nor the new build")
}

func TestInstallComparesTheOldFilesWithTheListingOfItsFirstAttempt(t *testing.T) {
	t.Parallel()

	run := installRun(t)
	withOldFiles(run)

	outcome, commands, _ := installed(t, run, true,
		[]runnertest.Answer{printed(bootListing), exited(0), exited(0), exited(0), exited(2)}, nil)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{
		listBoot, saveListing, makeBootloaderDir, saveGrub, installKernel, installKernel,
	}, commands, "listed once")
	assert.Equal(t, kernelInstall+keptOld+"/boot/System.map-6.12.8-gentoo.old, /boot/config-6.12.8-gentoo.old, "+
		"/boot/vmlinuz-6.12.8-gentoo.old\n", run.out.String()[len(listedInto+savedGrub):])
}

func TestInstallSaysNoOldFileWithoutAListing(t *testing.T) {
	t.Parallel()

	run := installRun(t)
	run.cfg.Kernel.Steps.Install.ListedDirs = nil
	withOldFiles(run)

	outcome, _, _ := installed(t, run, true, nil)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, savedGrub+kernelInstall, run.out.String())
}
