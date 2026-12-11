// SPDX-License-Identifier: GPL-3.0-or-later

package steps_test

import (
	"bytes"
	"context"
	"io"
	"os"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/OrbintSoft/emergup/internal/ai"
	"github.com/OrbintSoft/emergup/internal/config"
	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/runner/runnertest"
	"github.com/OrbintSoft/emergup/internal/steps"
	"github.com/OrbintSoft/emergup/internal/ui"
)

// The question of the update, as it is written, and the names the tests
// use.
const (
	pretendFlag    = "--pretend"
	depcleanFlag   = "--depclean"
	pretendFailed  = "emerge --pretend exited with status 1"
	verboseFlag    = "--verbose"
	updateFlag     = "--update"
	oneshotFlag    = "--oneshot"
	updateQuestion = "==> Update these packages? [Y/s/a/?] "
	updateName     = "update"
	kernelSources  = "sys-kernel/gentoo-sources"
	kernelUpdate   = "sys-kernel/gentoo-sources-6.12.5"
	oneHeldBack    = "1 excluded package has an update:"
	nvidiaDrivers  = "x11-drivers/nvidia-drivers"
	pretendNone    = "pretend_none.txt"
)

// The names of the cases several tests share.
const (
	caseAbort         = "abort the run"
	caseEndOfInput    = "the end of the input"
	whenPortageqFails = "when portageq fails"
	// whenPortageqDoesNotStart is the case of a query that cannot start.
	whenPortageqDoesNotStart = "when portageq does not start"
	caseCtrlC                = "Ctrl-C"
	// ownersQuery is the query of portageq that names the owners of files.
	ownersQuery = "owners"
)

// keys answers the questions with its keys, then with the end of the
// input. When silent, a question fails the test.
type keys struct {
	t      *testing.T
	keys   []rune
	silent bool
}

func (k *keys) ReadKey(context.Context) (rune, error) {
	if k.silent {
		k.t.Error("a question was asked")
	}

	if len(k.keys) == 0 {
		return 0, io.EOF
	}

	key := k.keys[0]
	k.keys = k.keys[1:]

	return key, nil
}

// updateRun is a run of the update step.
type updateRun struct {
	cfg    config.Update
	yes    bool
	color  bool
	keys   keys
	runner runnertest.Fake
	out    bytes.Buffer
	// root is the system's root file system.
	root fstest.MapFS
	// withAI gives the run an assistant, whose backend runs on ai.
	withAI bool
	ai     runnertest.Fake
}

// newUpdateRun returns a run whose pretend prints testdata/pretend, with
// the default configuration and a keyboard that answers with keys.
func newUpdateRun(t *testing.T, pretend string, keys ...rune) *updateRun {
	t.Helper()

	output, err := os.ReadFile("testdata/" + pretend) //nolint:gosec // A fixture of the tests.
	require.NoError(t, err)

	run := &updateRun{cfg: config.Default().Steps.Update}
	run.keys.t = t
	run.keys.keys = keys
	run.runner.Script(runnertest.Answer{Result: runner.Result{ExitCode: 0, Output: output}})

	return run
}

//nolint:ireturn // The step as the pipeline sees it.
func (r *updateRun) step(t *testing.T) pipeline.Step {
	t.Helper()

	cfg := config.Default()
	cfg.Steps.Update = r.cfg

	var assistant *ai.Assistant
	if r.withAI {
		assistant = assistantOn(&r.ai, r.env().Menu)
	}

	for _, step := range steps.BuiltIn(cfg, steps.Options{ForceSync: false, Assistant: assistant}) {
		if step.Name() == updateName {
			return step
		}
	}

	t.Fatal("no update step")

	return nil
}

func (r *updateRun) env() pipeline.Env {
	printer := ui.Printer{Out: &r.out, Colors: config.Default().Colors, Color: r.color, Log: nil}

	return pipeline.Env{
		Runner:  &r.runner,
		Printer: printer,
		Menu:    ui.Menu{Printer: printer, Keyboard: &r.keys, Yes: r.yes},
		Now:     func() time.Time { return now },
		Root:    r.root, LookPath: onlyQfile,
	}
}

