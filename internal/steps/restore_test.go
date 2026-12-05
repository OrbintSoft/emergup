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

	concluding.Conclude(t.Context(), run.env(), report)

	return plain(run.runner.Commands()[before:])
}

// installedFine are the answers of an install that succeeds.
func installedFine() []runnertest.Answer {
	return []runnertest.Answer{printed(bootListing)}
}

func TestInstallPutsTheBootloadersFilesBackWhenAStepFromItOnFailed(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name       string
		installing []runnertest.Answer
		failed     string
	}{
		{"initramfs", installedFine(), initramfsName},
		{"bootloader", installedFine(), bootloaderName},
		{
			"install itself",
			[]runnertest.Answer{printed(bootListing), exited(0), exited(0), exited(0), exited(2)},
			installName,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := installRun(t)

			commands := concluded(t, run, tt.installing,
				stepsEnded(pipeline.RunFailed, map[string]pipeline.Status{tt.failed: pipeline.Failed}),
				printed(grubIsAFile))
			assert.Equal(t, []runner.Command{kindsOfGrub, grubBack}, commands,
				"a file copied back over, root to root")
			assert.Equal(t, putBack+grubConfig+runAgain, run.out.String())
		})
	}
}

func TestInstallPutsADirectoryBackAsItWas(t *testing.T) {
	t.Parallel()

	run := installRun(t)
	run.root[relativeTo(entriesDir)+"/gentoo.conf"] = &fstest.MapFile{Data: []byte("title Gentoo\n")}
	run.cfg.Kernel.Steps.Bootloader.CheckFiles = config.Entries{grubConfig, entriesDir}

	commands := concluded(t, run, installedFine(),
		stepsEnded(pipeline.RunFailed, map[string]pipeline.Status{bootloaderName: pipeline.Failed}),
		printed(grubIsAFile+"d "+savedEntries+"\n"))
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

			commands := concluded(t, run, installedFine(),
				stepsEnded(pipeline.RunFailed, map[string]pipeline.Status{initramfsName: pipeline.Failed}),
				tt.answers...)
			assert.Equal(t, tt.commands, commands)
			assert.Equal(t, couldNot+tt.why+theyAreIn, run.out.String())
		})
	}
}

func TestInstallStopsPuttingBackAtTheFirstFailure(t *testing.T) {
	t.Parallel()

	run := installRun(t)
	run.root[relativeTo(entriesDir)+"/gentoo.conf"] = &fstest.MapFile{Data: []byte("title Gentoo\n")}
	run.cfg.Kernel.Steps.Bootloader.CheckFiles = config.Entries{entriesDir, grubConfig}

	commands := concluded(t, run, installedFine(),
		stepsEnded(pipeline.RunFailed, map[string]pipeline.Status{initramfsName: pipeline.Failed}),
		printed(grubIsAFile+"d "+savedEntries+"\n"), exited(1))
	assert.Equal(t, []runner.Command{
		kindsOfSaved(savedEntries, savedGrubCopy), elevated("rm", "--recursive", "--force", "--", entriesDir),
	}, commands)
	assert.Equal(t, couldNot+"rm exited with status 1"+theyAreIn, run.out.String())
}
