// SPDX-License-Identifier: GPL-3.0-or-later

package ai_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/OrbintSoft/emergup/internal/ai"
	"github.com/OrbintSoft/emergup/internal/runner/runnertest"
	"github.com/OrbintSoft/emergup/internal/ui"
)

// The subject of the question of the tests, and the names of the actions
// about it.
const (
	subject   = "the failure"
	explainIt = "explain the failure"
	chatIt    = "chat about the failure"
)

// assistant returns the assistant of the tests: backend, asking on menu,
// with the profile of failure.
func assistant(backend ai.Backend, menu ui.Menu) *ai.Assistant {
	return &ai.Assistant{
		Backend: backend, Menu: menu, Extras: ai.Extras{},
		Profile: func(context.Context) (ai.Part, error) { return failure().Parts[1], nil },
	}
}

// summary returns the request of failure without the profile, counting in
// gathered how often it is gathered.
func summary(gathered *int) func(context.Context) ai.Request {
	return func(context.Context) ai.Request {
		*gathered++

		return ai.ExplainFailure(failure().Parts[0])
	}
}

// actionsOf returns the actions of helps.
func actionsOf(helps []ai.Help) []ui.Action {
	actions := make([]ui.Action, 0, len(helps))
	for _, help := range helps {
		actions = append(actions, help.Action)
	}

	return actions
}

func TestAnAssistantOffersToChatWhenItsBackendChats(t *testing.T) {
	t.Parallel()

	var (
		fake     runnertest.Fake
		gathered int
	)

	menu, _ := screen()
	claudeCode, _ := claude(&fake)

	assert.Equal(t, []ui.Action{{Key: 'e', Name: explainIt}},
		actionsOf(assistant(ai.Command{Runner: &fake, Args: []string{askAI}}, menu).Helps(subject, summary(&gathered),
			ai.Offers{})))
	assert.Equal(t, []ui.Action{{Key: 'e', Name: explainIt}, {Key: 'c', Name: chatIt}},
		actionsOf(assistant(claudeCode, menu).Helps(subject, summary(&gathered), ai.Offers{})))

	var none *ai.Assistant
	assert.Empty(t, none.Helps(subject, summary(&gathered), ai.Offers{}), "without an assistant, no AI action")

	assert.Zero(t, gathered, "nothing is gathered before it is sent")
	assert.Empty(t, fake.Commands())
}

func TestAnExplanationSendsTheMaterialThenTheProfile(t *testing.T) {
	t.Parallel()

	var (
		fake     runnertest.Fake
		gathered int
	)

	menu, out := screen('y')

	helper := assistant(ai.Command{Runner: &fake, Args: []string{askAI}}, menu)
	helps := helper.Helps(subject, summary(&gathered), ai.Offers{})
	require.NoError(t, helps[0].Do(t.Context()))

	assert.Equal(t, []string{failure().Text()}, fake.Inputs())
	assert.Equal(t, 1, gathered)
	assert.Equal(t, listed+"==> Send them to ask-ai? [Y/v/n/?] send them\n==> The answer of ask-ai:\n", out.String())
}

func TestARequestGoesWithoutTheProfileWhenItCannotBeHad(t *testing.T) {
	t.Parallel()

	var (
		fake     runnertest.Fake
		gathered int
	)

	menu, out := screen('y')

	helper := assistant(ai.Command{Runner: &fake, Args: []string{askAI}}, menu)
	helper.Profile = func(context.Context) (ai.Part, error) { return ai.Part{}, errBroken }

	require.NoError(t, helper.Helps(subject, summary(&gathered), ai.Offers{})[0].Do(t.Context()))

	assert.Equal(t, []string{ai.ExplainFailure(failure().Parts[0]).Text()}, fake.Inputs())
	assert.Contains(t, out.String(), "==> the profile of the system is not sent: exec format error\n"+
		"==> To send to ask-ai:\n")
}

// sessionArgs returns the option and the session that args, a command line
// of Claude Code, names.
func sessionArgs(t *testing.T, args []string) []string {
	t.Helper()

	for _, option := range []string{startSession, resume} {
		if index := slices.Index(args, option); index >= 0 && index+1 < len(args) {
			return args[index : index+2]
		}
	}

	require.Failf(t, "no session", "in %q", args)

	return nil
}

func TestTheAIActionsOfAQuestionShareItsConversation(t *testing.T) {
	t.Parallel()

	var (
		fake     runnertest.Fake
		gathered int
	)

	fake.Script(answered(events(aSession, "It dies.")), runnertest.Answer{}, answered(events(aSession, "Again.")))

	menu, _ := screen('y', 'y')
	backend, _ := claude(&fake)
	helper := assistant(backend, menu)

	first := helper.Helps(subject, summary(&gathered), ai.Offers{})
	require.NoError(t, first[0].Do(t.Context()))
	require.NoError(t, first[1].Do(t.Context()))
	require.NoError(t, helper.Helps(subject, summary(&gathered), ai.Offers{})[0].Do(t.Context()))

	commands := fake.Commands()
	require.Len(t, commands, 3)

	explained := sessionArgs(t, commands[0].Args)
	assert.Equal(t, startSession, explained[0])
	assert.Equal(t, []string{resume, explained[1]}, sessionArgs(t, commands[1].Args),
		"the chat goes on from the explanation")

	next := sessionArgs(t, commands[2].Args)
	assert.Equal(t, startSession, next[0], "the next question starts a conversation of its own")
	assert.NotEqual(t, explained[1], next[1])

	assert.Equal(t, 2, gathered, "a chat that goes on from the conversation sends nothing again")
}

