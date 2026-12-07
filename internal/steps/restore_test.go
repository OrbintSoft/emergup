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
	"github.com/OrbintSoft/emergup/internal/ui"
)

// What the install step says when it concludes, and its saved copies.
const (
	savedGrubCopy = bootloaderDir + grubConfig
	savedEntries  = bootloaderDir + entriesDir
	putBack       = "==> the bootloader's files saved before the install are put back, so that the old kernel, " +
		runningRelease + ", boots: "
	runAgain    = "; once the failure is fixed, run emergup kernel again\n"
	couldNot    = "==> could not put the bootloader's files back: "
	theyAreIn   = "; they are in " + bootloaderDir + ", and the bootloader may boot the new kernel\n"
	grubIsAFile = "f " + savedGrubCopy + "\n"
)

// The commands that put GRUB's configuration back.
//
//nolint:gochecknoglobals // The commands of every conclusion that puts GRUB's configuration back.
var (
	kindsOfGrub = kindsOfSaved(savedGrubCopy)
	grubBack    = elevated("cp", "--archive", "--", savedGrubCopy, grubConfig)
)

// kindsOfSaved is the query, as root, of the kinds of the saved copies.
func kindsOfSaved(copies ...string) runner.Command {
	return runner.Command{
		Args: append(append([]string{findProgram}, copies...), maxdepthFlag, "0", printfFlag, "%y %p\n"),
		Mode: runner.Capture, Root: true,
	}
}

// stepsEnded returns the report of a kernel run whose steps ended with
// statuses, by name, and that ended with result.
func stepsEnded(result pipeline.Result, statuses map[string]pipeline.Status) pipeline.Report {
	report := pipeline.Report{Result: result}

	for _, name := range config.KernelStepNames() {
		status, isSet := statuses[name]
		if !isSet {
			status = pipeline.Succeeded
		}

		report.Steps = append(report.Steps, pipeline.StepReport{Name: name, Status: status})
	}

	return report
}

// concluded runs the select step of run, then its install step, which
// backup ran before and whose commands answer installing, then tells the
// install step how the run went, report, its commands answered with
// answers. It returns the commands of the conclusion; the output is its
// alone.
func concluded(t *testing.T, run *kernelRun, installing []runnertest.Answer, report pipeline.Report,
	answers ...runnertest.Answer,
) []runner.Command {
	t.Helper()

	commands, _ := concludedWith(t, run, installing, report, answers...)

	return commands
}

// concludedWith is concluded, which returns the notes of the end too.
func concludedWith(t *testing.T, run *kernelRun, installing []runnertest.Answer, report pipeline.Report,
	answers ...runnertest.Answer,
) ([]runner.Command, []pipeline.Note) {
	t.Helper()

	all := run.steps(t)
	require.Equal(t, pipeline.Success(), stepNamed(t, all, selectName).Run(t.Context(), run.env()))

	run.runner.Script(printed(vdbPath))
	require.Equal(t, pipeline.Success(), stepNamed(t, all, backupName).Run(t.Context(), run.env()))

	run.runner.Script(installing...)
	stepNamed(t, all, installName).Run(t.Context(), run.env())

	concluding, isConcluding := stepNamed(t, all, installName).(pipeline.Concluding)
	require.True(t, isConcluding)

	before := len(run.runner.Commands())
	run.runner.Script(answers...)
	run.out.Reset()

	notes := concluding.Conclude(t.Context(), run.env(), report)

	return plain(run.runner.Commands()[before:]), notes
}

// installedFine are the answers of an install that succeeds.
func installedFine() []runnertest.Answer {
	return []runnertest.Answer{printed(bootListing)}
}

// installFailing are the answers of an install whose command fails, once
// it saved the bootloader's files.
func installFailing() []runnertest.Answer {
	return []runnertest.Answer{printed(bootListing), exited(0), exited(0), exited(0), exited(2)}
}

// failedAt is the report of a kernel run whose step failed failed.
func failedAt(failed string) pipeline.Report {
	return stepsEnded(pipeline.RunFailed, map[string]pipeline.Status{failed: pipeline.Failed})
}

