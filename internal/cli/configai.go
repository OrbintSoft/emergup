// SPDX-License-Identifier: GPL-3.0-or-later

package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strings"

	"github.com/OrbintSoft/emergup/internal/ai"
	"github.com/OrbintSoft/emergup/internal/config"
	"github.com/OrbintSoft/emergup/internal/elevation"
	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/ui"
)

// aiDropIn is the drop-in of `config ai`, as the user knows it.
const aiDropIn = "/" + config.AIDropIn

// Why `config ai` writes nothing.
var (
	errAIOffAsRoot = errors.New("AI assistance is off in a run as root")
	errExists      = errors.New("exists already")
	errNotWritten  = errors.New("could not write")
)

// configAI runs `config ai`: it turns AI assistance on with Claude Code by
// writing config.AIDropIn as root, once the user confirms. A backend set in
// a file is left as it is.
func configAI(ctx context.Context, env Env, prog string) int {
	// The user can stop it at the question after a failed sudo -v, below
	// the write.
	ctx, stop := context.WithCancel(ctx)
	defer stop()

	cfg, origins, err := config.Inspect(ctx, env.Root)
	if err != nil {
		return reportProblems(env.Stderr, err)
	}

	printer := ui.Printer{Out: env.Stdout, Colors: cfg.Colors, Color: env.Color, Log: nil}

	if file := origins.Of(config.AIBackendKey); file != "" {
		printer.Info(fmt.Sprintf("The AI backend is %s, set in %s: nothing changed.", cfg.AI.Backend, file))

		return exitOK
	}

	program, err := aiDropInElevation(ctx, env, prog, cfg)
	if err != nil {
		printer.Failure(err.Error())

		return exitProblem
	}

	if status, write := askToWriteAIDropIn(ctx, env, printer, cfg.AI.ClaudeCode.Command[0]); !write {
		return status
	}

	root := rootCommands{program: program, keep: nil, validate: cfg.Elevation.Validate, stop: stop}

	if err := installAIDropIn(ctx, env, printer, root); err != nil {
		if ctx.Err() != nil {
			return exitStopped
		}

		printer.Failure(err.Error())

		return exitProblem
	}

	cfg, origins, err = config.Inspect(ctx, env.Root)
	if err != nil {
		return reportProblems(env.Stderr, err)
	}

	printer.Success(fmt.Sprintf("AI assistance is on: the backend is %s, set in %s.",
		cfg.AI.Backend, origins.Of(config.AIBackendKey)))

	return exitOK
}

// claudeCodeToTurnOn returns the name of Claude Code's program, and
// reports whether `config check` mentions `config ai`: the program is
// installed, no file sets the backend, and emergup is not root. It runs no
// command.
func claudeCodeToTurnOn(env Env, cfg config.Config, origins config.Origins) (string, bool) {
	if origins.Of(config.AIBackendKey) != "" || elevation.IsRoot(env.System) {
		return "", false
	}

	program := cfg.AI.ClaudeCode.Command[0]
	if _, err := env.System.LookPath(program); err != nil {
		return "", false
	}

	return path.Base(program), true
}

// aiDropInElevation returns the program that writes the drop-in as root,
// once it has checked that it can: emergup is not root, which has no AI,
// the drop-in does not exist, Claude Code is ready for the invoking user,
// and an elevation tool is installed. Otherwise the error says why.
func aiDropInElevation(ctx context.Context, env Env, prog string, cfg config.Config) (string, error) {
	if elevation.IsRoot(env.System) {
		return "", fmt.Errorf("%w: run %s config ai as the user who will use it", errAIOffAsRoot, prog)
	}

	switch _, err := fs.Stat(env.Root, config.AIDropIn); {
	case err == nil:
		return "", fmt.Errorf("%s %w: nothing changed", aiDropIn, errExists)
	case !errors.Is(err, fs.ErrNotExist):
		return "", fmt.Errorf("cannot tell whether %s exists: %w", aiDropIn, err)
	}

	err := ai.CheckClaudeCode(ctx, env.NewRunner(nil), env.System.LookPath, cfg.AI.ClaudeCode.Command)
	if err != nil {
		return "", err //nolint:wrapcheck // It says what is missing, and how to fix it.
	}

	program, err := elevation.Resolve(cfg.Elevation.Method, env.System)
	if err != nil {
		return "", fmt.Errorf("writing %s needs root: %w", aiDropIn, err)
	}

	return program, nil
}

// askToWriteAIDropIn shows the drop-in and asks whether to write it; when
// not, it returns how `config ai` ends. program is Claude Code's.
func askToWriteAIDropIn(ctx context.Context, env Env, printer ui.Printer, program string) (int, bool) {
	printer.Info(path.Base(program) + " is installed and logged in.")
	printer.Info("The drop-in to write, " + aiDropIn + ":")

	for line := range strings.Lines(config.AIDropInText) {
		printer.Row(ui.KindPlain, strings.TrimSuffix(line, "\n"))
	}

	write := ui.Action{Key: 'y', Name: "write it"}
	nothing := ui.Action{Key: 'n', Name: "write nothing"}

	action, err := ui.Menu{Printer: printer, Keyboard: env.Keyboard, Yes: false}.Ask(ctx, "Write it?", write, nothing)

	switch {
	case errors.Is(err, ui.ErrAborted), ctx.Err() != nil:
		return exitStopped, false
	case err != nil:
		printer.Failure(err.Error())

		return exitProblem, false
	case action == nothing:
		printer.Skip("you chose to write nothing")

		return exitOK, false
	}

	return exitOK, true
}

// installAIDropIn writes the drop-in as root, as root says: install copies
// it from a temporary file of the invoking user's, root's and readable by
// every user, and makes the directory when it is missing. The temporary
// file is removed after.
func installAIDropIn(ctx context.Context, env Env, printer ui.Printer, root rootCommands) error {
	temp, err := env.Temp.Write(config.AIDropInText)
	if err != nil {
		return fmt.Errorf("%w %s: %w", errNotWritten, aiDropIn, err)
	}

	defer func() {
		if err := env.Temp.Remove(temp); err != nil {
			printer.Notice("could not remove the temporary file: " + err.Error())
		}
	}()

	elevated := root.runner(env, env.NewRunner(nil), ui.Menu{Printer: printer, Keyboard: env.Keyboard, Yes: false})

	result, err := elevated.Run(ctx, runner.Command{
		Args: []string{"install", "-D", "-m", "0644", temp, aiDropIn}, Mode: runner.Stream, Root: true,
		Env: nil, Watch: nil, Into: nil, Stdin: nil, Dir: "",
	})

	switch {
	case err != nil:
		return fmt.Errorf("%w %s: %w", errNotWritten, aiDropIn, err)
	case result.ExitCode != 0:
		return fmt.Errorf("%w %s: install exited with status %d", errNotWritten, aiDropIn, result.ExitCode)
	}

	return nil
}
