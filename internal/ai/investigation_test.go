// SPDX-License-Identifier: GPL-3.0-or-later

package ai_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/OrbintSoft/emergup/internal/ai"
	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/runner/runnertest"
	"github.com/OrbintSoft/emergup/internal/ui"
)

// The finding of the investigations of the tests, and what the screen
// shows of it.
const (
	aFinding = `{"diagnosis": "The compile phase dies.\nThe sources need a newer compiler.", ` +
		`"commands": [{"command": ["emerge", "--oneshot", "sys-devel/gcc"], "root": true, ` +
		`"why": "Builds the compiler the sources need."}], "notes": ""}`
	itsFinding = "==> The diagnosis of claude:\n" +
		"    The compile phase dies.\n" +
		"    The sources need a newer compiler.\n" +
		"==> The commands of claude:\n" +
		"    1. as root: emerge --oneshot sys-devel/gcc\n" +
		"       Builds the compiler the sources need.\n" +
		"==> Command 1 of 1, as root: emerge --oneshot sys-devel/gcc\n"
	investigateIt = "investigate the failure"
)

// finding returns the events of an investigation that reads a build log
// and answers with answer.
func finding(answer string) string {
	result, err := json.Marshal(answer)
	if err != nil {
		panic(err)
	}

	return strings.Join([]string{
		`{"type":"system","subtype":"init","session_id":"s"}`,
		toolUse("s", "t1", "Read", `{"file_path":"/var/tmp/portage/sys-devel/gcc/temp/build.log"}`),
		toolResult("s", "t1", `"1\tmake: *** Error 1"`, false),
		`{"type":"result","subtype":"success","is_error":false,"result":` + string(result) + `,"session_id":"s"}`,
	}, "\n") + "\n"
}

// investigation is a run of the i action of the tests: Claude Code answers
// on claude, the commands confirmed run on system.
type investigation struct {
	claude runnertest.Fake
	system runnertest.Fake
	menu   ui.Menu
	out    interface{ String() string }
	limits ai.Limits
}

// newInvestigation returns a run of the i action whose Claude Code answers
// answer, with the events of finding, and whose screen answers keys.
func newInvestigation(answer string, keys ...rune) *investigation {
	menu, out := screen(keys...)
	run := &investigation{menu: menu, out: out, limits: limits()}
	run.claude.Script(answered(finding(answer)))

	return run
}

// investigationRequest is the request of the investigations of the tests,
// without the profile.
func investigationRequest(context.Context) ai.Request {
	return ai.Request{Instructions: "Investigate the failure.\n", Parts: failure().Parts[:1]}
}

// helps returns the AI actions of the question of the run, offered with
// offers, whose Investigating the run fills in.
func (i *investigation) helps(offers ai.Offers) []ai.Help {
	backend, _ := claude(&i.claude)
	backend.Printer = i.menu.Printer

	offers.Investigating = &ai.Investigating{Request: investigationRequest, Limits: i.limits, Runner: &i.system}

	return assistant(backend, i.menu).Helps(subject, summary(new(int)), offers)
}

// investigate does the i action of the run.
func (i *investigation) investigate(t *testing.T) error {
	t.Helper()

	helps := i.helps(ai.Offers{Proposing: nil, Investigating: nil})
	require.Len(t, helps, 3)
	require.Equal(t, 'i', helps[1].Action.Key)

	return helps[1].Do(t.Context()) //nolint:wrapcheck // The action's own error, which the tests check.
}

func TestABackendThatInvestigatesOffersToInvestigate(t *testing.T) {
	t.Parallel()

	run := newInvestigation(aFinding)
	assert.Equal(t, []ui.Action{
		{Key: 'e', Name: explainIt},
		{Key: 'i', Name: investigateIt},
		{Key: 'c', Name: chatIt},
		{Key: 'd', Name: proposeIt},
	}, actionsOf(run.helps(ai.Offers{
		Proposing:     &ai.Proposing{Name: proposeIt, Request: request, Runner: &run.system},
		Investigating: nil,
	})))

	var fake runnertest.Fake

	command := assistant(ai.Command{Runner: &fake, Args: []string{askAI}}, run.menu)
	assert.Equal(t, []ui.Action{{Key: 'e', Name: explainIt}}, actionsOf(command.Helps(subject, summary(new(int)),
		ai.Offers{
			Proposing:     nil,
			Investigating: &ai.Investigating{Request: investigationRequest, Limits: limits(), Runner: &fake},
		})), "a command answers, and does not investigate")
}