func TestTheAIActionsOfQuestionsGivenOneConversationShareIt(t *testing.T) {
	t.Parallel()

	var (
		fake     runnertest.Fake
		gathered int
	)

	fake.Script(answered(events(aSession, "It dies.")), answered(events(aSession, "The next one.")),
		runnertest.Answer{}, runnertest.Answer{}, answered(events(aSession, "Again.")))

	menu, _ := screen('y', 'y', 'y')
	backend, _ := claude(&fake)
	helper := assistant(backend, menu)
	conversation := ai.NewConversation()

	require.NoError(t, helper.HelpsIn(conversation, subject, summary(&gathered), ai.Offers{})[0].Do(t.Context()))

	next := helper.HelpsIn(conversation, subject, func(context.Context) ai.Request {
		gathered++

		return ai.ExplainFailure(ai.Part{Title: "The next failure", Text: "It dies again.\n"})
	}, ai.Offers{})
	require.NoError(t, next[1].Do(t.Context()))
	require.NoError(t, next[1].Do(t.Context()))
	require.NoError(t, next[0].Do(t.Context()))

	commands := fake.Commands()
	require.Len(t, commands, 5)
	assert.Equal(t, []string{startSession, conversation.ID}, sessionArgs(t, commands[0].Args))
	assert.Equal(t, []string{resume, conversation.ID}, sessionArgs(t, commands[1].Args),
		"the chat of the next question goes on from the explanation of the first")
	assert.Contains(t, commands[1].Args, "-p", "sending the next question's material first")
	assert.Equal(t, []string{program, safeMode, resume, conversation.ID}, commands[2].Args, "then the chat")
	assert.Equal(t, []string{program, safeMode, resume, conversation.ID}, commands[3].Args,
		"a chat once the material is sent sends nothing")
	assert.Equal(t, []string{resume, conversation.ID}, sessionArgs(t, commands[4].Args))
	assert.Contains(t, commands[4].Args, "-p", "an explanation sends the material every time")
	assert.Equal(t, 3, gathered)

	var none *ai.Assistant
	assert.Empty(t, none.HelpsIn(conversation, subject, summary(&gathered), ai.Offers{}),
		"without an assistant, no AI action")
}

func TestAQuestionAskedAgainWithTheSameMaterialChatsWithoutSendingIt(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		first  int
		script []runnertest.Answer
	}{
		{"once explained", 0, []runnertest.Answer{answered(events(aSession, "It dies.")), {}}},
		{"once a chat sent it", 1, []runnertest.Answer{answered(events(aSession, "It dies.")), {}, {}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var (
				fake     runnertest.Fake
				gathered int
			)

			fake.Script(tt.script...)

			menu, out := screen('y')
			backend, _ := claude(&fake)
			helper := assistant(backend, menu)
			conversation := ai.NewConversation()

			first := helper.HelpsIn(conversation, subject, summary(&gathered), ai.Offers{})
			require.NoError(t, first[tt.first].Do(t.Context()))
			require.NoError(t, helper.HelpsIn(conversation, subject, summary(&gathered), ai.Offers{})[1].Do(t.Context()))

			commands := fake.Commands()
			require.Len(t, commands, len(tt.script))
			assert.Equal(t, []string{program, safeMode, resume, conversation.ID}, commands[len(commands)-1].Args,
				"the chat goes on from the same material")
			assert.Equal(t, 1, strings.Count(out.String(), "==> Send them to claude?"), "and sends nothing")
			assert.Equal(t, 2, gathered, "gathered to be compared")
		})
	}
}

func TestAChatAfterAnExplanationNotSentSendsTheMaterial(t *testing.T) {
	t.Parallel()

	var fake runnertest.Fake

	fake.Script(answered(events(aSession, "It dies.")))

	backend, _ := claude(&fake)
	menu, out := screen('n', 'y')

	helps := assistant(backend, menu).HelpsIn(&ai.Conversation{ID: aSession, Started: true}, subject,
		summary(new(int)), ai.Offers{})
	require.NoError(t, helps[0].Do(t.Context()))
	require.NoError(t, helps[1].Do(t.Context()))

	commands := fake.Commands()
	require.Len(t, commands, 2, "the material, then the chat")
	assert.Contains(t, commands[0].Args, "-p")
	assert.Equal(t, 2, strings.Count(out.String(), "==> Send them to claude?"))
}

