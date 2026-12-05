// SPDX-License-Identifier: GPL-3.0-or-later

package ai

import (
	"context"
	"strings"

	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/ui"
)

// Investigating is what the i action of a question needs: the agent
// investigates within Limits, then proposes a fix, whose commands Runner
// runs once the user confirms each.
type Investigating struct {
	// Request gives the request of the investigation; the profile of the
	// system is added to it.
	Request func(ctx context.Context) Request
	Limits  Limits
	Runner  runner.Runner
}

// investigate returns the i action of a question about subject, in
// conversation, with investigator, the backend: once the user has seen
// what the agent may do and sends the request, what it does is shown as it
// does it; then its diagnosis, and its fix asked about one command at a
// time. An answer that is no finding is shown as it came, and is the
// action's error. Once the agent has answered, sent says that the
// conversation has the question's material.
func (a *Assistant) investigate(subject string, investigating *Investigating, investigator Investigator,
	conversation *Conversation, sent *bool,
) Help {
	return Help{
		Action: ui.Action{Key: 'i', Name: "investigate " + subject},
		Do: func(ctx context.Context) error {
			name := a.Backend.Name()

			showLimits(a.Menu.Printer, name, investigating.Limits, investigator.Spending(investigating.Limits))

			request, send, err := Confirm(ctx, a.Menu, name, a.complete(ctx, investigating.Request(ctx)), a.Extras)
			if err != nil || !send {
				return err
			}

			a.Menu.Printer.Info("The investigation of " + name + ":")

			answer, err := investigator.Investigate(ctx, conversation, request, investigating.Limits)
			if err != nil {
				return err //nolint:wrapcheck // A backend's error says what failed already.
			}

			*sent = true

			found, err := ParseFinding(answer)
			if err != nil {
				a.Menu.Printer.Info("The answer of " + name + ":")
				rows(a.Menu.Printer, answer)

				return err
			}

			a.Menu.Printer.Info("The diagnosis of " + name + ":")
			rows(a.Menu.Printer, found.Diagnosis)

			return RunProposal(ctx, a.Menu, investigating.Runner, name, found.Proposal)
		},
	}
}

// showLimits writes with printer what the agent named agent may do within
// limits, and spending, what it may spend, before the user says whether to
// send the request.
func showLimits(printer ui.Printer, agent string, limits Limits, spending string) {
	printer.Info("What " + agent + " may do while it investigates:")

	read := "read the run directories and their failure reports"
	if len(limits.Directories) > 0 {
		read += ", and the files of " + strings.Join(limits.Directories, ", ")
	}

	printer.Row(ui.KindPlain, read)

	if len(limits.Commands) == 0 {
		printer.Row(ui.KindPlain, "run no command")
	} else {
		printer.Row(ui.KindPlain, "run "+strings.Join(limits.Commands, ", "))
	}

	if len(limits.DeniedCommands) > 0 {
		printer.Row(ui.KindPlain, "not run "+strings.Join(limits.DeniedCommands, ", "))
	}

	printer.Row(ui.KindPlain, spending)

	printer.Row(ui.KindPlain, "anything else it tries is refused, not asked")
}