// failedSaying is what install says once failed, a step after it, failed:
// what it may put back, before it asks.
func failedSaying(failed string) string {
	return "==> " + failed + " failed once the new kernel was installed: the bootloader's files saved before the " +
		"install, " + grubConfig + ", can be put back, so that the old kernel, " + runningRelease + ", boots\n"
}

// What install asks once a step after it failed: whether to put the
// bootloader's files back, as usual, or, once clean failed, to keep the
// configuration.
const (
	putBackAsked   = "==> Put them back? [Y/s/?] "
	keepAsked      = "==> Put them back? [S/y/?] "
	putThemBack    = "put them back"
	configKept     = "leave the configuration as it is"
	notPutBackKept = "==> the bootloader's files saved before the install are not put back: the bootloader may " +
		"boot the new kernel, which "
	filesAreIn     = " failed for; they are in " + bootloaderDir + "\n"
	cleanFailedRow = "clean failed: what it did not take out of the world set or remove stays installed, which " +
		"the clean of the next upgrade takes care of"
	ifItDoesNotBoot = "if the new kernel, " + newRelease + ", does not boot, boot the old one, " + runningRelease +
		", and run emergup kernel revert"
)

func TestInstallPutsTheBootloadersFilesBackWhenItFailed(t *testing.T) {
	t.Parallel()

	run := installRun(t)

	commands, notes := concludedWith(t, run, installFailing(), failedAt(installName), printed(grubIsAFile))
	assert.Equal(t, []runner.Command{kindsOfGrub, grubBack}, commands, "a file copied back over, root to root")
	assert.Equal(t, putBack+grubConfig+runAgain, run.out.String(), "without asking")
	assert.Nil(t, notes)
}

func TestInstallAsksWhetherToPutTheBootloadersFilesBackWhenALaterStepFailed(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		failed string
		key    rune
		asked  string
	}{
		{initramfsName, ui.KeyEnter, putBackAsked},
		{bootloaderName, 'y', putBackAsked},
		{cleanName, 'y', keepAsked},
	} {
		t.Run(tt.failed, func(t *testing.T) {
			t.Parallel()

			run := installRun(t)
			run.keys.keys = append(run.keys.keys, tt.key)

			commands, notes := concludedWith(t, run, installedFine(), failedAt(tt.failed), printed(grubIsAFile))
			assert.Equal(t, []runner.Command{kindsOfGrub, grubBack}, commands)
			assert.Equal(t, failedSaying(tt.failed)+tt.asked+putThemBack+"\n"+putBack+grubConfig+runAgain,
				run.out.String())
			assert.Nil(t, notes)
		})
	}
}

func TestInstallLeavesTheBootloadersConfigurationWhenAsked(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		failed string
		key    rune
		asked  string
		said   string
		notes  []pipeline.Note
	}{
		{
			initramfsName, 's', putBackAsked, notPutBackKept + initramfsName + filesAreIn,
			[]pipeline.Note{{Text: ifItDoesNotBoot}},
		},
		{
			bootloaderName, 's', putBackAsked, notPutBackKept + bootloaderName + filesAreIn,
			[]pipeline.Note{{Text: ifItDoesNotBoot}},
		},
		{cleanName, ui.KeyEnter, keepAsked, "", rebootNote(cleanFailedRow)},
	} {
		t.Run(tt.failed, func(t *testing.T) {
			t.Parallel()

			run := installRun(t)
			run.keys.keys = append(run.keys.keys, tt.key)

			commands, notes := concludedWith(t, run, installedFine(), failedAt(tt.failed))
			assert.Empty(t, commands)
			assert.Equal(t, failedSaying(tt.failed)+tt.asked+configKept+"\n"+tt.said, run.out.String())
			assert.Equal(t, tt.notes, notes)
		})
	}
}

