// SPDX-License-Identifier: GPL-3.0-or-later

package ai

import (
	"cmp"
	"context"
	"errors"
	"slices"

	"github.com/OrbintSoft/emergup/internal/ui"
)

// Assistant does the AI actions of emergup's questions with Backend: before
// each request it asks on Menu whether to send it, with Extras to add, and
// every request ends with the profile of the system.
type Assistant struct {
	Backend Backend
	Menu    ui.Menu
	Extras  Extras
	// Profile gives the profile of the system; when it fails, the request
	// goes without it, and the user is told.
	Profile func(ctx context.Context) (Part, error)
}

// Help is an AI action of a question, and what does it: Do returns an
// error that wraps ui.ErrAborted when the user stops at a question of its
// own.
type Help struct {
	Action ui.Action
	Do     func(ctx context.Context) error
}

// Offers are the AI actions a question offers besides e and c, each when
// it is set.
type Offers struct {
	// Proposing offers d, which asks for commands to run.
	Proposing *Proposing
	// Investigating offers i, which investigates, when the backend does.
	Investigating *Investigating
	// Merging offers d, which asks for a configuration file merged with its
	// update; a question sets it or Proposing, not both.
	Merging *Merging
	// Setting offers d, which asks for values of the options of a kernel
	// configuration; a question sets one d alone.
	Setting *Setting
}

// Helps returns the AI actions of one question about subject, such as "the
// failure", whose request gives what to send: e explains it, i
// investigates it when offers say so and the backend investigates, c chats
// about it when the backend chats, and d, when offers say so, asks for
// commands to run, a merged file or values of options. They share a new
// conversation, so that a chat goes on from
// an explanation. A request is gathered only when an action sends it. A
// nil assistant has no AI action.
func (a *Assistant) Helps(subject string, request func(ctx context.Context) Request, offers Offers) []Help {
	return a.HelpsIn(NewConversation(), subject, request, offers)
}

// HelpsIn returns the AI actions of one question, as Helps does, in
// conversation, which the actions of other questions may share: those of a
// question go on from what was said at the questions before it. A chat
// sends the question's material first, unless an action of the question
// has sent it or the conversation has had its explanation, as when the
// question is asked again: the conversation may have had other questions'
// material alone.
func (a *Assistant) HelpsIn(conversation *Conversation, subject string, request func(ctx context.Context) Request,
	offers Offers,
) []Help {
	if a == nil {
		return nil
	}

	sent := new(bool)

	explain := Help{
		Action: ui.Action{Key: 'e', Name: "explain " + subject},
		Do: func(ctx context.Context) error {
			material := request(ctx)

			answered, err := Ask(ctx, a.Menu, a.Backend, conversation, a.complete(ctx, material), a.Extras)
			if answered {
				*sent = true

				conversation.explainedIt(material)
			}

			return err
		},
	}

	helps := []Help{explain}

	if investigator, investigates := a.Backend.(Investigator); investigates && offers.Investigating != nil {
		helps = append(helps, a.investigate(subject, offers.Investigating, investigator, conversation, sent))
	}

	if chatter, chats := a.Backend.(Chatter); chats {
		helps = append(helps, a.chat(subject, request, chatter, conversation, sent))
	}

	if offers.Proposing != nil {
		helps = append(helps, a.propose(offers.Proposing, conversation, sent))
	}

	if offers.Merging != nil {
		helps = append(helps, a.merge(offers.Merging, conversation, sent))
	}

	if offers.Setting != nil {
		helps = append(helps, a.set(offers.Setting, conversation, sent))
	}

	return helps
}