// update returns the update command, with --pretend or not, and before
// the target the extra arguments.
func update(pretend bool, extra ...string) runner.Command {
	args := []string{emerge, verboseFlag, updateFlag, "--deep", "--newuse", "--verbose-conflicts"}

	command := runner.Command{Args: nil, Mode: runner.Stream, Root: true}

	if pretend {
		args = append(args, pretendFlag)
		command.Mode, command.Root = runner.StreamCapture, false
	}

	args = append(args, extra...)
	args = append(args, "@world")
	command.Args = args

	return command
}

func TestUpdateShowsWhatItWouldDoAsksAndUpdates(t *testing.T) {
	t.Parallel()

	run := newUpdateRun(t, "pretend_two.txt", ui.KeyEnter)

	outcome := run.step(t).Run(t.Context(), run.env())
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{update(true, "--color=n"), update(false, "--color=n")}, run.runner.Commands(),
		"the pretend unprivileged, shown and read; the update elevated")
	assert.Equal(t, updateQuestion+"update them\n", run.out.String())
}

func TestUpdateConfirmsItself(t *testing.T) {
	t.Parallel()

	run := newUpdateRun(t, "pretend_two.txt")

	confirms, isSelfConfirming := run.step(t).(pipeline.SelfConfirming)
	require.True(t, isSelfConfirming)
	assert.True(t, confirms.ConfirmsItself(), "the pipeline does not ask before the pretend")
}

func TestUpdateWithYesGoesAhead(t *testing.T) {
	t.Parallel()

	run := newUpdateRun(t, "pretend_two.txt")
	run.yes = true
	run.keys.silent = true

	outcome := run.step(t).Run(t.Context(), run.env())
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Len(t, run.runner.Commands(), 2)
	assert.Equal(t, updateQuestion+"update them (--yes)\n", run.out.String())
}

func TestUpdateExcludesThePackagesOfTheConfiguration(t *testing.T) {
	t.Parallel()

	run := newUpdateRun(t, "pretend_two.txt", ui.KeyEnter)
	run.cfg.Exclude = config.Entries{kernelSources, nvidiaDrivers}
	run.color = true

	run.step(t).Run(t.Context(), run.env())

	extra := []string{"--color=y", "--exclude", kernelSources, "--exclude", nvidiaDrivers}
	assert.Equal(t, []runner.Command{
		update(true, extra...), update(false, extra...), checkHeldBack(kernelSources, nvidiaDrivers),
	}, run.runner.Commands(), "then the excluded packages are checked for an update")
}

func TestUpdateSkipsWhenThereIsNothingToUpdate(t *testing.T) {
	t.Parallel()

	for _, pretend := range []string{pretendNone, "pretend_none_coloured.txt"} {
		t.Run(pretend, func(t *testing.T) {
			t.Parallel()

			run := newUpdateRun(t, pretend)
			run.keys.silent = true

			outcome := run.step(t).Run(t.Context(), run.env())
			assert.Equal(t, pipeline.Skip("nothing to update"), outcome)
			assert.Len(t, run.runner.Commands(), 1, "only the pretend")
		})
	}
}

func TestUpdateAnswers(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		keys    []rune
		outcome pipeline.Outcome
	}{
		{"skip the update", []rune{'s'}, pipeline.Skip("you chose not to update")},
		{caseAbort, []rune{'a'}, pipeline.Abort("you aborted the run")},
		{caseCtrlC, []rune{ui.KeyInterrupt}, pipeline.Abort("you aborted the run")},
		{caseEndOfInput, nil, pipeline.Abort("you aborted the run")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := newUpdateRun(t, "pretend_two.txt", tt.keys...)

			outcome := run.step(t).Run(t.Context(), run.env())
			assert.Equal(t, tt.outcome, outcome)
			assert.Len(t, run.runner.Commands(), 1, "nothing is updated")
		})
	}
}

