// SPDX-License-Identifier: GPL-3.0-or-later

package ai_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/OrbintSoft/emergup/internal/ai"
	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/runner/runnertest"
	"github.com/OrbintSoft/emergup/internal/ui"
)

// The name of the d action that asks for a merge, and what the tests'
// merge holds.
const (
	mergeIt      = "propose a merge"
	mergeWaiting = "==> Waiting for the merge of ask-ai.\n"
	aMerge       = `{"file": "release = 1.1\ncolour = green\n", "notes": "Kept your colour.\nTook the release."}`
	mergedFile   = "release = 1.1\ncolour = green\n"
	mergeNotes   = "==> How ask-ai merged them:\n    Kept your colour.\n    Took the release.\n"
	theNotes     = "Kept your colour.\nTook the release."
)

// errInstall is an installation that fails.
var errInstall = errors.New("mv exited with status 1")

// merging is a run of the d action that asks for a merge: the AI, the
// command backend ask-ai, answers on ai; installed holds what Install got.
type merging struct {
	ai        runnertest.Fake
	menu      ui.Menu
	out       *bytes.Buffer
	installed []string
	answered  bool
	err       error
}

// newMerging returns a run whose AI answers answer and whose screen
// answers keys; Install reports answered and err.
func newMerging(answer string, keys ...rune) *merging {
	menu, out := screen(keys...)
	run := &merging{menu: menu, out: out, answered: true}
	run.ai.Script(runnertest.Answer{Result: runner.Result{Output: []byte(answer)}})

	return run
}

// mergeRequest is the request for a merge of the tests, without the
// profile.
func mergeRequest(context.Context) ai.Request {
	return ai.Request{Instructions: "Merge them.\n", Parts: failure().Parts[:1]}
}

// helps returns the AI actions of the run's question, d among them.
func (m *merging) helps() []ai.Help {
	helper := assistant(ai.Command{Runner: &m.ai, Args: []string{askAI}}, m.menu)

	return helper.Helps(subject, summary(new(int)), ai.Offers{
		Proposing: nil, Investigating: nil,
		Merging: &ai.Merging{
			Name: mergeIt, Request: mergeRequest,
			Install: func(_ context.Context, file string) (bool, error) {
				m.installed = append(m.installed, file)

				return m.answered, m.err
			},
		},
	})
}

// merge does the d action of the run.
func (m *merging) merge(t *testing.T) error {
	t.Helper()

	helps := m.helps()
	require.Len(t, helps, 2)

	return helps[1].Do(t.Context()) //nolint:wrapcheck // The action's own error, which the tests check.
}

func TestTheAssistantProposesAMergeWhereTheQuestionAsksForOne(t *testing.T) {
	t.Parallel()

	run := newMerging("")
	assert.Equal(t, []ui.Action{{Key: 'e', Name: explainIt}, {Key: 'd', Name: mergeIt}}, actionsOf(run.helps()))
}

func TestAMergeIsShownThenHandedToTheInstallation(t *testing.T) {
	t.Parallel()

	run := newMerging(aMerge, 'y')

	err := run.merge(t)
	require.ErrorIs(t, err, ai.ErrAnswered, "installed, the question is answered")
	assert.Equal(t, []string{mergedFile}, run.installed)
	assert.True(t, strings.HasSuffix(run.out.String(), mergeWaiting+mergeNotes), run.out.String())

	sent := mergeRequest(t.Context())
	sent.Parts = append(sent.Parts, failure().Parts[1])
	assert.Equal(t, []string{sent.Text()}, run.ai.Inputs(), "the request for a merge, then the profile")
}

func TestAMergeNotInstalledLeavesTheQuestion(t *testing.T) {
	t.Parallel()

	run := newMerging(`{"file": "x\n", "notes": ""}`, 'y')
	run.answered = false

	require.NoError(t, run.merge(t))
	assert.Equal(t, []string{"x\n"}, run.installed)
	assert.True(t, strings.HasSuffix(run.out.String(), mergeWaiting), "no notes to show")
}

