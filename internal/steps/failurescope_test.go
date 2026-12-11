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
	"github.com/OrbintSoft/emergup/internal/steps"
)

// removeTree removes tree, with what is under it, from the system of run.
func removeTree(run *kernelRun, tree string) {
	for name := range run.root {
		if strings.HasPrefix(name, relativeTo(tree)+"/") {
			delete(run.root, name)
		}
	}
}

// runStep runs the step of plan called name on the system of run.
func runStep(t *testing.T, run *kernelRun, plan steps.Plan, name string) pipeline.Outcome {
	t.Helper()

	for _, step := range plan.Steps {
		if step.Name() == name {
			return step.Run(t.Context(), run.env())
		}
	}

	require.Fail(t, "no step "+name)

	return pipeline.Outcome{}
}

func TestAnUpgradesFailedStepsAreInvestigatedInItsTrees(t *testing.T) {
	t.Parallel()

	run := selectRun(t, 'y', 'y')
	run.runner.Script(exited(1), printed(treesOwned), exited(0))

	plan := run.plan(t)
	assert.Equal(t, []string{runningTree}, plan.Failures.Directories(), "no tree chosen yet")

	require.Equal(t, pipeline.Failed, runStep(t, run, plan, selectName).Status)
	assert.Equal(t, []string{runningTree}, plan.Failures.Directories(), "a tree that select failed to choose")

	require.Equal(t, pipeline.Success(), runStep(t, run, plan, selectName))
	assert.Equal(t, []string{newTree, runningTree}, plan.Failures.Directories())

	removeTree(run, runningTree)
	assert.Equal(t, []string{newTree}, plan.Failures.Directories(), "the running kernel's tree is not installed")
}

func TestAnUpgradesFailedStepsGoOnInItsConversation(t *testing.T) {
	t.Parallel()

	backend := &talking{conversations: nil}

	run := selectAIRun(t, 'e', 'y', 'a')
	run.backend = backend
	run.runner.Script(printed("/var/db/pkg\n"))

	plan := run.plan(t)
	require.Equal(t, pipeline.Abort(aborted), runStep(t, run, plan, selectName))

	require.Len(t, backend.conversations, 1)
	require.NotNil(t, plan.Failures.Conversation)
	assert.Equal(t, backend.conversations[0], plan.Failures.Conversation.ID)
}

func TestARevertsFailedStepsAreInvestigatedInTheTreesOfTheTwoKernels(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		change func(*kernelRun)
		want   []string
	}{
		{"both installed", func(*kernelRun) {}, []string{newTree, runningTree}},
		{
			"the sources undone removed", func(run *kernelRun) { removeTree(run, newTree) }, []string{runningTree},
		},
		{
			"both kernels built from one tree",
			func(run *kernelRun) { run.root[runningBuild].Data = []byte(newTree) },
			[]string{newTree},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := newRevertRun(t)
			run.root[relativeTo(runningTree)+"/Makefile"] = &fstest.MapFile{Data: []byte("all:\n")}
			run.root[relativeTo(newTree)+"/Makefile"] = &fstest.MapFile{Data: []byte("all:\n")}
			run.runner.Script([]runnertest.Answer{
				printed(lastBuilt + "/upgrade.toml\n"), printed(upgradeRecord(t, runningRelease, newRelease)),
			}...)
			tt.change(run)

			plan, err := run.revertPlan(t, false)
			require.NoError(t, err)
			assert.Equal(t, tt.want, plan.Failures.Directories())
			assert.Nil(t, plan.Failures.Conversation, "each question starts its own")
		})
	}
}