func TestUpdateFails(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		answers []runnertest.Answer
		want    string
		ran     int
	}{
		{
			"when the pretend fails, as with a conflict",
			[]runnertest.Answer{{Result: runner.Result{ExitCode: 1}}},
			pretendFailed, 1,
		},
		{
			"when emerge does not start",
			[]runnertest.Answer{{Err: errCannotStart}},
			errCannotStart.Error(), 1,
		},
		{
			"when the update fails",
			[]runnertest.Answer{
				{Result: runner.Result{ExitCode: 0, Output: []byte("Total: 1 package\n")}},
				{Result: runner.Result{ExitCode: 1}},
			},
			emergeFailed, 2,
		},
		{
			"when the update does not start",
			[]runnertest.Answer{
				{Result: runner.Result{ExitCode: 0, Output: []byte("Total: 1 package\n")}},
				{Err: errCannotStart},
			},
			errCannotStart.Error(), 2,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := newUpdateRun(t, "pretend_two.txt", ui.KeyEnter)
			run.runner = runnertest.Fake{}
			run.runner.Script(tt.answers...)

			outcome := run.step(t).Run(t.Context(), run.env())
			assert.Equal(t, pipeline.Fail(tt.want), outcome)
			assert.Len(t, run.runner.Commands(), tt.ran)
		})
	}
}

func TestUpdatePretendShowsBothCommands(t *testing.T) {
	t.Parallel()

	run := newUpdateRun(t, "pretend_two.txt")
	run.cfg.Exclude = config.Entries{kernelSources}
	run.keys.silent = true

	lines, err := run.step(t).Pretend(t.Context(), run.env())
	require.NoError(t, err)
	assert.Equal(t, []string{
		"emerge --verbose --update --deep --newuse --verbose-conflicts --pretend --color=n " +
			"--exclude sys-kernel/gentoo-sources @world",
		"then, once confirmed: emerge --verbose --update --deep --newuse --verbose-conflicts --color=n " +
			"--exclude sys-kernel/gentoo-sources @world",
		"then lists the excluded packages with an update: emerge --pretend --update --nodeps --color=n " +
			"sys-kernel/gentoo-sources",
	}, lines)
	assert.Empty(t, run.runner.Commands(), "emerge does not run")
}

// checkHeldBack returns the command that checks the excluded atoms for an
// update.
func checkHeldBack(atoms ...string) runner.Command {
	args := append([]string{emerge, pretendFlag, updateFlag, "--nodeps", "--color=n"}, atoms...)

	return runner.Command{Args: args, Mode: runner.Capture, Root: false}
}

// heldBackAnswer is the check that finds the kernel sources in a new slot
// and an update of the drivers, among packages that are not held back.
func heldBackAnswer(t *testing.T) runnertest.Answer {
	t.Helper()

	output, err := os.ReadFile("testdata/held_back.txt")
	require.NoError(t, err)

	return runnertest.Answer{Result: runner.Result{ExitCode: 0, Output: output}}
}

func TestUpdateNamesTheExcludedPackagesWithAnUpdate(t *testing.T) {
	t.Parallel()

	for _, pretend := range []string{"pretend_two.txt", pretendNone} {
		t.Run(pretend, func(t *testing.T) {
			t.Parallel()

			run := newUpdateRun(t, pretend, ui.KeyEnter)
			run.cfg.Exclude = config.Entries{kernelSources, nvidiaDrivers, "*/*-firmware"}
			run.runner.Script(runnertest.Answer{}, heldBackAnswer(t))

			if pretend == pretendNone {
				run.runner = runnertest.Fake{}
				run.runner.Script(
					runnertest.Answer{Result: runner.Result{ExitCode: 0, Output: []byte("Total: 0 packages\n")}},
					heldBackAnswer(t))
			}

			outcome := run.step(t).Run(t.Context(), run.env())
			assert.Equal(t, []pipeline.Note{
				{Text: "excluded entries with a wildcard, not checked for an update:", Rows: []string{"*/*-firmware"}},
				{Text: twoHeldBack, Rows: []string{kernelUpdate, nvidiaUpdate}},
			}, outcome.Notes, "a new slot and an update; not a new install, a downgrade or a rebuild")

			assert.Contains(t, run.runner.Commands(), checkHeldBack(kernelSources, nvidiaDrivers))
		})
	}
}

