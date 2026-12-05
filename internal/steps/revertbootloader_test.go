// SPDX-License-Identifier: GPL-3.0-or-later

package steps_test

import (
	"io/fs"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/OrbintSoft/emergup/internal/config"
	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/runner/runnertest"
	"github.com/OrbintSoft/emergup/internal/steps"
)

// The searches, as root, of the revert's bootloader step of undoRun in
// GRUB's configuration, for the release undone and the running release.
//
//nolint:gochecknoglobals // The searches every revert's bootloader of undoRun runs.
var (
	namingUndone  = grepNaming(newReleaseAlone, grubConfig)
	namingRunning = grepNaming(runningReleaseAlone, grubConfig)
)

// runningReleaseAlone is the regular expression of grep that matches the
// running release.
const runningReleaseAlone = `6\.12\.5-gentoo`

// What the revert's bootloader step of undoRun says of GRUB's
// configuration.
const (
	undoneLeftOut = "==> the bootloader's configuration does not name the kernel undone, " + newRelease +
		", and names the running kernel, " + runningRelease + ": " + grubConfig + "\n"
	stillNamesUndone = "the bootloader's configuration still names the kernel undone, " + newRelease + ": " +
		grubConfig
	noneNamesRunning = "no check file names the running kernel, " + runningRelease + ": " + grubConfig
)

// complained is the answer of a grep that found output, and said on its
// standard error what it could not read.
func complained(output string) runnertest.Answer {
	return runnertest.Answer{Result: runner.Result{ExitCode: 2, Output: []byte(output)}}
}

func TestRevertBootloaderRunsItsCommandThenLooksForBothReleases(t *testing.T) {
	t.Parallel()

	run := undoRun(t)
	step := run.revertStep(t, bootloaderName, false)
	run.runner.Script(exited(0), exited(1), printed(grubListed))

	assert.Equal(t, "update the bootloader's configuration without the kernel undone", step.Title())
	assert.True(t, step.Enabled())
	assert.Equal(t, pipeline.Success(), step.Run(t.Context(), run.env()))
	assert.Equal(t, []runner.Command{makeGrubConfig, namingUndone, namingRunning}, run.runner.Commands())
	assert.Equal(t, undoneLeftOut, run.out.String())
}

func TestRevertBootloaderOnlyChecksWithoutACommand(t *testing.T) {
	t.Parallel()

	run := undoRun(t)
	run.cfg.Kernel.Steps.Bootloader.Command = []string{}
	step := run.revertStep(t, bootloaderName, false)
	run.runner.Script(exited(1), printed(grubListed))

	assert.Equal(t, "check that the bootloader's configuration leaves the kernel undone out", step.Title())
	assert.Equal(t, pipeline.Success(), step.Run(t.Context(), run.env()))
	assert.Equal(t, []runner.Command{namingUndone, namingRunning}, run.runner.Commands())
	assert.Equal(t, undoneLeftOut, run.out.String())
}

func TestRevertBootloaderTakesTheCommandOfTheUpgrade(t *testing.T) {
	t.Parallel()

	run := undoRun(t)
	run.cfg.Kernel.Steps.Bootloader.Command = []string{"/usr/local/sbin/update-bootloader"}
	run.onPath = append(run.onPath, "/usr/local/sbin/update-bootloader")
	step := run.revertStep(t, bootloaderName, false)
	run.runner.Script(exited(1))

	assert.Equal(t, "update the bootloader's configuration without the kernel undone", step.Title(), "a command of a word")
	assert.Equal(t, pipeline.Fail("update-bootloader exited with status 1"), step.Run(t.Context(), run.env()))
	assert.Equal(t, []runner.Command{elevated("/usr/local/sbin/update-bootloader")}, run.runner.Commands())
}

func TestRevertBootloaderNamesTheFilesThatStillNameTheKernelUndone(t *testing.T) {
	t.Parallel()

	run := undoRun(t)
	run.cfg.Kernel.Steps.Bootloader.CheckFiles = config.Entries{entriesDir, grubConfig}
	run.root[relativeTo(entriesDir)] = &fstest.MapFile{Mode: fs.ModeDir | 0o755}
	step := run.revertStep(t, bootloaderName, false)
	run.runner.Script(exited(0), printed(grubListed))

	assert.Equal(t, pipeline.Fail(stillNamesUndone), step.Run(t.Context(), run.env()), "not "+entriesDir)
}

func TestRevertBootloaderSearchesTheCheckFilesThatAreThere(t *testing.T) {
	t.Parallel()

	const entries = "/boot/loader/entries"

	run := undoRun(t)
	run.cfg.Kernel.Steps.Bootloader.Command = []string{}
	run.cfg.Kernel.Steps.Bootloader.CheckFiles = config.Entries{entriesDir, grubConfig, entries}
	run.root[relativeTo(entriesDir)] = &fstest.MapFile{Mode: fs.ModeDir | 0o755}
	step := run.revertStep(t, bootloaderName, false)
	run.runner.Script(exited(1), printed(entriesDir+"/gentoo-6.12.5-gentoo.conf\n"))

	assert.Equal(t, pipeline.Success(), step.Run(t.Context(), run.env()))
	assert.Equal(t, []runner.Command{
		grepNaming(newReleaseAlone, entriesDir, grubConfig), grepNaming(runningReleaseAlone, entriesDir, grubConfig),
	}, run.runner.Commands(), "no "+entries)
	assert.Equal(t, "==> the bootloader's configuration does not name the kernel undone, "+newRelease+
		", and names the running kernel, "+runningRelease+": "+entriesDir+"/gentoo-6.12.5-gentoo.conf\n",
		run.out.String())

	delete(run.root, relativeTo(entriesDir))
	delete(run.root, relativeTo(grubConfig))
	run.runner = runnertest.Fake{}

	assert.Equal(t, pipeline.Fail("none of the check files is there: "+entriesDir+", "+grubConfig+", "+entries),
		step.Run(t.Context(), run.env()), "removed since the revert started")
	assert.Empty(t, run.runner.Commands())
}