func TestInstallTakesTheUsualAnswerUnderYes(t *testing.T) {
	t.Parallel()

	putting := installRun(t)
	putting.yes = true

	commands := concluded(t, putting, installedFine(), failedAt(initramfsName), printed(grubIsAFile))
	assert.Equal(t, []runner.Command{kindsOfGrub, grubBack}, commands)
	assert.Equal(t, failedSaying(initramfsName)+putBackAsked+putThemBack+" (--yes)\n"+putBack+grubConfig+runAgain,
		putting.out.String())

	keeping := installRun(t)
	keeping.yes = true

	commands, notes := concludedWith(t, keeping, installedFine(), failedAt(cleanName))
	assert.Empty(t, commands)
	assert.Equal(t, failedSaying(cleanName)+keepAsked+configKept+" (--yes)\n", keeping.out.String())
	assert.Equal(t, rebootNote(cleanFailedRow), notes)
}

func TestInstallPutsNothingBackWhenItsQuestionIsNotAnswered(t *testing.T) {
	t.Parallel()

	run := installRun(t)

	commands, notes := concludedWith(t, run, installedFine(), failedAt(bootloaderName))
	assert.Empty(t, commands)
	assert.Equal(t, failedSaying(bootloaderName)+putBackAsked+"\n"+
		"==> the question went unanswered: the bootloader's files saved before the install are not put back, and "+
		"the bootloader may boot the new kernel; they are in "+bootloaderDir+"\n", run.out.String())
	assert.Equal(t, []pipeline.Note{{Text: ifItDoesNotBoot}}, notes)
}

func TestTheEndWithNothingSavedIsAsTheRunLeftTheConfiguration(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name   string
		report pipeline.Report
		notes  []pipeline.Note
	}{
		{"once initramfs failed, as if put back", failedAt(initramfsName), nil},
		{
			"once the run stopped",
			stepsEnded(pipeline.RunStopped, map[string]pipeline.Status{initramfsName: pipeline.Stopped}),
			[]pipeline.Note{{Text: ifItDoesNotBoot}},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := installRun(t)
			run.cfg.Kernel.Steps.Bootloader.Enabled = false

			commands, notes := concludedWith(t, run, installedFine(), tt.report)
			assert.Empty(t, commands)
			assert.Empty(t, run.out.String(), "nothing saved, nothing asked")
			assert.Equal(t, tt.notes, notes)
		})
	}
}

func TestTheEndOfACleanThatFailedWithNothingSavedSaysToReboot(t *testing.T) {
	t.Parallel()

	run := installRun(t)
	run.cfg.Kernel.Steps.Bootloader.Enabled = false

	commands, notes := concludedWith(t, run, installedFine(), failedAt(cleanName))
	assert.Empty(t, commands)
	assert.Empty(t, run.out.String(), "nothing saved, nothing asked")
	assert.Equal(t, rebootNote(cleanFailedRow), notes)
}

func TestInstallPutsADirectoryBackAsItWas(t *testing.T) {
	t.Parallel()

	run := installRun(t)
	run.root[relativeTo(entriesDir)+"/gentoo.conf"] = &fstest.MapFile{Data: []byte("title Gentoo\n")}
	run.cfg.Kernel.Steps.Bootloader.CheckFiles = config.Entries{grubConfig, entriesDir}

	commands := concluded(t, run, installFailing(), failedAt(installName), printed(grubIsAFile+"d "+savedEntries+"\n"))
	assert.Equal(t, []runner.Command{
		kindsOfSaved(savedGrubCopy, savedEntries), grubBack,
		elevated("rm", "--recursive", "--force", "--", entriesDir),
		elevated("cp", "--archive", "--", savedEntries, entriesDir),
	}, commands, "the directory removed, then its saved copy put back: no entry the install added is left")
	assert.Equal(t, putBack+grubConfig+", "+entriesDir+runAgain, run.out.String())
}