func TestAMergeThatFailsToInstallIsTheActionsError(t *testing.T) {
	t.Parallel()

	run := newMerging(aMerge, 'y')
	run.err = errInstall

	require.ErrorIs(t, run.merge(t), errInstall)
}

func TestAnAnswerThatIsNoMergeIsShownAsItCame(t *testing.T) {
	t.Parallel()

	run := newMerging("Take the new version.\n", 'y')

	require.ErrorIs(t, run.merge(t), ai.ErrNotAMerge)
	assert.True(t, strings.HasSuffix(run.out.String(), mergeWaiting+
		"==> The answer of ask-ai:\n    Take the new version.\n"), run.out.String())
	assert.Empty(t, run.installed)
}

func TestNothingIsMergedUnlessSentAndAnswered(t *testing.T) {
	t.Parallel()

	refused := newMerging(aMerge, 'n')
	require.NoError(t, refused.merge(t))
	assert.Empty(t, refused.ai.Commands(), "nothing sent")
	assert.Empty(t, refused.installed)

	menu, out := screen('y')
	silent := &merging{menu: menu, out: out, answered: true}
	silent.ai.Script(runnertest.Answer{Result: runner.Result{ExitCode: 3}})
	require.EqualError(t, silent.merge(t), "no answer from ask-ai: it exited with status 3")
	assert.Empty(t, silent.installed)
}

func TestParseMerge(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		answer string
		want   ai.Merge
		err    string
	}{
		{"alone", aMerge, ai.Merge{File: mergedFile, Notes: theNotes}, ""},
		{"fenced", "```json\n" + aMerge + "\n```", ai.Merge{File: mergedFile, Notes: theNotes}, ""},
		{"a file of tags", `{"file": "<config>\n</config>\n"}`, ai.Merge{File: "<config>\n</config>\n", Notes: ""}, ""},
		{"without notes", `{"file": "a\n"}`, ai.Merge{File: "a\n", Notes: ""}, ""},
		{"an empty file", `{"file": "", "notes": "Nothing is left."}`, ai.Merge{File: "", Notes: "Nothing is left."}, ""},
		{"without a file", `{"notes": "x"}`, ai.Merge{}, "it has no file"},
		{"a field of its own", `{"file": "a", "commands": []}`, ai.Merge{}, "unknown field"},
		{"two objects", aMerge + aMerge, ai.Merge{}, "something follows the object"},
		{
			"conflict markers left", `{"file": "a\n<<<<<<< x\nb\n=======\nc\n>>>>>>> y\n"}`,
			ai.Merge{},
			"it still marks a conflict",
		},
		{"words", "Take it.", ai.Merge{}, "invalid character"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := ai.ParseMerge(tt.answer)
			if tt.err == "" {
				require.NoError(t, err)
				assert.Equal(t, tt.want, got)

				return
			}

			require.ErrorIs(t, err, ai.ErrNotAMerge)
			assert.ErrorContains(t, err, tt.err)
		})
	}
}

func TestAChatAfterAMergeGoesOnFromIt(t *testing.T) {
	t.Parallel()

	var fake runnertest.Fake

	fake.Script(answered(events(aSession, `{\"file\": \"merged\\n\", \"notes\": \"\"}`)), runnertest.Answer{})

	menu, _ := screen('y')
	backend, _ := claude(&fake)
	helps := assistant(backend, menu).Helps(subject, summary(new(int)), ai.Offers{
		Merging: &ai.Merging{
			Name: mergeIt, Request: mergeRequest,
			Install: func(context.Context, string) (bool, error) { return false, nil },
		},
	})

	require.NoError(t, helps[2].Do(t.Context()))
	require.NoError(t, helps[1].Do(t.Context()))

	commands := fake.Commands()
	require.Len(t, commands, 2, "the request for the merge, then the chat")
	assert.Equal(t, []string{program, safeMode, resume, sessionArgs(t, commands[0].Args)[1]}, commands[1].Args,
		"the chat goes on from the merge, sending nothing")
}
