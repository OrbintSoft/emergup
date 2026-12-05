// SPDX-License-Identifier: GPL-3.0-or-later

package ai_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/OrbintSoft/emergup/internal/ai"
	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/runner/runnertest"
	"github.com/OrbintSoft/emergup/internal/ui"
)

// The name of the d action of the tests, and what the screen shows of the
// proposal of aProposal.
const (
	proposeIt   = "propose the commands"
	waiting     = "==> Waiting for the commands of ask-ai.\n"
	theProposal = "==> The commands of ask-ai:\n" +
		"    1. as root: eselect profile set default/linux/amd64/23.0\n" +
		"       Switches to the profile the news item asks for.\n" +
		"    2. /usr/bin/true\n" +
		"       Changes nothing.\n" +
		"==> The notes of ask-ai:\n" +
		"    Edit /etc/portage/make.conf by hand.\n"
	firstCommand  = "==> Command 1 of 2, as root: eselect profile set default/linux/amd64/23.0\n"
	secondCommand = "==> Command 2 of 2: /usr/bin/true\n"
	runPrompt     = "==> Run it? [r/s/a/?] "
)

// proposing is a run of the d action of the tests: the AI, the command
// backend ask-ai, answers on ai; the commands confirmed run on system.
type proposing struct {
	ai     runnertest.Fake
	system runnertest.Fake
	menu   ui.Menu
	out    *bytes.Buffer
}

// newProposing returns a run of the d action whose AI answers answer and
// whose screen answers keys.
func newProposing(answer string, keys ...rune) *proposing {
	menu, out := screen(keys...)
	run := &proposing{menu: menu, out: out}
	run.ai.Script(runnertest.Answer{Result: runner.Result{Output: []byte(answer)}})

	return run
}

// request is the request for commands of the tests, without the profile.
func request(context.Context) ai.Request {
	return ai.Request{Instructions: "Propose the commands.\n", Parts: failure().Parts[:1]}
}

// helps returns the AI actions of the question of the run, d among them.
func (p *proposing) helps() []ai.Help {
	helper := assistant(ai.Command{Runner: &p.ai, Args: []string{askAI}}, p.menu)

	return helper.Helps(subject, summary(new(int)), ai.Offers{
		Proposing: &ai.Proposing{Name: proposeIt, Request: request, Runner: &p.system}, Investigating: nil,
	})
}

// propose does the d action of the run.
func (p *proposing) propose(t *testing.T) error {
	t.Helper()

	helps := p.helps()
	require.Len(t, helps, 2)

	return helps[1].Do(t.Context()) //nolint:wrapcheck // The action's own error, which the tests check.
}

func TestTheAssistantProposesCommandsWhereTheQuestionAsksForThem(t *testing.T) {
	t.Parallel()

	run := newProposing("")
	assert.Equal(t, []ui.Action{{Key: 'e', Name: explainIt}, {Key: 'd', Name: proposeIt}}, actionsOf(run.helps()))

	var fake runnertest.Fake

	backend, _ := claude(&fake)
	assert.Equal(t,
		[]ui.Action{{Key: 'e', Name: explainIt}, {Key: 'c', Name: chatIt}, {Key: 'd', Name: proposeIt}},
		actionsOf(assistant(backend, run.menu).Helps(subject, summary(new(int)),
			ai.Offers{Proposing: &ai.Proposing{Name: proposeIt, Request: request, Runner: &run.system}, Investigating: nil})))
}

func TestTheProposedCommandsRunOnlyOnceConfirmed(t *testing.T) {
	t.Parallel()

	run := newProposing(aProposal, 'y', 'r', 's')

	require.NoError(t, run.propose(t))
	assert.True(t, strings.HasSuffix(run.out.String(), "==> Send them to ask-ai? [Y/v/n/?] send them\n"+
		waiting+theProposal+firstCommand+runPrompt+"run it\n"+secondCommand+runPrompt+"skip it\n"), run.out.String())

	sent := request(t.Context())
	sent.Parts = append(sent.Parts, failure().Parts[1])
	assert.Equal(t, []string{sent.Text()}, run.ai.Inputs(), "the request for commands, then the profile")

	assert.Equal(t, []runner.Command{{
		Args: []string{"eselect", "profile", "set", "default/linux/amd64/23.0"}, Mode: runner.Stream, Root: true,
	}}, run.system.Commands(), "only the command confirmed, as root, as the AI says it needs")
}

func TestEnterRunsNoProposedCommand(t *testing.T) {
	t.Parallel()

	run := newProposing(aProposal, 'y', ui.KeyEnter, 's', 'a')

	require.NoError(t, run.propose(t))
	assert.Contains(t, run.out.String(), firstCommand+runPrompt+"\n"+
		"==> Not an answer: press one of the keys in brackets, or ? for the list.\n"+runPrompt+"skip it\n"+
		secondCommand+runPrompt+"skip the rest\n")
	assert.Empty(t, run.system.Commands())
}

func TestSkippingTheRestRunsNoOtherCommand(t *testing.T) {
	t.Parallel()

	run := newProposing(aProposal, 'y', 'a')

	require.NoError(t, run.propose(t))
	assert.True(t, strings.HasSuffix(run.out.String(), firstCommand+runPrompt+"skip the rest\n"), run.out.String())
	assert.Empty(t, run.system.Commands())
}

