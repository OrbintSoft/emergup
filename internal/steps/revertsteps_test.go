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
)

// eselectedTree is the link to the tree of eselect kernel, and the
// running kernel's tree by its name.
const (
	eselectedTree   = "usr/src/linux"
	runningTreeName = "linux-6.12.5-gentoo"
)

// eselectRunning makes the running kernel's tree eselect kernel's, as
// root.
//
//nolint:gochecknoglobals // The command of the revert's select.
var eselectRunning = elevated(eselect, "kernel", "set", runningTreeName)

// undoRun returns a run of the revert, eselect kernel naming the new tree.
func undoRun(t *testing.T) *kernelRun {
	t.Helper()

	run := newRevertRun(t)
	run.root[eselectedTree] = &fstest.MapFile{Data: []byte(newTree), Mode: fs.ModeSymlink}

	return run
}

// foundUpgrade are the answers of the backups' listing, which finds the
// record of the upgrade from the running kernel to newRelease and, when
// listed, the listing that install saved, and of that record.
func foundUpgrade(t *testing.T, listed bool) []runnertest.Answer {
	t.Helper()

	backups := lastBuilt + "/upgrade.toml\n"
	if listed {
		backups += lastBuilt + "/files-before-install\n"
	}

	return []runnertest.Answer{printed(backups), printed(upgradeRecord(t, runningRelease, newRelease))}
}

// revertStep returns the step of the revert of run called name, the revert
// set up for a run, which finds the upgrade from the running kernel to
// newRelease and the listing that install saved, or, with pretend, for a
// pretend.
//
//nolint:ireturn // The step as the pipeline sees it.
func (r *kernelRun) revertStep(t *testing.T, name string, pretend bool) pipeline.Step {
	t.Helper()

	var found []runnertest.Answer
	if !pretend {
		found = foundUpgrade(t, true)
	}

	return r.revertStepAfter(t, name, pretend, found)
}

// revertStepAfter returns the step of the revert of run called name, the
// revert set up for a run whose backups are found with the answers found,
// or, with pretend, for a pretend; the commands and the output of setting
// it up are forgotten.
//
//nolint:ireturn // The step as the pipeline sees it.
func (r *kernelRun) revertStepAfter(t *testing.T, name string, pretend bool, found []runnertest.Answer,
) pipeline.Step {
	t.Helper()

	r.runner = runnertest.Fake{}
	r.runner.Script(printed(runningRelease + "\n"))
	r.runner.Script(found...)

	all, err := r.revertSteps(t, pretend)
	require.NoError(t, err)

	r.runner = runnertest.Fake{}
	r.out.Reset()

	return stepNamed(t, all, name)
}

func TestKernelRevertHasItsStepsInOrder(t *testing.T) {
	t.Parallel()

	for _, pretend := range []bool{false, true} {
		run := undoRun(t)
		if !pretend {
			run.runner.Script(foundUpgrade(t, true)...)
		}

		all, err := run.revertSteps(t, pretend)
		require.NoError(t, err)
		assert.Equal(t, config.KernelRevertStepNames(), names(all))
	}
}

func TestRevertSelectMakesTheRunningTreeEselectKernelsAgain(t *testing.T) {
	t.Parallel()

	run := undoRun(t)
	step := run.revertStep(t, selectName, false)

	assert.Equal(t, "make the running kernel's tree eselect kernel's again", step.Title())
	assert.True(t, step.Enabled(), "the revert's select cannot be turned off")
	assert.Equal(t, pipeline.Success(), step.Run(t.Context(), run.env()))
	assert.Equal(t, []runner.Command{eselectRunning}, run.runner.Commands())
	assert.Equal(t, "==> eselect kernel names the running kernel's tree again, "+runningTreeName+"\n",
		run.out.String())
}

