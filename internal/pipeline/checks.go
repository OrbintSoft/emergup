// SPDX-License-Identifier: GPL-3.0-or-later

package pipeline

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/OrbintSoft/emergup/internal/ui"
)

// The questions a check asks when it fails.
const (
	remedyQuestion     = "Run the remedy and check again?"
	checkAgainQuestion = "Check again?"
	abortQuestion      = "Abort the run?"
)

// afterRemedy is what the reason of a check adds when it fails again after
// its remedy, and --yes does not let it ask again.
const afterRemedy = ", after its remedy"

// The keys of the answers to the question of a check.
const (
	remedyKey     = 'y'
	checkAgainKey = 'c'
	goOnKey       = 'g'
	abortKey      = 'a'
)

// offer is what the question of a failed check offers besides going on
// and aborting; the first action offered is the usual one.
type offer int

const (
	// offerNothing offers nothing more: the check has no remedy, or
	// withholds it, and aborting is the usual action.
	offerNothing offer = iota
	// offerRemedy offers to run the remedy and check again.
	offerRemedy
	// offerCheckAgain offers to check again without the remedy, after one
	// that succeeded, then to run it again.
	offerCheckAgain
)

// runCheck runs the check hook, and while it fails asks whether to run its
// remedy and check again, to go on, or to abort the run, recording in
// report how it failed, unless it passed in the end, and returns whether
// the run goes on. After a remedy that succeeded, the usual action checks
// again without it, so that Enter does not start a long remedy a second
// time. A failure for which the remedy is withheld, see remedyWithheld,
// only asks whether to go on or abort. With --yes the remedy runs once: a
// check that fails again fails the run. Aborting fails the run; the end of
// ctx, or of the input, stops it.
func runCheck(ctx context.Context, env Env, hook Hook, extra []string, report *Report) Result {
	remedied, remedyWorked := false, false

	for {
		end, stopped := runHookCommand(ctx, env, hook, extra)
		reason := end.reason

		switch {
		case stopped:
			return RunStopped
		case reason == "":
			return RunFinished
		case remedied && env.Menu.Yes:
			env.Printer.Failure(hookFailure(hook, reason+afterRemedy))
			recordFailure(report, hook, reason+afterRemedy, false)

			return RunFailed
		}

		env.Printer.Failure(hookFailure(hook, reason))

		offered := checkOffer(env, hook, end, remedyWorked)

		key, result, done := askAboutCheck(ctx, env, hook, reason, offered, report)

		switch {
		case done:
			return result
		case key == checkAgainKey:
			continue
		}

		worked, stopped := runRemedy(ctx, env, hook, extra)
		if stopped {
			return RunStopped
		}

		remedied, remedyWorked = true, worked
	}
}

// checkOffer returns what the question of the check hook offers when its
// command ended as end says: its remedy, unless remedyWithheld says why
// not, which it notices, and checking again first when the last remedy
// worked.
func checkOffer(env Env, hook Hook, end hookEnd, worked bool) offer {
	switch why := remedyWithheld(env, hook, end); {
	case len(hook.Remedy) == 0:
		return offerNothing
	case why != "":
		env.Printer.Notice(fmt.Sprintf("the remedy of hook %s %s", hook.Name, why))

		return offerNothing
	case worked:
		return offerCheckAgain
	}

	return offerRemedy
}

// askAboutCheck asks what to do about the check hook, which failed for
// reason, offering what offered says, records in report how it failed
// unless it is to run again, and returns the key of the action chosen,
// whether the run goes on, and whether the check is done with: false when
// it runs again, after its remedy or without it.
func askAboutCheck(
	ctx context.Context, env Env, hook Hook, reason string, offered offer, report *Report,
) (rune, Result, bool) {
	key, result := askCheck(ctx, env, offered)

	switch {
	case result == RunStopped:
		return key, RunStopped, true
	case result == RunFailed, key == abortKey:
		recordFailure(report, hook, reason, false)

		return key, RunFailed, true
	case key == goOnKey:
		recordFailure(report, hook, reason, true)

		return key, RunFinished, true
	}

	return key, RunFinished, false
}

// askCheck asks what to do about a failed check, offering what offered
// says, and returns the key of the action chosen and whether the run goes
// on: RunFinished when it does.
func askCheck(ctx context.Context, env Env, offered offer) (rune, Result) {
	remedy := ui.Action{Key: remedyKey, Name: "run the remedy and check again"}
	checkAgain := ui.Action{Key: checkAgainKey, Name: "check again"}
	goOn := ui.Action{Key: goOnKey, Name: "go on without it"}
	abort := ui.Action{Key: abortKey, Name: "abort the run"}

	question, actions := abortQuestion, []ui.Action{abort, goOn}

	switch offered {
	case offerRemedy:
		question, actions = remedyQuestion, []ui.Action{remedy, goOn, abort}
	case offerCheckAgain:
		question, actions = checkAgainQuestion, []ui.Action{checkAgain, remedy, goOn, abort}
	case offerNothing:
	}

	action, err := env.Menu.Ask(ctx, question, actions...)

	switch {
	case errors.Is(err, ui.ErrAborted), ctx.Err() != nil:
		return action.Key, RunStopped
	case err != nil:
		env.Printer.Failure(err.Error())

		return action.Key, RunFailed
	}

	return action.Key, RunFinished
}

// remedyWithheld says why the check hook does not offer its remedy when its
// command ended as end says, or "" when it offers it: the check did not run,
// as the elevation could not authenticate the user, or it lists the
// statuses its remedy is for, and the failure is not one of them, or its
// remedy runs only when someone answers the questions, and the run answers
// them by itself.
func remedyWithheld(env Env, hook Hook, end hookEnd) string {
	switch {
	case end.unauthenticated:
		return "is not offered: the check did not run"
	case len(hook.RemedyStatus) > 0 && !slices.Contains(hook.RemedyStatus, end.status):
		return "is only for exit status " + statusList(hook.RemedyStatus)
	case hook.RemedyInteractiveOnly && env.Menu.Yes:
		return "runs " + whenAttended
	}

	return ""
}

// statusList writes exit statuses as a phrase: "1", "1 or 2", "1, 2 or 3".
func statusList(statuses []int) string {
	written := make([]string, len(statuses))
	for i, status := range statuses {
		written[i] = strconv.Itoa(status)
	}

	last := len(written) - 1
	if last == 0 {
		return written[0]
	}

	return strings.Join(written[:last], ", ") + " or " + written[last]
}

// runRemedy runs the remedy of hook, saying so and how it failed, if it
// did, and returns whether it succeeded and whether ctx ended while it ran.
// The check runs again whether the remedy succeeded or not.
func runRemedy(ctx context.Context, env Env, hook Hook, extra []string) (bool, bool) {
	env.Printer.Info(fmt.Sprintf("remedy of hook %s (%s)%s: %s",
		hook.Name, hook.place(), asRoot(hook.RemedyRoot), strings.Join(hook.Remedy, " ")))

	end, stopped := runAsHook(ctx, env, hook, hook.Remedy, hook.RemedyRoot, extra)

	switch {
	case stopped:
		return false, true
	case end.reason != "":
		env.Printer.Failure(fmt.Sprintf("the remedy of hook %s failed: %s", hook.Name, end.reason))

		return false, false
	}

	return true, false
}