func TestInstallPutsNothingBack(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name   string
		change func(*kernelRun)
		report pipeline.Report
	}{
		{"when the run succeeded", nil, stepsEnded(pipeline.RunFinished, nil)},
		{
			"when a step from install on was skipped", nil,
			stepsEnded(pipeline.RunFinished, map[string]pipeline.Status{bootloaderName: pipeline.Skipped}),
		},
		{
			"when only a step before install failed", nil,
			stepsEnded(pipeline.RunFailed, map[string]pipeline.Status{buildName: pipeline.Failed}),
		},
		{
			"when the bootloader is turned off",
			func(run *kernelRun) { run.cfg.Kernel.Steps.Bootloader.Enabled = false },
			stepsEnded(pipeline.RunFailed, map[string]pipeline.Status{initramfsName: pipeline.Failed}),
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := installRun(t)
			if tt.change != nil {
				tt.change(run)
			}

			assert.Empty(t, concluded(t, run, installedFine(), tt.report))
			assert.Empty(t, run.out.String())
		})
	}
}

func TestInstallPutsNothingBackWhenItSavedNothing(t *testing.T) {
	t.Parallel()

	run := installRun(t)

	commands := concluded(t, run, []runnertest.Answer{exited(1)},
		stepsEnded(pipeline.RunFailed, map[string]pipeline.Status{installName: pipeline.Failed}))
	assert.Empty(t, commands, "find failed before the bootloader's files were saved")
	assert.Empty(t, run.out.String())
}

func TestInstallSaysWhereTheFilesAreWhenTheRunStopped(t *testing.T) {
	t.Parallel()

	run := installRun(t)

	commands := concluded(t, run, installedFine(),
		stepsEnded(pipeline.RunStopped, map[string]pipeline.Status{initramfsName: pipeline.Stopped}))
	assert.Empty(t, commands, "nothing run once the run stopped")
	assert.Equal(t, "==> the run stopped once the bootloader's files were saved: the bootloader may boot the "+
		"new kernel; its files from before the install are in "+bootloaderDir+"\n", run.out.String())
}

func TestInstallSaysWhenItCannotPutTheFilesBack(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name     string
		answers  []runnertest.Answer
		why      string
		commands []runner.Command
	}{
		{
			"when find does not start",
			[]runnertest.Answer{{Err: errCannotStart}},
			errCannotStart.Error(),
			[]runner.Command{kindsOfGrub},
		},
		{
			"when the saved copy is missing",
			[]runnertest.Answer{exited(1)},
			"the saved copy of " + grubConfig + ", " + savedGrubCopy + ", is missing",
			[]runner.Command{kindsOfGrub},
		},
		{
			"when cp fails",
			[]runnertest.Answer{printed(grubIsAFile), exited(1)},
			"cp exited with status 1",
			[]runner.Command{kindsOfGrub, grubBack},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := installRun(t)

			run.yes = true

			commands, notes := concludedWith(t, run, installedFine(), failedAt(initramfsName), tt.answers...)
			assert.Equal(t, tt.commands, commands)
			assert.Equal(t, failedSaying(initramfsName)+putBackAsked+putThemBack+" (--yes)\n"+couldNot+tt.why+theyAreIn,
				run.out.String())
			assert.Equal(t, []pipeline.Note{{Text: ifItDoesNotBoot}}, notes, "the bootloader may boot the new kernel")
		})
	}
}

func TestInstallStopsPuttingBackAtTheFirstFailure(t *testing.T) {
	t.Parallel()

	run := installRun(t)
	run.root[relativeTo(entriesDir)+"/gentoo.conf"] = &fstest.MapFile{Data: []byte("title Gentoo\n")}
	run.cfg.Kernel.Steps.Bootloader.CheckFiles = config.Entries{entriesDir, grubConfig}

	commands := concluded(t, run, installFailing(), failedAt(installName), printed(grubIsAFile+"d "+savedEntries+"\n"),
		exited(1))
	assert.Equal(t, []runner.Command{
		kindsOfSaved(savedEntries, savedGrubCopy), elevated("rm", "--recursive", "--force", "--", entriesDir),
	}, commands)
	assert.Equal(t, couldNot+"rm exited with status 1"+theyAreIn, run.out.String())
}
