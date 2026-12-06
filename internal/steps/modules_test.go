// SPDX-License-Identifier: GPL-3.0-or-later

package steps_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/runner/runnertest"
	"github.com/OrbintSoft/emergup/internal/ui"
)

// The modules step, the packages with external modules of its tests, and
// where those of a release go.
const (
	modulesName     = "modules"
	broadcomSta     = "net-wireless/broadcom-sta"
	runningModules  = "/lib/modules/" + runningRelease
	newModules      = "/lib/modules/" + newRelease
	nothingRebuilt  = "==> no package has modules for the running kernel, 6.12.5-gentoo: nothing to rebuild\n"
	modulesNotFound = "could not find the packages with modules for "
	modulesTarget   = "modules_install"
	moduleRebuild   = "@module-rebuild"
	pretendInstall  = "would run in the chosen tree, as root: make modules_install"
)

// The commands of the modules step of modulesRun.
//
//nolint:gochecknoglobals // The commands every modules step of modulesRun runs.
var (
	runningOwners  = ownersOfModules(runningModules)
	newOwners      = ownersOfModules(newModules)
	installModules = runner.Command{
		Args: []string{makeProgram, modulesTarget}, Mode: runner.Stream, Root: true, Dir: newTree,
	}
	rebuildModules = runner.Command{
		Args: []string{emerge, oneshotFlag, "--usepkg=n", moduleRebuild}, Mode: runner.Stream, Root: true,
	}
)

// ownersOfModules returns the query of the packages that own files under
// dir.
func ownersOfModules(dir string) runner.Command {
	return runner.Command{Args: ownersArgs(dir), Mode: runner.Query, Root: false}
}

// owning returns what portageq owners prints for packages, each owning
// dir.
func owning(dir string, packages ...string) runnertest.Answer {
	var output strings.Builder
	for _, pkg := range packages {
		output.WriteString(pkg + ": " + dir + "\n")
	}

	return printed(output.String())
}

// noOwners is the answer of portageq owners when no package owns the files.
func noOwners() runnertest.Answer {
	return exited(1)
}

// modulesRun returns a selectRun whose tree linux-6.12.8-gentoo is built,
// for the release 6.12.8-gentoo.
func modulesRun(t *testing.T) *kernelRun {
	t.Helper()

	run := selectRun(t, ui.KeyEnter)
	run.root[newReleaseFile] = &fstest.MapFile{Data: []byte(newRelease + "\n")}

	return run
}

// modulesInstalled runs the select step of run, which selects the newest
// tree, then its modules step, of the same steps, answered with answers,
// once for each slice of answers. It returns how the last one ended, the
// commands of all of them, without their input; the output is theirs
// alone.
func modulesInstalled(t *testing.T, run *kernelRun, answers ...[]runnertest.Answer) (
	pipeline.Outcome, []runner.Command,
) {
	t.Helper()

	all := run.steps(t)
	require.Equal(t, pipeline.Success(), stepNamed(t, all, selectName).Run(t.Context(), run.env()))

	before := len(run.runner.Commands())
	run.out.Reset()

	var outcome pipeline.Outcome

	for _, each := range answers {
		run.runner.Script(each...)
		outcome = stepNamed(t, all, modulesName).Run(t.Context(), run.env())
	}

	return outcome, plain(run.runner.Commands()[before:])
}

func TestModulesTakesItsConfiguration(t *testing.T) {
	t.Parallel()

	run := modulesRun(t)
	step := run.step(t, modulesName)

	assert.True(t, step.Enabled())
	assert.Equal(t, "install the new kernel's modules", step.Title())

	_, isSelfConfirming := step.(pipeline.SelfConfirming)
	assert.False(t, isSelfConfirming, "the run asks whether to run it")

	disabled := modulesRun(t)
	disabled.cfg.Kernel.Steps.Modules.Enabled = false
	assert.False(t, disabled.step(t, modulesName).Enabled())
}

