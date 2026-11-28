// SPDX-License-Identifier: GPL-3.0-or-later

package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/OrbintSoft/emergup/internal/runner"
)

// Why Claude Code is not ready for the invoking user.
var (
	errNotInstalled = errors.New("is not installed")
	errNotLoggedIn  = errors.New("is not logged in")
	errCannotTell   = errors.New("cannot tell whether")
	errDoesNotSay   = errors.New("does not say")
)

// authStatus is what claude auth status --json says that the check reads;
// the rest, such as the user's email, is left aside.
type authStatus struct {
	LoggedIn *bool `json:"loggedIn"`
}

// CheckClaudeCode reports whether Claude Code is ready for the invoking
// user: its program, the first word of command, installed as lookPath
// finds it, and logged in, as its auth status says. When it is not, the
// error says what is missing and how to fix it.
func CheckClaudeCode(ctx context.Context, run runner.Runner, lookPath func(file string) (string, error),
	command []string,
) error {
	program := command[0]

	if _, err := lookPath(program); err != nil {
		return fmt.Errorf("%s %w: install dev-util/claude-code, or name its program in [ai.claude-code] command",
			program, errNotInstalled)
	}

	var answer bytes.Buffer

	result, err := run.Run(ctx, runner.Command{
		Args: []string{program, "auth", "status", "--json"}, Mode: runner.Save, Root: false, Env: nil, Watch: nil,
		Into: &answer, Stdin: nil, Dir: "",
	})
	if err != nil {
		return fmt.Errorf("%w %s is logged in: %w", errCannotTell, program, err)
	}

	var status authStatus

	switch {
	case json.Unmarshal(answer.Bytes(), &status) == nil && status.LoggedIn != nil:
		if !*status.LoggedIn {
			return fmt.Errorf("%s %w: run %s, and log in", program, errNotLoggedIn, program)
		}

		return nil
	case result.ExitCode != 0:
		return fmt.Errorf("%w %s is logged in: %w", errCannotTell, program,
			exitedError{command: program + " auth status", code: result.ExitCode})
	default:
		return fmt.Errorf("%w %s is logged in: %s auth status --json %w", errCannotTell, program, program, errDoesNotSay)
	}
}
