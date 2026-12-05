// SPDX-License-Identifier: GPL-3.0-or-later

package ai

import (
	"context"
	"fmt"
	"path"
	"strconv"
	"strings"

	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/ui"
)

// Proposing is what the d action of a question needs: it asks the AI for
// commands, shows them, and runs those the user confirms.
type Proposing struct {
	// Name names the action on the question.
	Name string
	// Request gives the request for the commands; the profile of the
	// system is added to it.
	Request func(ctx context.Context) Request
	// Runner runs the commands the user confirms, elevating those that
	// need root.
	Runner runner.Runner
}

// propose returns the d action of a question, in conversation: once the
// user sends the request, the answer, a proposal, is shown and its
// commands asked about one by one. An answer that is not a proposal is
// shown as it came, and is the action's error. Once the AI has answered,
// sent says that the conversation has the question's material.
func (a *Assistant) propose(proposing *Proposing, conversation *Conversation, sent *bool) Help {
	return Help{
		Action: ui.Action{Key: 'd', Name: proposing.Name},
		Do: func(ctx context.Context) error {
			name := a.Backend.Name()

			request, send, err := Confirm(ctx, a.Menu, name, a.complete(ctx, proposing.Request(ctx)), a.Extras)
			if err != nil || !send {
				return err
			}

			a.Menu.Printer.Info("Waiting for the commands of " + name + ".")

			answer, err := a.Backend.Answer(ctx, conversation, request)
			if err != nil {
				return err //nolint:wrapcheck // A backend's error says what failed already.
			}

			*sent = true

			proposal, err := ParseProposal(answer)
			if err != nil {
				a.Menu.Printer.Info("The answer of " + name + ":")
				rows(a.Menu.Printer, answer)

				return err
			}

			return RunProposal(ctx, a.Menu, proposing.Runner, name, proposal)
		},
	}
}

// RunProposal shows on menu the commands that backend, the AI named so,
// proposes, and its notes, then asks about each command in turn, with no
// usual answer: r runs it with run, elevated when it needs root, s skips
// it, a skips the rest. A command that fails is said, and the next one is
// asked about. Ctrl-C or the end of the input at a question, or a stop
// while a command runs, ends it with an error.
func RunProposal(ctx context.Context, menu ui.Menu, run runner.Runner, backend string, proposal Proposal) error {
	showProposal(menu.Printer, backend, proposal)

	runIt := ui.Action{Key: 'r', Name: "run it"}
	skip := ui.Action{Key: 's', Name: "skip it"}
	skipRest := ui.Action{Key: 'a', Name: "skip the rest"}

	for index, command := range proposal.Commands {
		heading := fmt.Sprintf("Command %d of %d: ", index+1, len(proposal.Commands))
		if command.Root {
			heading = fmt.Sprintf("Command %d of %d, as root: ", index+1, len(proposal.Commands))
		}

		menu.Printer.Info(heading + runner.CommandLine(command.Args))

		action, err := menu.Choose(ctx, "Run it?", runIt, skip, skipRest)

		switch {
		case err != nil:
			return fmt.Errorf("asking whether to run it: %w", err)
		case action == skipRest:
			return nil
		case action == skip:
			continue
		}

		runProposed(ctx, menu.Printer, run, command)

		if err := ctx.Err(); err != nil {
			return err //nolint:wrapcheck // The stop of the run, as it is.
		}
	}

	return nil
}

// showProposal writes with printer the commands of proposal, each with
// what it is for, then its notes; backend names the AI.
func showProposal(printer ui.Printer, backend string, proposal Proposal) {
	if len(proposal.Commands) == 0 {
		printer.Info(backend + " proposes no command.")
	} else {
		printer.Info("The commands of " + backend + ":")

		for index, command := range proposal.Commands {
			number := strconv.Itoa(index+1) + ". "
			printer.Row(ui.KindPlain, number+asRoot(command)+runner.CommandLine(command.Args))

			for line := range strings.Lines(strings.TrimSpace(command.Why)) {
				printer.Row(ui.KindPlain, strings.Repeat(" ", len(number))+strings.TrimSuffix(line, "\n"))
			}
		}
	}

	if strings.TrimSpace(proposal.Notes) != "" {
		printer.Info("The notes of " + backend + ":")
		rows(printer, proposal.Notes)
	}
}

// asRoot returns what comes before command in the list of a proposal:
// "as root: " when it needs root, nothing otherwise.
func asRoot(command Proposed) string {
	if command.Root {
		return "as root: "
	}

	return ""
}

// runProposed runs command with run, on the terminal, elevated when it
// needs root, and says with printer when it fails.
func runProposed(ctx context.Context, printer ui.Printer, run runner.Runner, command Proposed) {
	result, err := run.Run(ctx, runner.Command{
		Args: command.Args, Mode: runner.Stream, Root: command.Root, Env: nil, Watch: nil, Into: nil, Stdin: nil,
		Dir: "",
	})

	switch {
	case err != nil:
		printer.Notice(err.Error())
	case result.ExitCode != 0:
		printer.Notice(fmt.Sprintf("%s exited with status %d", path.Base(command.Args[0]), result.ExitCode))
	}
}

// rows writes text with printer, a row for each of its lines.
func rows(printer ui.Printer, text string) {
	for line := range strings.Lines(strings.TrimSpace(text)) {
		printer.Row(ui.KindPlain, strings.TrimSuffix(line, "\n"))
	}
}