func TestRevertSelectTakesTheCommandOfTheUpgrade(t *testing.T) {
	t.Parallel()

	run := undoRun(t)
	run.cfg.Kernel.Steps.Select.Command = []string{"/usr/local/sbin/set-kernel", "--tree"}
	step := run.revertStep(t, selectName, false)
	run.runner.Script(exited(2))

	assert.Equal(t, pipeline.Fail("set-kernel exited with status 2"), step.Run(t.Context(), run.env()))
	assert.Equal(t, []runner.Command{elevated("/usr/local/sbin/set-kernel", "--tree", runningTreeName)},
		run.runner.Commands())
	assert.Empty(t, run.out.String())
}

func TestRevertSelectLeavesTheRunningTreeEselected(t *testing.T) {
	t.Parallel()

	for _, pretend := range []bool{false, true} {
		run := undoRun(t)
		run.root[eselectedTree] = &fstest.MapFile{Data: []byte("linux-6.12.5-gentoo"), Mode: fs.ModeSymlink}
		step := run.revertStep(t, selectName, pretend)

		const already = "eselect kernel names the running kernel's tree already, " + runningTreeName +
			": nothing to do"

		if pretend {
			lines, err := step.Pretend(t.Context(), run.env())
			require.NoError(t, err)
			assert.Equal(t, []string{already}, lines)
		} else {
			assert.Equal(t, pipeline.Success(), step.Run(t.Context(), run.env()))
			assert.Equal(t, "==> "+already+"\n", run.out.String())
		}

		assert.Empty(t, run.runner.Commands())
	}
}

func TestRevertSelectFailsWithoutTheRunningTree(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		build *fstest.MapFile
		want  string
	}{
		{"no build link", nil, "the running kernel's tree is not known: there is no /" + runningBuild},
		{
			"a tree out of /usr/src", &fstest.MapFile{Data: []byte("/home/tester/linux"), Mode: fs.ModeSymlink},
			"the running kernel's tree, /home/tester/linux, is not in /usr/src, where eselect kernel finds the trees",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := undoRun(t)
			delete(run.root, runningBuild)

			if tt.build != nil {
				run.root[runningBuild] = tt.build
			}

			step := run.revertStep(t, selectName, false)
			assert.Equal(t, pipeline.Fail(tt.want), step.Run(t.Context(), run.env()))

			pretend := run.revertStep(t, selectName, true)
			lines, err := pretend.Pretend(t.Context(), run.env())
			require.NoError(t, err)
			assert.Equal(t, []string{tt.want + ": the step would fail"}, lines)
			assert.Empty(t, run.runner.Commands())
		})
	}
}

func TestRevertSelectPretendsToEselectTheRunningTree(t *testing.T) {
	t.Parallel()

	run := undoRun(t)
	step := run.revertStep(t, selectName, true)

	lines, err := step.Pretend(t.Context(), run.env())
	require.NoError(t, err)
	assert.Equal(t, []string{"would run, as root: eselect kernel set " + runningTreeName}, lines)
	assert.Empty(t, run.runner.Commands())
}

func TestRevertModulesRebuildsThemForTheRunningKernel(t *testing.T) {
	t.Parallel()

	run := undoRun(t)
	run.root[eselectedTree] = &fstest.MapFile{Data: []byte(runningTree), Mode: fs.ModeSymlink}
	step := run.revertStep(t, modulesName, false)
	run.runner.Script(owning(newModules, broadcomSta+"-6.30"), printed(""), owning(runningModules, broadcomSta+"-6.30"))

	assert.Equal(t, "rebuild the external modules for the running kernel", step.Title())
	assert.Equal(t, pipeline.Success(), step.Run(t.Context(), run.env()))
	assert.Equal(t, []runner.Command{newOwners, rebuildModules, runningOwners}, run.runner.Commands())
	assert.Equal(t, "==> the external modules of 1 package are built for "+runningRelease+": "+broadcomSta+"\n",
		run.out.String())
}

func TestRevertModulesHasNothingToRebuildWithoutModulesOfTheReleaseUndone(t *testing.T) {
	t.Parallel()

	run := undoRun(t)
	step := run.revertStep(t, modulesName, false)
	run.runner.Script(noOwners())

	assert.Equal(t, pipeline.Success(), step.Run(t.Context(), run.env()))
	assert.Equal(t, []runner.Command{newOwners}, run.runner.Commands())
	assert.Equal(t, "==> no package has modules for the kernel undone, "+newRelease+": nothing to rebuild\n",
		run.out.String())
}

