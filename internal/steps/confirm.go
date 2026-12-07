// SPDX-License-Identifier: GPL-3.0-or-later

package steps

import (
	"context"
	"errors"

	"github.com/OrbintSoft/emergup/internal/ai"
	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/ui"
)

// abortedRun is the reason of a step at whose question the user stopped
// the run.
const abortedRun = "you aborted the run"

// abortAction names the answer that stops the run at a step's question.
const abortAction = "abort the run"

// removeThem is the answer that removes what a step's question lists, and
// keepThem the one that keeps it.
//
//nolint:gochecknoglobals // Answers that several steps' questions offer.
var (
	removeThem = ui.Action{Key: 'y', Name: "remove them"}
	keepThem   = ui.Action{Key: 's', Name: "keep them"}
)

// confirm asks a step's own question, with goOn as the usual action, skip
// and abort the run, then the AI actions of helps, and reports whether to
// go on; when not, it returns the step's outcome: skipped saying skipped,
// or stopped. After an AI action the question is asked again. Ctrl-C and
// the end of the input stop the run, as the abort does.
func confirm(ctx context.Context, env pipeline.Env, question string, goOn, skip ui.Action,
	skipped string, helps []ai.Help,
) (pipeline.Outcome, bool) {
	abort := ui.Action{Key: 'a', Name: abortAction}

	action, err := ai.Offer(ctx, env.Printer, env.Menu.Ask, question, []ui.Action{goOn, skip, abort}, helps)

	switch {
	case errors.Is(err, ui.ErrAborted), err == nil && action == abort:
		return pipeline.Abort(abortedRun), false
	case err != nil:
		return pipeline.Fail(err.Error()), false
	case action == skip:
		return pipeline.Skip(skipped), false
	}

	return pipeline.Success(), true
}