// chat returns the c action of a question about subject, whose request
// gives what to send, in conversation: unless sent says that an action of
// the question has sent it, or the conversation has had its explanation,
// the chat sends it first, once the user agrees, as Ask does; with nothing
// sent, there is no chat.
func (a *Assistant) chat(subject string, request func(ctx context.Context) Request, chatter Chatter,
	conversation *Conversation, sent *bool,
) Help {
	return Help{
		Action: ui.Action{Key: 'c', Name: "chat about " + subject},
		Do: func(ctx context.Context) error {
			if !*sent {
				material := request(ctx)

				if !conversation.hasExplained(material) {
					answered, err := Ask(ctx, a.Menu, chatter, conversation, a.complete(ctx, material), a.Extras)
					if err != nil || !answered {
						return err
					}

					conversation.explainedIt(material)
				}

				*sent = true
			}

			return chatter.Chat(ctx, conversation)
		},
	}
}

// complete returns request ended with the profile of the system, or
// without it, said to the user, when it cannot be had.
func (a *Assistant) complete(ctx context.Context, request Request) Request {
	profile, err := a.Profile(ctx)
	if err != nil {
		a.Menu.Printer.Notice("the profile of the system is not sent: " + err.Error())

		return request
	}

	request.Parts = append(slices.Clip(request.Parts), profile)

	return request
}

// answerOf asks on assistant's menu whether to send request, ended with
// the profile of the system, with assistant's extras; once the user says
// to, it sends it in conversation, saying that it waits for what, such as
// "the commands", and returns the answer as parse reads it, and true. Once
// the AI has answered, sent says that the conversation has the question's
// material. An answer that parse cannot read is shown as it came, and is
// the error; a request the user does not send returns false, and no error.
//
//nolint:ireturn // T is the concrete type that parse returns, which its caller reads.
func answerOf[T any](ctx context.Context, assistant *Assistant, request Request, what string,
	conversation *Conversation, sent *bool, parse func(answer string) (T, error),
) (T, bool, error) {
	var none T

	name := assistant.Backend.Name()

	request, send, err := Confirm(ctx, assistant.Menu, name, assistant.complete(ctx, request), assistant.Extras)
	if err != nil || !send {
		return none, false, err
	}

	assistant.Menu.Printer.Info("Waiting for " + what + " of " + name + ".")

	answer, err := assistant.Backend.Answer(ctx, conversation, request)
	if err != nil {
		return none, false, err //nolint:wrapcheck // A backend's error says what failed already.
	}

	*sent = true

	read, err := parse(answer)
	if err != nil {
		assistant.Menu.Printer.Info("The answer of " + name + ":")
		rows(assistant.Menu.Printer, answer)

		return none, false, err
	}

	return read, true, nil
}

// Asker asks a question with actions, as ui.Menu's Ask and Choose do.
type Asker = func(ctx context.Context, question string, actions ...ui.Action) (ui.Action, error)

// Offer asks question through ask with actions, then the AI actions of
// helps, until one of actions is chosen, which it returns: an AI action
// chosen is done, and the question is asked again, unless the action
// answered it itself (ErrAnswered), which Offer then returns. An AI action that fails
// is said with printer and is no error of the question; one the user stops,
// at a question of its own or by stopping the run, ends it with its error.
func Offer(ctx context.Context, printer ui.Printer, ask Asker, question string, actions []ui.Action,
	helps []Help,
) (ui.Action, error) {
	offered := slices.Concat(actions, helpActions(helps))

	for {
		action, err := ask(ctx, question, offered...)
		if err != nil {
			return action, err
		}

		index := slices.IndexFunc(helps, func(help Help) bool { return help.Action == action })
		if index < 0 {
			return action, nil
		}

		err = helps[index].Do(ctx)

		switch {
		case errors.Is(err, ErrAnswered):
			return action, nil
		case errors.Is(err, ui.ErrAborted):
			return ui.Action{Key: 0, Name: ""}, err
		case ctx.Err() != nil:
			return ui.Action{Key: 0, Name: ""}, cmp.Or(err, ctx.Err()) //nolint:wrapcheck // Its own error, or the stop.
		case err != nil:
			printer.Notice(err.Error())
		}
	}
}

// helpActions returns the actions of helps.
func helpActions(helps []Help) []ui.Action {
	actions := make([]ui.Action, 0, len(helps))
	for _, help := range helps {
		actions = append(actions, help.Action)
	}

	return actions
}