func TestUpdateNamesOneHeldBackPackage(t *testing.T) {
	t.Parallel()

	run := newUpdateRun(t, "pretend_two.txt", ui.KeyEnter)
	run.cfg.Exclude = config.Entries{kernelSources}
	run.runner.Script(runnertest.Answer{}, kernelInNewSlot())

	outcome := run.step(t).Run(t.Context(), run.env())
	assert.Equal(t, []pipeline.Note{
		{Text: oneHeldBack, Rows: []string{kernelUpdate}},
	}, outcome.Notes)
}

func TestUpdateWithoutExcludedPackagesChecksNothing(t *testing.T) {
	t.Parallel()

	run := newUpdateRun(t, "pretend_two.txt", ui.KeyEnter)

	outcome := run.step(t).Run(t.Context(), run.env())
	assert.Empty(t, outcome.Notes)
	assert.Len(t, run.runner.Commands(), 2)
}

func TestUpdateChecksNothingWhenItDidNotUpdate(t *testing.T) {
	t.Parallel()

	run := newUpdateRun(t, "pretend_two.txt", 's')
	run.cfg.Exclude = config.Entries{kernelSources}

	outcome := run.step(t).Run(t.Context(), run.env())
	assert.Empty(t, outcome.Notes)
	assert.Len(t, run.runner.Commands(), 1, "only the pretend")
}

// goneAtom is an excluded package that emerge cannot check, such as one
// no longer in the tree.
const goneAtom = "app-misc/gone"

// notChecked is the note of the excluded packages that emerge could not
// check.
func notChecked(atoms ...string) pipeline.Note {
	return pipeline.Note{Text: "excluded packages that emerge could not check for an update:", Rows: atoms}
}

// failedCheck is the answer of a check of excluded packages that emerge
// fails.
func failedCheck() runnertest.Answer {
	return runnertest.Answer{Result: runner.Result{ExitCode: 1}}
}

// kernelInNewSlot is the answer of a check that finds the kernel sources
// in a new slot.
func kernelInNewSlot() runnertest.Answer {
	return runnertest.Answer{Result: runner.Result{ExitCode: 0, Output: []byte(
		"[ebuild  NS    ] sys-kernel/gentoo-sources-6.12.5:6.12.5::gentoo [6.12.3:6.12.3::gentoo]\n",
	)}}
}

func TestUpdateSaysWhichExcludedPackageCannotBeChecked(t *testing.T) {
	t.Parallel()

	run := newUpdateRun(t, "pretend_two.txt", ui.KeyEnter)
	run.cfg.Exclude = config.Entries{kernelSources}
	run.runner.Script(runnertest.Answer{}, failedCheck())

	outcome := run.step(t).Run(t.Context(), run.env())
	assert.Equal(t, pipeline.Succeeded, outcome.Status, "the update succeeded all the same")
	assert.Equal(t, []pipeline.Note{notChecked(kernelSources)}, outcome.Notes)
	assert.Len(t, run.runner.Commands(), 3, "alone, it is not checked a second time")
}