func TestRevertBootloaderTakesWhatGrepFoundDespiteAComplaint(t *testing.T) {
	t.Parallel()

	run := undoRun(t)
	step := run.revertStep(t, bootloaderName, false)
	run.runner.Script(exited(0), exited(1), complained(grubListed))

	assert.Equal(t, pipeline.Success(), step.Run(t.Context(), run.env()),
		"grep said what it could not read; a file it read names the running release")
	assert.Equal(t, undoneLeftOut, run.out.String())
}

// revertBootloaderFailure is a failure of the revert's bootloader step of
// undoRun: the answers of its commands, its reason, and the commands it
// ran.
type revertBootloaderFailure struct {
	name     string
	answers  []runnertest.Answer
	want     string
	commands []runner.Command
}

// revertBootloaderFailures are the ways the revert's bootloader step of
// undoRun fails.
func revertBootloaderFailures() []revertBootloaderFailure {
	return []revertBootloaderFailure{
		{
			commandFails,
			[]runnertest.Answer{exited(1)},
			"grub-mkconfig exited with status 1",
			[]runner.Command{makeGrubConfig},
		},
		{
			commandDoesNotStart,
			[]runnertest.Answer{{Err: errCannotStart}},
			errCannotStart.Error(),
			[]runner.Command{makeGrubConfig},
		},
		{
			"when a file still names the release undone",
			[]runnertest.Answer{exited(0), printed(grubListed)},
			stillNamesUndone,
			[]runner.Command{makeGrubConfig, namingUndone},
		},
		{
			"when a file grep read still names the release undone",
			[]runnertest.Answer{exited(0), complained(grubListed)},
			stillNamesUndone,
			[]runner.Command{makeGrubConfig, namingUndone},
		},
		{
			"when grep fails on the release undone",
			[]runnertest.Answer{exited(0), exited(2)},
			grepFailed,
			[]runner.Command{makeGrubConfig, namingUndone},
		},
		{
			"when grep does not start",
			[]runnertest.Answer{exited(0), {Err: errCannotStart}},
			errCannotStart.Error(),
			[]runner.Command{makeGrubConfig, namingUndone},
		},
		{
			"when no file names the running release",
			[]runnertest.Answer{exited(0), exited(1), exited(1)},
			noneNamesRunning,
			[]runner.Command{makeGrubConfig, namingUndone, namingRunning},
		},
		{
			"when grep fails on the running release",
			[]runnertest.Answer{exited(0), exited(1), exited(2)},
			grepFailed,
			[]runner.Command{makeGrubConfig, namingUndone, namingRunning},
		},
	}
}

func TestRevertBootloaderFails(t *testing.T) {
	t.Parallel()

	for _, tt := range revertBootloaderFailures() {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := undoRun(t)
			step := run.revertStep(t, bootloaderName, false)
			run.runner.Script(tt.answers...)

			assert.Equal(t, pipeline.Fail(tt.want), step.Run(t.Context(), run.env()))
			assert.Equal(t, tt.commands, run.runner.Commands())
			assert.Empty(t, run.out.String())
		})
	}
}

func TestRevertBootloaderPretend(t *testing.T) {
	t.Parallel()

	const checkLine = "would check, as root, that none of " + grubConfig + ", " + entriesDir +
		" names the kernel undone, and that one of them names the running kernel, " + runningRelease

	tests := []struct {
		name    string
		command []string
		lines   []string
	}{
		{
			withACommand,
			[]string{grubMkconfig, "-o", grubConfig},
			[]string{"would run, as root: grub-mkconfig -o " + grubConfig, "then " + checkLine},
		},
		{withoutACommand, []string{}, []string{checkLine}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := undoRun(t)
			run.cfg.Kernel.Steps.Bootloader.Command = tt.command
			run.cfg.Kernel.Steps.Bootloader.CheckFiles = config.Entries{grubConfig, entriesDir}
			step := run.revertStep(t, bootloaderName, true)

			lines, err := step.Pretend(t.Context(), run.env())
			require.NoError(t, err)
			assert.Equal(t, tt.lines, lines)
			assert.Empty(t, run.runner.Commands(), "nothing run")
		})
	}
}

func TestRevertBootloaderIsOffWithTheUpgrades(t *testing.T) {
	t.Parallel()

	run := undoRun(t)
	run.cfg.Kernel.Steps.Bootloader.Enabled = false
	delete(run.root, relativeTo(grubConfig))

	assert.False(t, run.revertStep(t, bootloaderName, false).Enabled(), "a bootloader turned off is not checked")
}

func TestKernelRevertRefusesABootloaderThatIsNotSetUp(t *testing.T) {
	t.Parallel()

	for _, pretend := range []bool{false, true} {
		run := undoRun(t)
		delete(run.root, relativeTo(grubConfig))

		all, err := run.revertSteps(t, pretend)
		require.ErrorIs(t, err, steps.ErrBootloaderNotSetUp)
		require.EqualError(t, err, "none of the bootloader's check files is there, "+grubConfig+notSetUp)
		assert.Nil(t, all)
		assert.Equal(t, []runner.Command{unameQuery}, run.runner.Commands(), "no backup read")
	}
}