func TestModulesRebuildsTheExternalModulesForTheNewKernel(t *testing.T) {
	t.Parallel()

	run := modulesRun(t)

	outcome, commands := modulesInstalled(t, run, []runnertest.Answer{
		owning(runningModules, nvidiaDrivers+"-580.95-r1", broadcomSta+"-6.30.223.271-r7", broadcomSta+"-6.30-r1"),
		exited(0), exited(0),
		owning(newModules, broadcomSta+"-6.30.223.271-r7", nvidiaDrivers+"-580.95-r1"),
	})
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{runningOwners, installModules, rebuildModules, newOwners}, commands,
		"the queries unprivileged, the install and the rebuild as root")
	assert.Equal(t, "==> the external modules of 2 packages are built for 6.12.8-gentoo: "+
		broadcomSta+", "+nvidiaDrivers+"\n", run.out.String(), "each package once, whatever its versions")
}

func TestModulesRebuildsNothingWithoutExternalModules(t *testing.T) {
	t.Parallel()

	run := modulesRun(t)

	outcome, commands := modulesInstalled(t, run, []runnertest.Answer{noOwners()})
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{runningOwners, installModules}, commands)
	assert.Equal(t, nothingRebuilt, run.out.String())
}

func TestModulesFailsNamingThePackagesWithoutModulesForTheNewKernel(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		after runnertest.Answer
		want  string
	}{
		{
			"one of them", owning(newModules, broadcomSta+"-6.30.223.271-r7"),
			"the rebuild left " + nvidiaDrivers + " without modules for 6.12.8-gentoo",
		},
		{
			"none of them", noOwners(),
			"the rebuild left " + broadcomSta + ", " + nvidiaDrivers + " without modules for 6.12.8-gentoo",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := modulesRun(t)

			outcome, _ := modulesInstalled(t, run, []runnertest.Answer{
				owning(runningModules, nvidiaDrivers+"-580.95-r1", broadcomSta+"-6.30.223.271-r7"),
				exited(0), exited(0), tt.after,
			})
			assert.Equal(t, pipeline.Fail(tt.want), outcome)
		})
	}
}

func TestModulesChecksTheSamePackagesWhenRunAgain(t *testing.T) {
	t.Parallel()

	run := modulesRun(t)

	outcome, commands := modulesInstalled(t, run,
		[]runnertest.Answer{owning(runningModules, nvidiaDrivers+"-580.95-r1"), exited(0), exited(1)},
		[]runnertest.Answer{exited(0), owning(newModules, nvidiaDrivers+"-580.95-r1")},
	)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{
		runningOwners, installModules, rebuildModules, rebuildModules, newOwners,
	}, commands, "the packages found once: the rebuild may have taken theirs from the running kernel")
	assert.True(t, strings.HasPrefix(run.out.String(), "==> an earlier attempt installed the new kernel's modules: "+
		"make modules_install does not run again, as it removes those under /lib/modules/"+newRelease+"/kernel\n"),
		run.out.String())
}

func TestModulesTakesItsCommands(t *testing.T) {
	t.Parallel()

	run := modulesRun(t)
	run.cfg.Kernel.Steps.Modules.Command = []string{makeProgram, llvmOption, modulesTarget}
	run.cfg.Kernel.Steps.Modules.RebuildCommand = []string{emerge, oneshotFlag, moduleRebuild}

	outcome, commands := modulesInstalled(t, run, []runnertest.Answer{
		owning(runningModules, nvidiaDrivers+"-580.95-r1"), exited(0), exited(0),
		owning(newModules, nvidiaDrivers+"-580.95-r1"),
	})
	assert.Equal(t, pipeline.Success(), outcome)
	require.Len(t, commands, 4)
	assert.Equal(t, []string{makeProgram, llvmOption, modulesTarget}, commands[1].Args)
	assert.Equal(t, []string{emerge, oneshotFlag, moduleRebuild}, commands[2].Args)
}