func TestAProposedCommandThatFailsIsSaidAndTheNextAskedAbout(t *testing.T) {
	t.Parallel()

	run := newProposing(aProposal, 'y', 'r', 'r')
	run.system.Script(runnertest.Answer{Result: runner.Result{ExitCode: 2}})

	require.NoError(t, run.propose(t), "a failed command is no failure of the action")
	assert.Contains(t, run.out.String(), firstCommand+runPrompt+"run it\n==> eselect exited with status 2\n"+
		secondCommand+runPrompt+"run it\n")

	commands := run.system.Commands()
	require.Len(t, commands, 2)
	assert.True(t, commands[0].Root)
	assert.False(t, commands[1].Root, "as the invoking user, as the AI says it needs no root")

	broken := newProposing(aProposal, 'y', 'r', 's')
	broken.system.Script(runnertest.Answer{Result: runner.Result{ExitCode: -1}, Err: errBroken})

	require.NoError(t, broken.propose(t))
	assert.Contains(t, broken.out.String(), runPrompt+"run it\n==> exec format error\n"+secondCommand)
}

func TestAnAnswerThatProposesNothingIsShownAsItCame(t *testing.T) {
	t.Parallel()

	run := newProposing("Run emerge -uDN @world.\nThen reboot.\n", 'y')

	err := run.propose(t)
	require.ErrorIs(t, err, ai.ErrNotAProposal)
	assert.True(t, strings.HasSuffix(run.out.String(), waiting+
		"==> The answer of ask-ai:\n    Run emerge -uDN @world.\n    Then reboot.\n"), run.out.String())
	assert.Empty(t, run.system.Commands())
}

func TestAProposalOfNoCommandSaysSo(t *testing.T) {
	t.Parallel()

	run := newProposing(`{"commands": [], "notes": "Nothing to do before the update.\nCheck it after."}`, 'y')

	require.NoError(t, run.propose(t))
	assert.True(t, strings.HasSuffix(run.out.String(), waiting+"==> ask-ai proposes no command.\n"+
		"==> The notes of ask-ai:\n    Nothing to do before the update.\n    Check it after.\n"), run.out.String())
	assert.NotContains(t, run.out.String(), "Run it?")
}

func TestNothingIsProposedOrRunUnlessSentAndAnswered(t *testing.T) {
	t.Parallel()

	refused := newProposing(aProposal, 'n')
	require.NoError(t, refused.propose(t))
	assert.Empty(t, refused.ai.Commands(), "nothing sent")
	assert.NotContains(t, refused.out.String(), "Waiting")

	stopped := newProposing(aProposal, 'y', ui.KeyInterrupt)
	require.ErrorIs(t, stopped.propose(t), ui.ErrAborted, "Ctrl-C at a command stops the run")
	assert.Empty(t, stopped.system.Commands())

	menu, out := screen('y')
	silent := &proposing{menu: menu, out: out}
	silent.ai.Script(runnertest.Answer{Result: runner.Result{ExitCode: 3}})
	require.EqualError(t, silent.propose(t), "no answer from ask-ai: it exited with status 3")
	assert.Empty(t, silent.system.Commands())
}

// stopping is a runner whose command stops the run, as Ctrl-C does while
// a command runs on the terminal.
type stopping struct {
	stop context.CancelFunc
	ran  int
}

func (s *stopping) Run(context.Context, runner.Command) (runner.Result, error) {
	s.ran++
	s.stop()

	return runner.Result{ExitCode: 130}, nil
}

func TestAStopWhileACommandRunsEndsTheProposal(t *testing.T) {
	t.Parallel()

	ctx, stop := context.WithCancel(t.Context())
	defer stop()

	menu, out := screen('r', 'r')
	system := &stopping{stop: stop}

	proposal, err := ai.ParseProposal(aProposal)
	require.NoError(t, err)

	require.ErrorIs(t, ai.RunProposal(ctx, menu, system, "ask-ai", proposal), context.Canceled)
	assert.Equal(t, 1, system.ran)
	assert.NotContains(t, out.String(), secondCommand, "no question after the stop")
}

func TestAProposalGoesOnFromTheConversationOfTheQuestion(t *testing.T) {
	t.Parallel()

	var fake runnertest.Fake

	fake.Script(
		answered(events(aSession, "It dies.")),
		answered(events(aSession, `{\"commands\": []}`)),
	)

	menu, out := screen('y', 'y')
	backend, _ := claude(&fake)
	helps := assistant(backend, menu).Helps(subject, summary(new(int)),
		ai.Offers{
			Proposing:     &ai.Proposing{Name: proposeIt, Request: request, Runner: &runnertest.Fake{}},
			Investigating: nil,
		})

	require.NoError(t, helps[0].Do(t.Context()))
	require.NoError(t, helps[2].Do(t.Context()))
	assert.Contains(t, out.String(), "==> claude proposes no command.\n")
	assert.NotContains(t, out.String(), "The notes of", "no notes, no heading for them")

	commands := fake.Commands()
	require.Len(t, commands, 2)

	explained := sessionArgs(t, commands[0].Args)
	assert.Equal(t, []string{resume, explained[1]}, sessionArgs(t, commands[1].Args),
		"the request for commands goes on from the explanation")
}

func TestAChatAfterAProposalGoesOnFromIt(t *testing.T) {
	t.Parallel()

	var fake runnertest.Fake

	fake.Script(answered(events(aSession, `{\"commands\": []}`)), runnertest.Answer{})

	menu, _ := screen('y')
	backend, _ := claude(&fake)
	helps := assistant(backend, menu).Helps(subject, summary(new(int)),
		ai.Offers{Proposing: &ai.Proposing{Name: proposeIt, Request: request, Runner: &runnertest.Fake{}}})

	require.NoError(t, helps[2].Do(t.Context()))
	require.NoError(t, helps[1].Do(t.Context()))

	commands := fake.Commands()
	require.Len(t, commands, 2, "the request for commands, then the chat")
	assert.Equal(t, []string{program, safeMode, resume, sessionArgs(t, commands[0].Args)[1]}, commands[1].Args,
		"the chat goes on from the proposal, sending nothing")
}