func TestUpdateChecksEachExcludedPackageWhenTheCheckFails(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		answers []runnertest.Answer
		notes   []pipeline.Note
		// after are the commands after the checks.
		after []runner.Command
	}{
		{
			"one of them fails",
			[]runnertest.Answer{kernelInNewSlot(), failedCheck(), failedCheck()},
			[]pipeline.Note{
				notChecked(goneAtom, nvidiaDrivers),
				{Text: oneHeldBack, Rows: []string{kernelUpdate}},
			},
			[]runner.Command{unameQuery},
		},
		{
			"one of them cannot start",
			[]runnertest.Answer{kernelInNewSlot(), {Err: errCannotStart}, {}},
			[]pipeline.Note{
				notChecked(goneAtom),
				{Text: oneHeldBack, Rows: []string{kernelUpdate}},
			},
			[]runner.Command{unameQuery},
		},
		{
			"every one fails",
			[]runnertest.Answer{failedCheck(), failedCheck(), failedCheck()},
			[]pipeline.Note{notChecked(kernelSources, goneAtom, nvidiaDrivers)},
			nil,
		},
		{"none fails alone", []runnertest.Answer{{}, {}, {}}, nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := newUpdateRun(t, "pretend_two.txt", ui.KeyEnter)
			run.cfg.Exclude = config.Entries{kernelSources, goneAtom, nvidiaDrivers}
			run.runner.Script(append([]runnertest.Answer{{}, failedCheck()}, tt.answers...)...)

			outcome := run.step(t).Run(t.Context(), run.env())
			assert.Equal(t, tt.notes, outcome.Notes)

			commands := run.runner.Commands()
			require.Greater(t, len(commands), 2, "the pretend, the update, the check, then each package alone")
			assert.Equal(t, append([]runner.Command{
				checkHeldBack(kernelSources, goneAtom, nvidiaDrivers),
				checkHeldBack(kernelSources), checkHeldBack(goneAtom), checkHeldBack(nvidiaDrivers),
			}, tt.after...), commands[2:])
		})
	}
}

func TestUpdateSaysWhenEmergeCannotCheckTheExcludedPackages(t *testing.T) {
	t.Parallel()

	run := newUpdateRun(t, "pretend_two.txt", ui.KeyEnter)
	run.cfg.Exclude = config.Entries{kernelSources, goneAtom}
	run.runner.Script(runnertest.Answer{}, runnertest.Answer{Err: errCannotStart})

	outcome := run.step(t).Run(t.Context(), run.env())
	assert.Equal(t, []pipeline.Note{
		{Text: "could not check the excluded packages for an update: " + errCannotStart.Error(), Rows: nil},
	}, outcome.Notes)
	assert.Len(t, run.runner.Commands(), 3, "nothing is checked alone")
}

func TestUpdateExplainsWhatEmergeWouldDoWithAI(t *testing.T) {
	t.Parallel()

	const aiQuestion = "==> Update these packages? [Y/s/a/e/?] "

	run := newUpdateRun(t, "pretend_one_coloured.txt", 'e', 'y', ui.KeyEnter)
	run.withAI = true

	outcome := run.step(t).Run(t.Context(), run.env())
	assert.Equal(t, pipeline.Success(), outcome)

	out := run.out.String()
	assert.True(t, strings.HasPrefix(out, aiQuestion+"explain what emerge would do\n==> To send to ask-ai:\n"), out)
	assert.True(t, strings.HasSuffix(out, "==> The answer of ask-ai:\n"+aiQuestion+"update them\n"),
		"the same question again: %s", out)

	assert.Equal(t, []string{ai.ExplainUpdate(
		ai.Part{
			Title: "The command",
			Text:  "emerge --verbose --update --deep --newuse --verbose-conflicts --pretend --color=n @world\n",
		},
		ai.Part{
			Title: "What emerge would do",
			Text: "[ebuild     U  ] app-misc/example-2.0::gentoo [1.0::gentoo] USE=\"-doc\" 120 KiB\n\n" +
				"Total: 1 package (1 upgrade), Size of downloads: 120 KiB\n",
		},
		aProfile(),
	).Text()}, run.ai.Inputs(), "the command line and its output without colours, then the profile")
	assert.Equal(t, []runner.Command{update(true, "--color=n"), update(false, "--color=n")}, run.runner.Commands())
}