func TestRevertModulesRebuildsOnlyForTheRunningTree(t *testing.T) {
	t.Parallel()

	const rebuiltFor = ", for which the modules are rebuilt: make it eselect kernel's with select first"

	tests := []struct {
		name   string
		change func(root fstest.MapFS)
		want   string
	}{
		{
			"the new tree eselected", func(fstest.MapFS) {},
			"eselect kernel names " + newTree + ", not the running kernel's tree, " + runningTree + rebuiltFor,
		},
		{
			"no tree eselected", func(root fstest.MapFS) { delete(root, eselectedTree) },
			"eselect kernel names no tree, not the running kernel's tree, " + runningTree + rebuiltFor,
		},
		{
			"the running tree not known", func(root fstest.MapFS) { delete(root, runningBuild) },
			"the running kernel's tree is not known: there is no /" + runningBuild,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := undoRun(t)
			tt.change(run.root)
			step := run.revertStep(t, modulesName, false)
			run.runner.Script(owning(newModules, broadcomSta+"-6.30"))

			assert.Equal(t, pipeline.Fail(tt.want), step.Run(t.Context(), run.env()))
			assert.Equal(t, []runner.Command{newOwners}, run.runner.Commands())
		})
	}
}

func TestRevertModulesFails(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		answers []runnertest.Answer
		want    string
	}{
		{
			"query of the release undone",
			[]runnertest.Answer{exited(2)},
			modulesNotFound + newRelease + ": portageq exited with status 2",
		},
		{
			"rebuild",
			[]runnertest.Answer{owning(newModules, broadcomSta+"-6.30"), exited(1)},
			"emerge exited with status 1",
		},
		{
			"package left without modules",
			[]runnertest.Answer{owning(newModules, broadcomSta+"-6.30"), printed(""), noOwners()},
			"the rebuild left " + broadcomSta + " without modules for " + runningRelease,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := undoRun(t)
			run.root[eselectedTree] = &fstest.MapFile{Data: []byte(runningTree), Mode: fs.ModeSymlink}
			step := run.revertStep(t, modulesName, false)
			run.runner.Script(tt.answers...)

			assert.Equal(t, pipeline.Fail(tt.want), step.Run(t.Context(), run.env()))
		})
	}
}

func TestRevertModulesTakesTheConfigurationOfTheUpgrade(t *testing.T) {
	t.Parallel()

	run := undoRun(t)
	run.cfg.Kernel.Steps.Modules.RebuildCommand = []string{emerge, "@module-rebuild"}
	run.root[eselectedTree] = &fstest.MapFile{Data: []byte(runningTree), Mode: fs.ModeSymlink}
	step := run.revertStep(t, modulesName, false)
	run.runner.Script(owning(newModules, broadcomSta+"-6.30"), printed(""), owning(runningModules, broadcomSta+"-6.30"))

	assert.True(t, step.Enabled())
	assert.Equal(t, pipeline.Success(), step.Run(t.Context(), run.env()))
	assert.Equal(t, elevated(emerge, "@module-rebuild"), run.runner.Commands()[1])

	run.cfg.Kernel.Steps.Modules.Enabled = false
	assert.False(t, run.revertStep(t, modulesName, false).Enabled(), "off with the upgrade's")
}

func TestRevertModulesPretendsToRebuildThem(t *testing.T) {
	t.Parallel()

	run := undoRun(t)
	step := run.revertStep(t, modulesName, true)

	lines, err := step.Pretend(t.Context(), run.env())
	require.NoError(t, err)
	assert.Equal(t, []string{
		"would find the packages with modules for the kernel undone, and rebuild their external modules for " +
			"the running kernel, " + runningRelease + ", as root: emerge --oneshot --usepkg=n @module-rebuild, " +
			"then check that each has modules for it",
	}, lines)
	assert.Empty(t, run.runner.Commands(), "the release undone is not known: its backup is not read")
}