func TestModulesFails(t *testing.T) {
	t.Parallel()

	owned := owning(runningModules, nvidiaDrivers+"-580.95-r1")

	tests := []struct {
		name     string
		answers  []runnertest.Answer
		want     string
		commands []runner.Command
	}{
		{
			"when the packages with modules cannot be found",
			[]runnertest.Answer{exited(2)},
			modulesNotFound + "the running kernel: qfile exited with status 2",
			[]runner.Command{runningOwners},
		},
		{
			"when portageq does not run",
			[]runnertest.Answer{{Err: errNoPortageq}},
			modulesNotFound + "the running kernel: " + errNoPortageq.Error(),
			[]runner.Command{runningOwners},
		},
		{
			"when the modules are not installed",
			[]runnertest.Answer{owned, exited(2)},
			makeFailed,
			[]runner.Command{runningOwners, installModules},
		},
		{
			"when the rebuild fails",
			[]runnertest.Answer{owned, exited(0), exited(1)},
			"emerge exited with status 1",
			[]runner.Command{runningOwners, installModules, rebuildModules},
		},
		{
			"when the packages with modules for the new kernel cannot be found",
			[]runnertest.Answer{owned, exited(0), exited(0), exited(2)},
			modulesNotFound + "6.12.8-gentoo: qfile exited with status 2",
			[]runner.Command{runningOwners, installModules, rebuildModules, newOwners},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := modulesRun(t)

			outcome, commands := modulesInstalled(t, run, tt.answers)
			assert.Equal(t, pipeline.Fail(tt.want), outcome)
			assert.Equal(t, tt.commands, commands)
		})
	}
}

func TestModulesFailsWithoutAKernelBuilt(t *testing.T) {
	t.Parallel()

	run := modulesRun(t)
	delete(run.root, newReleaseFile)

	outcome, commands := modulesInstalled(t, run, nil)
	assert.Equal(t, pipeline.Fail("could not read the release built in linux-6.12.8-gentoo: open "+newReleaseFile+
		": file does not exist"), outcome)
	assert.Empty(t, commands, "nothing installed")
}

func TestModulesFailsWithoutATreeToBuild(t *testing.T) {
	t.Parallel()

	run := modulesRun(t)
	step := run.step(t, modulesName)
	before := len(run.runner.Commands())

	assert.Equal(t, pipeline.Fail("no tree was chosen to build"), step.Run(t.Context(), run.env()))
	assert.Empty(t, run.runner.Commands()[before:])
}

func TestModulesPretend(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		answers []runnertest.Answer
		lines   []string
		err     string
	}{
		{
			"with external modules",
			[]runnertest.Answer{owning(runningModules, nvidiaDrivers+"-580.95-r1")},
			[]string{
				pretendInstall,
				"then would rebuild the external modules of " + nvidiaDrivers + " for the new kernel, as root: " +
					"emerge --oneshot --usepkg=n @module-rebuild, and check that each has modules for it",
			},
			"",
		},
		{
			"without them",
			[]runnertest.Answer{noOwners()},
			[]string{
				pretendInstall,
				"no package has modules for the running kernel, 6.12.5-gentoo: nothing to rebuild",
			},
			"",
		},
		{
			"when the packages cannot be found",
			[]runnertest.Answer{exited(2)},
			nil, modulesNotFound + "the running kernel: qfile exited with status 2",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := modulesRun(t)
			step := run.step(t, modulesName)
			run.runner = runnertest.Fake{}
			run.runner.Script(tt.answers...)

			lines, err := step.Pretend(t.Context(), run.env())
			if tt.err != "" {
				require.EqualError(t, err, tt.err)
			} else {
				require.NoError(t, err)
			}

			assert.Equal(t, tt.lines, lines)
			assert.Equal(t, []runner.Command{runningOwners}, run.runner.Commands(), "nothing run but the query")
		})
	}
}
