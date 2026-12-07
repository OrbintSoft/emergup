// SPDX-License-Identifier: GPL-3.0-or-later

package steps_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/runner/runnertest"
)

// What the end of a run tells of the new kernel installed.
const (
	rebootInto          = "reboot to boot the new kernel, " + newRelease + ": emergup never reboots"
	goBack              = "if it does not boot, boot the old one, " + runningRelease + ", and run emergup kernel revert"
	bootloaderUnchecked = "bootloader was skipped: the bootloader's configuration was not checked for the new kernel"
)

// ended runs the select step of run, which selects the newest tree, its
// backup step, then, when modules has answers, its modules step answered
// with them, then its install step, whose commands answer installing, all
// of the same steps; then it tells the install step how the run went,
// report, its commands answered with answers, and returns what it tells
// at the end of the run. The output is the conclusion's alone.
func ended(t *testing.T, run *kernelRun, modules, installing []runnertest.Answer, report pipeline.Report,
	answers ...runnertest.Answer,
) []pipeline.Note {
	t.Helper()

	all := run.steps(t)
	require.Equal(t, pipeline.Success(), stepNamed(t, all, selectName).Run(t.Context(), run.env()))

	run.runner.Script(printed(vdbPath))
	require.Equal(t, pipeline.Success(), stepNamed(t, all, backupName).Run(t.Context(), run.env()))

	if modules != nil {
		run.runner.Script(modules...)
		require.Equal(t, pipeline.Success(), stepNamed(t, all, modulesName).Run(t.Context(), run.env()))
	}

	run.runner.Script(installing...)
	stepNamed(t, all, installName).Run(t.Context(), run.env())

	concluding, isConcluding := stepNamed(t, all, installName).(pipeline.Concluding)
	require.True(t, isConcluding)

	run.runner.Script(answers...)
	run.out.Reset()

	return concluding.Conclude(t.Context(), run.env(), report)
}

// rebootNote is what the end of a run tells once the new kernel is
// installed, with rows after how to go back.
func rebootNote(rows ...string) []pipeline.Note {
	return []pipeline.Note{{Text: rebootInto, Rows: append([]string{goBack}, rows...)}}
}

func TestTheEndSaysToRebootIntoTheNewKernelAndHowToGoBack(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name   string
		change func(*kernelRun)
		report pipeline.Report
	}{
		{"when the run succeeded", nil, stepsEnded(pipeline.RunFinished, nil)},
		{
			"when only a step before install failed", nil,
			stepsEnded(pipeline.RunFailed, map[string]pipeline.Status{buildName: pipeline.Failed}),
		},
		{
			"when the bootloader is turned off, and its files not saved",
			func(run *kernelRun) { run.cfg.Kernel.Steps.Bootloader.Enabled = false },
			stepsEnded(pipeline.RunFinished, map[string]pipeline.Status{bootloaderName: pipeline.Disabled}),
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := installRun(t)
			if tt.change != nil {
				tt.change(run)
			}

			assert.Equal(t, rebootNote(), ended(t, run, nil, installedFine(), tt.report))
			assert.Empty(t, run.out.String(), "told at the end, in the summary")
		})
	}
}

func TestTheEndNamesTheExternalModulesLeftWithoutAPackage(t *testing.T) {
	t.Parallel()

	rebuilt := []runnertest.Answer{
		owning(runningModules, nvidiaDrivers+"-580.95-r1", broadcomSta+"-6.30"), exited(0), exited(0),
		owning(newModules, broadcomSta+"-6.30", nvidiaDrivers+"-580.95-r1"),
	}

	run := installRun(t)
	assert.Equal(t, rebootNote("the external modules of "+runningRelease+", of "+broadcomSta+", "+nvidiaDrivers+
		", stay in "+runningModules+" without a package: the revert makes them Portage's again"),
		ended(t, run, rebuilt, installedFine(), stepsEnded(pipeline.RunFinished, nil)))

	none := installRun(t)
	assert.Equal(t, rebootNote(), ended(t, none, []runnertest.Answer{noOwners(), exited(0)}, installedFine(),
		stepsEnded(pipeline.RunFinished, nil)), "no external module rebuilt")

	failed := installRun(t)
	assert.Equal(t, rebootNote(), ended(t, failed, rebuilt, installedFine(),
		stepsEnded(pipeline.RunFailed, map[string]pipeline.Status{modulesName: pipeline.Failed})),
		"the rebuild failed, passed over")
}