func TestAChatSendsTheMaterialOfItsQuestionFirst(t *testing.T) {
	t.Parallel()

	var (
		fake     runnertest.Fake
		gathered int
	)

	fake.Script(answered(events(aSession, "It dies.")))

	backend, _ := claude(&fake)
	menu, out := screen('y')

	helps := assistant(backend, menu).Helps(subject, summary(&gathered), ai.Offers{})
	require.NoError(t, helps[1].Do(t.Context()))

	commands := fake.Commands()
	require.Len(t, commands, 2, "the request, then the chat")
	assert.Contains(t, commands[0].Args, "-p")
	assert.Equal(t, []string{program, safeMode, resume, sessionArgs(t, commands[0].Args)[1]}, commands[1].Args)
	assert.Contains(t, out.String(), "==> Send them to claude? [Y/v/n/?] send them\n==> The answer of claude:\n")
	assert.Equal(t, 1, gathered)
}

func TestNoChatWithoutTheMaterial(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		conversation *ai.Conversation
	}{
		{"in a new conversation", ai.NewConversation()},
		{"in one that another question started", &ai.Conversation{ID: aSession, Started: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var fake runnertest.Fake

			backend, _ := claude(&fake)
			menu, _ := screen('n')

			helps := assistant(backend, menu).HelpsIn(tt.conversation, subject, summary(new(int)), ai.Offers{})
			require.NoError(t, helps[1].Do(t.Context()))
			assert.Empty(t, fake.Commands(), "the user sent nothing: no chat")
		})
	}
}

// errNoAnswer is the error of an AI action whose backend gave no answer.
var errNoAnswer = errors.New("no answer from ask-ai: it exited with status 3")

// recorded returns an AI action of key that counts in done how often it is
// done, and ends with err.
func recorded(key rune, done *int, err error) ai.Help {
	return ai.Help{
		Action: ui.Action{Key: key, Name: "explain it"},
		Do: func(context.Context) error {
			*done++

			return err
		},
	}
}

// goOnOrStop returns the actions of the question of the tests of Offer.
func goOnOrStop() []ui.Action {
	return []ui.Action{{Key: 'y', Name: "go on"}, {Key: 'n', Name: "stop"}}
}

// goOnPrompt is the question of the tests of Offer, with an AI action.
const goOnPrompt = "==> Go on? [Y/n/e/?] "

func TestOfferDoesAnAIActionThenAsksAgain(t *testing.T) {
	t.Parallel()

	var done int

	menu, out := screen('e', 'n')

	actions := goOnOrStop()

	action, err := ai.Offer(t.Context(), menu.Printer, menu.Ask, "Go on?", actions, []ai.Help{recorded('e', &done, nil)})
	require.NoError(t, err)
	assert.Equal(t, actions[1], action)
	assert.Equal(t, 1, done)
	assert.Equal(t, goOnPrompt+"explain it\n"+goOnPrompt+"stop\n", out.String())
}

func TestOfferSaysAnAIActionThatFails(t *testing.T) {
	t.Parallel()

	var done int

	menu, out := screen('e', ui.KeyEnter)

	actions := goOnOrStop()

	action, err := ai.Offer(t.Context(), menu.Printer, menu.Ask, "Go on?", actions,
		[]ai.Help{recorded('e', &done, errNoAnswer)})
	require.NoError(t, err, "a notice, not an error of the question")
	assert.Equal(t, actions[0], action)
	assert.Equal(t, goOnPrompt+"explain it\n==> "+errNoAnswer.Error()+"\n"+goOnPrompt+"go on\n", out.String())
}

func TestAnAIActionThatAnswersTheQuestionEndsIt(t *testing.T) {
	t.Parallel()

	var done int

	menu, out := screen('e')

	action, err := ai.Offer(t.Context(), menu.Printer, menu.Ask, "Go on?", goOnOrStop(),
		[]ai.Help{recorded('e', &done, fmt.Errorf("merged: %w", ai.ErrAnswered))})
	require.NoError(t, err)
	assert.Equal(t, ui.Action{Key: 'e', Name: "explain it"}, action, "the AI action itself")
	assert.Equal(t, goOnPrompt+"explain it\n", out.String(), "asked once")
}

func TestAnAIActionThatIsStoppedEndsTheQuestion(t *testing.T) {
	t.Parallel()

	aborted := fmt.Errorf("asking whether to send it: %w", ui.ErrAborted)

	tests := []struct {
		name string
		err  error
		// cancel is whether the action ends once the run is stopped.
		cancel bool
		want   error
	}{
		{"aborted at a question of its own", aborted, false, ui.ErrAborted},
		{"ended by a signal", errNoAnswer, true, errNoAnswer},
		{"ended well once the run is stopped", nil, true, context.Canceled},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			menu, out := screen('e', 'n')
			help := ai.Help{
				Action: ui.Action{Key: 'e', Name: explainIt},
				Do: func(context.Context) error {
					if tt.cancel {
						cancel()
					}

					return tt.err
				},
			}

			_, err := ai.Offer(ctx, menu.Printer, menu.Ask, "Go on?", goOnOrStop(), []ai.Help{help})
			require.ErrorIs(t, err, tt.want)
			assert.Equal(t, goOnPrompt+"explain the failure\n", out.String(), "neither said nor asked again")
		})
	}
}
