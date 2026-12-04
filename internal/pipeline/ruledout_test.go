// SPDX-License-Identifier: GPL-3.0-or-later

package pipeline_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/OrbintSoft/emergup/internal/pipeline"
)

// ruling is a fake step that the steps before it can rule out: it records
// the reports it was told, as they were then, and is ruled out by a step
// that failed.
type ruling struct {
	*step

	told []pipeline.Report
}

func (r *ruling) RuledOut(report pipeline.Report) string {
	report.Steps = slices.Clone(report.Steps)
	r.told = append(r.told, report)

	for _, each := range report.Steps {
		if each.Status == pipeline.Failed {
			return each.Name + " failed"
		}
	}

	return ""
}

// rulingRun returns a rig answering keys, and the steps install, which
// ends with outcome, then clean, which install's failure rules out.
func rulingRun(t *testing.T, outcome pipeline.Outcome, keys ...rune) (*testRig, *step, *ruling) {
	t.Helper()

	rig := newRig(t, keys...)
	clean := &ruling{step: rig.step("clean", time.Second, pipeline.Success()), told: nil}

	return rig, rig.step("install", 2*time.Second, outcome), clean
}

func TestRunSkipsAStepThatTheStepsBeforeItRuleOutWithoutAskingAndRunsItsHooks(t *testing.T) {
	t.Parallel()

	rig, install, clean := rulingRun(t, pipeline.Fail("make install failed"), 'y', 's')
	rig.hooks = []pipeline.Hook{hook("before", pipeline.Before, "clean"), hook("after", pipeline.After, "clean")}

	report := rig.run(t.Context(), install, clean)
	assert.Equal(t, pipeline.RunFailed, report.Result, "install failed, passed over")

	out := rig.out.String()
	assert.Contains(t, out, "==> [2/2] clean: do clean\n"+
		"==> hook before (before clean): run-before\n"+
		"==> clean skipped: install failed\n"+
		"==> hook after (after clean): run-after\n")
	assert.Equal(t, 1, strings.Count(out, question), "asked about install alone:\n%s", out)
	assert.False(t, clean.ran)
	assert.Equal(t, pipeline.StepReport{
		Name: "clean", Status: pipeline.Skipped, Reason: "install failed", Ran: false, Duration: 0, Notes: nil,
	}, report.Steps[1])
	assert.Contains(t, rig.runner.Commands()[1].Env, "EMERGUP_STEP_STATUS=skipped")

	require.Len(t, clean.told, 1, "asked once, before its question")
	assert.Equal(t, []pipeline.Status{pipeline.Failed, pipeline.NotRun}, statuses(clean.told[0]),
		"the run so far: its own step not run yet")
}

func TestAStepThatNothingRulesOutRunsAsUsual(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name string
		keys []rune
		then []pipeline.Outcome
	}{
		{"after a step that succeeded", []rune{'y', 'y'}, nil},
		{"after a step run again that succeeded", []rune{'y', 'r', 'y'}, []pipeline.Outcome{pipeline.Success()}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			outcome := pipeline.Success()
			if tt.then != nil {
				outcome = pipeline.Fail("make install failed")
			}

			rig, install, clean := rulingRun(t, outcome, tt.keys...)
			install.then = tt.then

			report := rig.run(t.Context(), install, clean)
			assert.Equal(t, pipeline.RunFinished, report.Result)
			assert.True(t, clean.ran)
			assert.Equal(t, 2, strings.Count(rig.out.String(), question), "asked about each step")

			require.Len(t, clean.told, 1)
			assert.Equal(t, []pipeline.Status{pipeline.Succeeded, pipeline.NotRun}, statuses(clean.told[0]))
		})
	}
}

func TestADisabledStepIsNotRuledOut(t *testing.T) {
	t.Parallel()

	rig, install, clean := rulingRun(t, pipeline.Fail("make install failed"), 'y', 's')
	clean.disabled = true

	rig.run(t.Context(), install, clean)
	assert.Empty(t, clean.told)
}

func TestAStepNotReachedIsNotRuledOut(t *testing.T) {
	t.Parallel()

	rig, install, clean := rulingRun(t, pipeline.Fail("make install failed"))
	rig.yes = true

	report := rig.run(t.Context(), install, clean)
	assert.Equal(t, pipeline.RunFailed, report.Result, "under --yes, a failure ends the run")
	assert.Empty(t, clean.told)
}

func TestAStepRuledOutSaysSoEvenWhenItCannotRun(t *testing.T) {
	t.Parallel()

	rig, install, clean := rulingRun(t, pipeline.Fail("make install failed"), 'y', 's')
	clean.unavailable = "eclean-kernel is not installed"

	report := rig.run(t.Context(), install, clean)
	assert.Equal(t, "install failed", report.Steps[1].Reason, "what the run so far rules out comes first")
}