// unpackagedInstallRun returns an installRun with the modules of an
// unpackagedRun, none of them a package's, whose new kernel has wl.ko and
// whose unpackaged-rebuild-command builds the nvidia modules for it.
func unpackagedInstallRun(t *testing.T) *kernelRun {
	t.Helper()

	run := installRun(t)
	unpackaged := unpackagedRun(t)

	for file, data := range unpackaged.root {
		if strings.HasPrefix(file, "lib/modules/") {
			run.root[file] = data
		}
	}

	run.root["lib/modules/"+newRelease+"/extra/wl.ko"] = &fstest.MapFile{Data: []byte("module\n")}
	run.cfg.Kernel.Steps.Modules.UnpackagedRebuildCommand = []string{"sh", driverRun, kernelNameArg}
	withNewNvidia(run, driverRebuild)

	return run
}

func TestTheEndNamesTheModulesNoPackageInstalledBuiltForTheNewKernel(t *testing.T) {
	t.Parallel()

	run := unpackagedInstallRun(t)

	assert.Equal(t, rebootNote("the modules that no package installed, nvidia, nvidia-drm, wl, are built for the "+
		"new kernel too"), ended(t, run, []runnertest.Answer{noOwners(), exited(0), exited(0)}, installedFine(),
		stepsEnded(pipeline.RunFinished, nil)), "and no package has modules")
}

func TestTheEndDoesNotNameTheModulesNoPackageInstalledWhenTheirStepFailed(t *testing.T) {
	t.Parallel()

	run := unpackagedInstallRun(t)

	assert.Equal(t, rebootNote(), ended(t, run, []runnertest.Answer{noOwners(), exited(0), exited(0)}, installedFine(),
		stepsEnded(pipeline.RunFailed, map[string]pipeline.Status{modulesName: pipeline.Failed})),
		"an earlier attempt failed, passed over")
}

func TestTheEndSaysThatABootloaderSkippedCheckedNothing(t *testing.T) {
	t.Parallel()

	run := installRun(t)
	assert.Equal(t, rebootNote(bootloaderUnchecked), ended(t, run, nil, installedFine(),
		stepsEnded(pipeline.RunFinished, map[string]pipeline.Status{bootloaderName: pipeline.Skipped})))
}

func TestTheEndSaysNothingWithoutTheNewKernelInstalled(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name       string
		installing []runnertest.Answer
		report     pipeline.Report
		answers    []runnertest.Answer
	}{
		{
			"when a step after install failed, its files put back", installedFine(), failedAt(initramfsName),
			[]runnertest.Answer{printed(grubIsAFile)},
		},
		{
			"when clean failed, its files put back", installedFine(), failedAt(cleanName),
			[]runnertest.Answer{printed(grubIsAFile)},
		},
		{
			"when install failed",
			[]runnertest.Answer{printed(bootListing), exited(0), exited(0), exited(0), exited(2)},
			stepsEnded(pipeline.RunFailed, map[string]pipeline.Status{installName: pipeline.Failed}),
			[]runnertest.Answer{printed(grubIsAFile)},
		},
		{
			"when the run stopped before the install ended",
			[]runnertest.Answer{printed(bootListing), exited(0), exited(0), exited(0), exited(2)},
			stepsEnded(pipeline.RunStopped, map[string]pipeline.Status{installName: pipeline.Stopped}), nil,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := installRun(t)
			run.keys.keys = append(run.keys.keys, 'y')
			assert.Nil(t, ended(t, run, nil, tt.installing, tt.report, tt.answers...))
		})
	}
}

func TestAStoppedRunSaysHowToGoBack(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name   string
		status pipeline.Status
	}{
		{"at a question", pipeline.Stopped},
		{"by an interruption that failed the step", pipeline.Failed},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := installRun(t)
			assert.Equal(t, []pipeline.Note{{
				Text: "if the new kernel, " + newRelease + ", does not boot, boot the old one, " + runningRelease +
					", and run emergup kernel revert",
			}}, ended(t, run, nil, installedFine(),
				stepsEnded(pipeline.RunStopped, map[string]pipeline.Status{initramfsName: tt.status})))
			assert.Equal(t, "==> the run stopped once the bootloader's files were saved: the bootloader may boot the "+
				"new kernel; its files from before the install are in "+bootloaderDir+"\n", run.out.String(),
				"and nothing put back")
		})
	}
}
