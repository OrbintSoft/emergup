// SPDX-License-Identifier: GPL-3.0-or-later

package pipeline_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/OrbintSoft/emergup/internal/pipeline"
)

// concludes is what a concluding step writes when it concludes.
const concludes = "==> install concludes\n"

// concluding is a fake step that concludes: it records the reports it was
// told, and whether its context had ended then, and writes a line.
type concluding struct {
	*step

	told  []pipeline.Report
	ended []bool
}

func (c *concluding) Conclude(ctx context.Context, env pipeline.Env, report pipeline.Report) {
	c.told = append(c.told, report)
	c.ended = append(c.ended, ctx.Err() != nil)
	env.Printer.Notice(c.name + " concludes")
}

// concludingRun returns a rig answering keys, and the steps install, which
// concludes, then initramfs, which ends with outcome.
func concludingRun(t *testing.T, outcome pipeline.Outcome, keys ...rune) (*testRig, *concluding, *step) {
	t.Helper()

	rig := newRig(t, keys...)
	install := &concluding{step: rig.step("install", time.Second, pipeline.Success())}

	return rig, install, rig.step("initramfs", 2*time.Second, outcome)
}

func TestAStepConcludesOnceTheStepsAreDoneBeforeTheHooksAfterTheRun(t *testing.T) {
	t.Parallel()

	rig, install, initramfs := concludingRun(t, pipeline.Success())
	rig.yes = true
	rig.keys.silent = true
	rig.hooks = []pipeline.Hook{hook("notify", pipeline.After, pipeline.RunStep)}

	report := rig.run(t.Context(), install, initramfs)
	assert.Equal(t, pipeline.RunFinished, report.Result)

	out := rig.out.String()
	succeeded := strings.Index(out, "==> initramfs succeeded in 2s\n")
	concluded := strings.Index(out, concludes)
	hooked := strings.Index(out, "==> hook notify (after the run): run-notify\n")
	assert.True(t, succeeded >= 0 && succeeded < concluded && concluded < hooked,
		"after the steps, before the hooks after the run:\n%s", out)

	require.Len(t, install.told, 1, "once")
	assert.Equal(t, pipeline.RunFinished, install.told[0].Result)
	assert.Equal(t, []pipeline.Status{pipeline.Succeeded, pipeline.Succeeded}, statuses(install.told[0]))
}

func TestAStepConcludesKnowingAFailure(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name string
		keys []rune
		yes  bool
	}{
		{"ending the run", []rune{'y', 'y', 'a'}, false},
		{"passed over", []rune{'y', 'y', 's'}, false},
		{"under --yes", nil, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			rig, install, initramfs := concludingRun(t, pipeline.Fail("no initramfs"), tt.keys...)
			rig.yes = tt.yes

			report := rig.run(t.Context(), install, initramfs)
			assert.Equal(t, pipeline.RunFailed, report.Result)

			require.Len(t, install.told, 1)
			assert.Equal(t, pipeline.RunFailed, install.told[0].Result)
			assert.Equal(t, []pipeline.Status{pipeline.Succeeded, pipeline.Failed}, statuses(install.told[0]))
			assert.Contains(t, rig.out.String(), concludes)
		})
	}
}

func TestAStepConcludesKnowingTheRunStopped(t *testing.T) {
	t.Parallel()

	rig, install, initramfs := concludingRun(t, pipeline.Success(), 'y')

	report := rig.run(t.Context(), install, initramfs)
	assert.Equal(t, pipeline.RunStopped, report.Result, "the end of the input at initramfs' question")

	require.Len(t, install.told, 1)
	assert.Equal(t, pipeline.RunStopped, install.told[0].Result)
	assert.Equal(t, []bool{false}, install.ended)
}

func TestAStepConcludesAfterAnInterruption(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	rig, install, initramfs := concludingRun(t, pipeline.Fail("dracut was killed"))
	rig.yes = true
	initramfs.interrupt = cancel

	report := rig.run(ctx, install, initramfs)
	assert.Equal(t, pipeline.RunStopped, report.Result)

	require.Len(t, install.told, 1)
	assert.Equal(t, pipeline.RunStopped, install.told[0].Result)
	assert.Equal(t, []bool{true}, install.ended, "told with the context that ended: it is to run nothing")
}

func TestAStepThatDidNotRunConcludesToo(t *testing.T) {
	t.Parallel()

	rig := newRig(t)
	rig.yes = true
	rig.keys.silent = true
	install := &concluding{step: rig.step("install", time.Second, pipeline.Success())}

	rig.run(t.Context(), rig.step("select", 0, pipeline.NothingLeft("no newer tree")), install)

	require.Len(t, install.told, 1, "it knows from the report that it did not run")
	assert.Equal(t, pipeline.NotRun, install.told[0].Steps[1].Status)
}

func TestADisabledStepDoesNotConclude(t *testing.T) {
	t.Parallel()

	rig, install, initramfs := concludingRun(t, pipeline.Success())
	rig.yes = true
	install.disabled = true

	rig.run(t.Context(), install, initramfs)
	assert.Empty(t, install.told)
	assert.NotContains(t, rig.out.String(), concludes)
}

func TestNoStepConcludesWhenTheStepsDidNotRun(t *testing.T) {
	t.Parallel()

	rig, install, initramfs := concludingRun(t, pipeline.Success())
	rig.yes = true
	rig.hooks = []pipeline.Hook{hook("first", pipeline.Before, pipeline.RunStep)}
	rig.runner.Script(failing())

	report := rig.run(t.Context(), install, initramfs)
	assert.Equal(t, pipeline.RunFailed, report.Result, "the hook before the run failed")
	assert.Empty(t, install.told)
}
