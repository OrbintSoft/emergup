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
// told, and whether its context had ended then, writes a line, and tells
// its notes.
type concluding struct {
	*step

	told  []pipeline.Report
	ended []bool
	notes []pipeline.Note
}

func (c *concluding) Conclude(ctx context.Context, env pipeline.Env, report pipeline.Report) []pipeline.Note {
	c.told = append(c.told, report)
	c.ended = append(c.ended, ctx.Err() != nil)
	env.Printer.Notice(c.name + " concludes")

	return c.notes
}

// rebootNote is what the concluding step of a test tells, and rebooting how
// the summary writes it.
//
//nolint:gochecknoglobals // The note of the tests that conclude.
var rebootNote = []pipeline.Note{{Text: "reboot to boot the new kernel", Rows: []string{"or run the revert"}}}

const rebooting = "==> reboot to boot the new kernel\n    or run the revert\n"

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

func TestWhatAStepTellsOnceTheStepsAreDoneIsInTheSummaryAfterTheirNotes(t *testing.T) {
	t.Parallel()

	noted := pipeline.Success()
	noted.Notes = []pipeline.Note{{Text: "1 new option took the kernel's default:", Rows: []string{"CONFIG_NEW=m"}}}

	rig, install, _ := concludingRun(t, pipeline.Success())
	rig.yes = true
	rig.keys.silent = true
	install.notes = rebootNote

	report := rig.run(t.Context(), install, rig.step("configure", 2*time.Second, noted))
	assert.Equal(t, rebootNote, report.Steps[0].Conclusions)
	assert.Nil(t, report.Steps[0].Notes, "not the notes of its run")
	assert.Contains(t, rig.out.String(), "==> Summary\n")
	assert.Contains(t, rig.out.String(), "==> 1 new option took the kernel's default:\n    CONFIG_NEW=m\n"+rebooting+
		"==> The run finished in ", "after the notes of the steps, though install comes first")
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
	install.notes = rebootNote

	report := rig.run(t.Context(), install, initramfs)
	assert.Equal(t, pipeline.RunStopped, report.Result, "the end of the input at initramfs' question")

	require.Len(t, install.told, 1)
	assert.Equal(t, pipeline.RunStopped, install.told[0].Result)
	assert.Equal(t, []bool{false}, install.ended)
	assert.Contains(t, rig.out.String(), rebooting+"==> The run was stopped after ", "what it tells, in the summary")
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
