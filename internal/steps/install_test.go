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
)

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

func TestInstallListsTheFilesIntoTheBackupThenInstallsTheKernel(t *testing.T) {
	t.Parallel()

	run := installRun(t)

	outcome, commands, inputs := installed(t, run, true, []runnertest.Answer{printed(bootListing)})
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{listBoot, saveListing, installKernel}, commands,
		"listed and saved as root, the install in the tree as root")
	assert.Equal(t, bootListing, inputs[1], "the listing saved as find wrote it")
	assert.Equal(t, listedInto+kernelInstall, run.out.String())
}

func TestInstallMakesTheBackupDirectoryWhenBackupDidNotRun(t *testing.T) {
	t.Parallel()

	run := installRun(t)

	outcome, commands, inputs := installed(t, run, false, []runnertest.Answer{exited(0), printed(bootListing)})
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{makeBackupDir, listBoot, saveListing, installKernel}, commands,
		"the directory backup would have made, for root alone")
	assert.Equal(t, bootListing, inputs[2])
	assert.Equal(t, "==> the files under /boot are listed in "+listingFile+"; backup did not run, so there is "+
		"no record of the upgrade, which the revert needs\n"+kernelInstall, run.out.String())
}

func TestInstallListsEveryListedDirectory(t *testing.T) {
	t.Parallel()

	run := installRun(t)
	run.cfg.Kernel.Steps.Install.ListedDirs = config.Entries{bootDir, efiDir}

	outcome, commands, _ := installed(t, run, true, nil)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{
		{Args: []string{findProgram, bootDir, efiDir}, Mode: runner.Save, Root: true}, saveListing, installKernel,
	}, commands)
	assert.Equal(t, "==> the files under /boot, /efi are listed in "+listingFile+"\n"+kernelInstall,
		run.out.String())
}

func TestInstallWithoutListedDirectoriesOnlyInstalls(t *testing.T) {
	t.Parallel()

	run := installRun(t)
	run.cfg.Kernel.Steps.Install = config.KernelInstall{
		Step: config.Step{Enabled: true, Command: []string{makeProgram, "zinstall"}}, ListedDirs: nil,
	}

	outcome, commands, _ := installed(t, run, false, nil)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{
		{Args: []string{makeProgram, "zinstall"}, Mode: runner.Stream, Root: true, Dir: newTree},
	}, commands, "no directory made, nothing listed")
	assert.Equal(t, kernelInstall, run.out.String())
}

func TestInstallListsTheFilesOnceForTheUpgrade(t *testing.T) {
	t.Parallel()

	run := installRun(t)

	outcome, commands, _ := installed(t, run, false,
		[]runnertest.Answer{exited(0), exited(1)},
		[]runnertest.Answer{printed(bootListing), exited(0), exited(2)},
		nil)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{
		makeBackupDir, listBoot,
		listBoot, saveListing, installKernel,
		installKernel,
	}, commands, "the directory made once; once listed, the files the install added are not listed again")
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
			"mkdir exited with status 1",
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
			"when make fails", true,
			[]runnertest.Answer{printed(bootListing), exited(0), exited(2)},
			makeFailed,
			[]runner.Command{listBoot, saveListing, installKernel},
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

	const installLine = "would run in the chosen tree, as root: make install"

	tests := []struct {
		name   string
		backup bool
		dirs   config.Entries
		lines  []string
	}{
		{
			"with backup", true,
			config.Entries{bootDir, efiDir},
			[]string{"would list, as root, the files under /boot, /efi into the upgrade's backup", installLine},
		},
		{
			"without backup", false,
			config.Entries{bootDir},
			[]string{
				"would list, as root, the files under /boot into " + upgradeBackup +
					", without the record of the upgrade: backup is turned off",
				installLine,
			},
		},
		{"without listed directories", true, nil, []string{installLine}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := installRun(t)
			run.cfg.Kernel.Steps.Backup.Enabled = tt.backup
			run.cfg.Kernel.Steps.Install.ListedDirs = tt.dirs
			step := run.step(t, installName)
			run.runner = runnertest.Fake{}

			lines, err := step.Pretend(t.Context(), run.env())
			require.NoError(t, err)
			assert.Equal(t, tt.lines, lines)
			assert.Empty(t, run.runner.Commands(), "nothing run")
		})
	}
}
