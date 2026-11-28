// SPDX-License-Identifier: GPL-3.0-or-later

package cli

import (
	"context"
	"errors"

	"github.com/OrbintSoft/emergup/internal/elevation"
	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/ui"
)

// rootCommands says how the commands that need root run: through program,
// keeping the variables keep, and, with validate, once sudo -v has
// authenticated the user. stop ends the command of emergup, as Ctrl-C
// would, when the user stops it at the question after a failed sudo -v.
type rootCommands struct {
	program  string
	keep     []string
	validate bool
	stop     context.CancelFunc
}

// throughAlone is how the commands that need root run through program
// alone: keeping no variable, and without sudo -v.
func throughAlone(program string) rootCommands {
	return rootCommands{program: program, keep: nil, validate: false, stop: nil}
}

// runner returns the runner of the commands run with next, those that need
// root as r says; menu asks whether to authenticate again after a failed
// sudo -v.
func (r rootCommands) runner(env Env, next runner.Runner, menu ui.Menu) elevation.Runner {
	elevated := elevation.Runner{
		Next: next, Program: r.program, Keep: r.keep, LookupEnv: env.System.LookupEnv,
		Validate: r.validate, Retry: nil,
	}

	if r.validate {
		elevated.Retry = retryAuthentication(menu, r.stop)
	}

	return elevated
}

// retryAuthentication returns the Retry of an elevation.Runner: it says
// that the command of the failure did not run, and asks with menu whether
// to type sudo's password again, which Enter does: the question waits for
// a user who was away when sudo asked. Under --yes it says and asks
// nothing, and does not. Ctrl-C or the end of the input at the question
// call stop.
func retryAuthentication(menu ui.Menu, stop context.CancelFunc) func(context.Context, error) bool {
	again := ui.Action{Key: 'y', Name: "type it again"}
	giveUp := ui.Action{Key: 'n', Name: "give up"}

	return func(ctx context.Context, failure error) bool {
		if menu.Yes {
			return false
		}

		menu.Printer.Failure(failure.Error())

		action, err := menu.Ask(ctx, "Type the sudo password again to go on?", again, giveUp)

		switch {
		case errors.Is(err, ui.ErrAborted), ctx.Err() != nil:
			stop()

			return false
		case err != nil:
			menu.Printer.Failure(err.Error())

			return false
		}

		return action == again
	}
}