func TestAnInvestigationSaysWhatTheAgentMayDoThenWhatItFinds(t *testing.T) {
	t.Parallel()

	run := newInvestigation(aFinding, 'y', 'r')

	require.NoError(t, run.investigate(t))

	out := run.out.String()
	assert.True(t, strings.HasPrefix(out, "==> What claude may do while it investigates:\n"+
		"    read the run directories and their failure reports, and the files of /etc/portage, /var/db/pkg\n"+
		"    run emerge --pretend *, emerge --info\n"+
		"    not run ps, who *\n"+
		"    spend at most $1.5\n"+
		"    anything else it tries is refused, not asked\n"+
		"==> To send to claude:\n"), out)
	assert.True(t, strings.HasSuffix(out, "==> Send them to claude? [Y/v/n/?] send them\n"+
		"==> The investigation of claude:\n"+
		"==> claude reads /var/tmp/portage/sys-devel/gcc/temp/build.log\n"+
		itsFinding+
		"==> Run it? [r/s/a/?] run it\n"), out)

	sent := investigationRequest(t.Context())
	sent.Parts = append(sent.Parts, failure().Parts[1])
	assert.Equal(t, []string{sent.Text()}, run.claude.Inputs(), "the request of the investigation, then the profile")
	assert.Subset(t, run.claude.Commands()[0].Args, []string{
		"dontAsk", "--add-dir", "/etc/portage", "/var/db/pkg", "--max-budget-usd", "1.5",
		"Bash(emerge --info)", "Bash(ps *)",
	}, "within the limits of the question")

	assert.Equal(t, []runner.Command{
		{Args: strings.Fields("emerge --oneshot sys-devel/gcc"), Mode: runner.Stream, Root: true},
	}, run.system.Commands(), "the fix confirmed, as root, as the agent says it needs")
}

func TestAnInvestigationWithNoLimitsSaysSo(t *testing.T) {
	t.Parallel()

	run := newInvestigation(aFinding, 'n')
	run.limits = ai.Limits{}

	require.NoError(t, run.investigate(t))
	assert.True(t, strings.HasPrefix(run.out.String(), "==> What claude may do while it investigates:\n"+
		"    read the run directories and their failure reports\n"+
		"    run no command\n"+
		"    spend with no limit\n"+
		"    anything else it tries is refused, not asked\n"), run.out.String())
	assert.Empty(t, run.claude.Commands(), "nothing sent")
}

func TestAnInvestigationThatFindsNothingToRunShowsItsAnswer(t *testing.T) {
	t.Parallel()

	run := newInvestigation("The compile phase dies.", 'y')

	err := run.investigate(t)
	require.ErrorIs(t, err, ai.ErrNotAFinding)
	assert.True(t, strings.HasSuffix(run.out.String(), "==> The answer of claude:\n    The compile phase dies.\n"),
		run.out.String())
	assert.Empty(t, run.system.Commands())
}

func TestAnInvestigationThatGivesNoAnswerFails(t *testing.T) {
	t.Parallel()

	menu, out := screen('y')
	run := &investigation{menu: menu, out: out, limits: limits()}
	run.claude.Script(runnertest.Answer{Result: runner.Result{ExitCode: 1}})

	require.EqualError(t, run.investigate(t), "no answer from claude: it exited with status 1")
	assert.Empty(t, run.system.Commands())
}

func TestAnInvestigationGoesOnFromTheConversationOfTheQuestion(t *testing.T) {
	t.Parallel()

	menu, out := screen('y', 'y', 's')
	run := &investigation{menu: menu, out: out, limits: limits()}
	run.claude.Script(answered(events(aSession, "It dies.")), answered(finding(aFinding)))

	helps := run.helps(ai.Offers{Proposing: nil, Investigating: nil})
	require.NoError(t, helps[0].Do(t.Context()))
	require.NoError(t, helps[1].Do(t.Context()))

	commands := run.claude.Commands()
	require.Len(t, commands, 2)

	explained := sessionArgs(t, commands[0].Args)
	assert.Equal(t, []string{resume, explained[1]}, sessionArgs(t, commands[1].Args),
		"the investigation goes on from the explanation")
}

func TestAChatAfterAnInvestigationGoesOnFromIt(t *testing.T) {
	t.Parallel()

	run := newInvestigation(aFinding, 'y', 's')
	run.claude.Script(runnertest.Answer{})

	helps := run.helps(ai.Offers{Proposing: nil, Investigating: nil})
	require.NoError(t, helps[1].Do(t.Context()))
	require.NoError(t, helps[2].Do(t.Context()))

	commands := run.claude.Commands()
	require.Len(t, commands, 2)

	investigated := sessionArgs(t, commands[0].Args)
	assert.Equal(t, []string{program, safeMode, resume, investigated[1]}, commands[1].Args,
		"the chat goes on from the investigation, sending nothing")
}
