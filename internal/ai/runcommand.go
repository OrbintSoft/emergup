// SPDX-License-Identifier: GPL-3.0-or-later

package ai

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/OrbintSoft/emergup/internal/runner"
)

// commandTime is the longest a command of an investigation runs before it
// is asked to stop.
const commandTime = 2 * time.Minute

// errNoCommand is the error of a use of run_command without a program.
var errNoCommand = errors.New("no command: give the program, then each of its arguments")

// commandTool is the tool of an investigation through the API that runs
// commands with run, as the invoking user, in dir, without a shell, for
// at most timeout each: only those allowed allows and denied does not, as
// Limits says; it returns the last keep bytes of a command's output.
type commandTool struct {
	run     runner.Runner
	dir     string
	allowed []string
	denied  []string
	timeout time.Duration
	keep    int
}

// newCommandTool returns the tool that runs, with run, in dir, the commands
// limits allows.
func newCommandTool(run runner.Runner, dir string, limits Limits) commandTool {
	return commandTool{
		run: run, dir: dir, allowed: limits.Commands, denied: limits.DeniedCommands, timeout: commandTime,
		keep: defaultResultBytes,
	}
}

// commandInput is what run_command is given: the program, then each of
// its arguments.
type commandInput struct {
	Command []string `json:"command"`
}

// runCommand runs input's command, once it may, and returns the end of
// what it wrote, both streams in the order they came, and how it ended.
func (c commandTool) runCommand(ctx context.Context, input commandInput) (string, error) {
	argv := input.Command
	if len(argv) == 0 || argv[0] == "" {
		return "", errNoCommand
	}

	if err := c.check(argv); err != nil {
		return "", err
	}

	limited, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	output := &outputTail{keep: c.keep, data: nil, dropped: 0}

	result, err := c.run.Run(limited, runner.Command{
		Args: argv, Mode: runner.Quiet, Root: false, Env: nil, Watch: nil, Into: output, Stdin: nil, Dir: c.dir,
	})

	switch {
	case err != nil && ctx.Err() != nil:
		return "", ctx.Err() //nolint:wrapcheck // The run's own error.
	case err != nil && errors.Is(err, context.DeadlineExceeded):
		return output.text() + fmt.Sprintf("Stopped after %s, the most a command may run.", c.timeout), nil
	case err != nil:
		return "", err //nolint:wrapcheck // The runner's error names the command.
	case result.ExitCode < 0:
		return output.text() + "Ended by a signal.", nil
	}

	return output.text() + fmt.Sprintf("Exit status %d.", result.ExitCode), nil
}

// check returns the error of argv, a command the investigation may not
// run: one that a denied command denies, or that no allowed one allows.
func (c commandTool) check(argv []string) error {
	shown := runner.CommandLine(argv)

	if slices.ContainsFunc(c.denied, func(entry string) bool { return deniedBy(entry, argv) }) {
		return fmt.Errorf("%w: %s is among the commands this investigation never runs: %s", errRefused, shown,
			strings.Join(c.denied, ", "))
	}

	if !slices.ContainsFunc(c.allowed, func(entry string) bool { return allowedBy(entry, argv) }) {
		return fmt.Errorf("%w: %s is none of the commands this investigation may run: %s", errRefused, shown,
			strings.Join(c.allowed, ", "))
	}

	return nil
}

// allowedBy reports whether entry, a command an investigation may run,
// allows argv: its words exactly, or, when it ends with " *", the words
// before it, then any arguments.
func allowedBy(entry string, argv []string) bool {
	words, anyArguments := entryWords(entry)
	if len(words) == 0 {
		return false
	}

	if anyArguments {
		return len(argv) >= len(words) && slices.Equal(argv[:len(words)], words)
	}

	return slices.Equal(argv, words)
}

// deniedBy reports whether entry, a command an investigation never runs,
// denies argv: its program, by its base name wherever it is, and its other
// words, then any arguments.
func deniedBy(entry string, argv []string) bool {
	words, _ := entryWords(entry)
	if len(words) == 0 || len(argv) < len(words) {
		return false
	}

	return filepath.Base(argv[0]) == filepath.Base(words[0]) && slices.Equal(argv[1:len(words)], words[1:])
}

// entryWords returns the words of entry, a command of [ai.investigation],
// but its last " *", and whether it had one.
func entryWords(entry string) ([]string, bool) {
	words := strings.Fields(entry)
	if len(words) > 0 && words[len(words)-1] == "*" {
		return words[:len(words)-1], true
	}

	return words, false
}

// outputTail keeps the last keep bytes written to it, and how many came
// before them.
type outputTail struct {
	keep    int
	data    []byte
	dropped int64
}

// Write implements io.Writer: it keeps no more than twice keep bytes, and
// what one write brings.
func (o *outputTail) Write(data []byte) (int, error) {
	o.data = append(o.data, data...)

	if extra := len(o.data) - o.keep; extra > o.keep {
		o.dropped += int64(extra)
		o.data = o.data[:copy(o.data, o.data[extra:])]
	}

	return len(data), nil
}

// text returns the output kept, from the start of a line when some came
// before it, saying how much; "No output. " when there was none.
func (o *outputTail) text() string {
	data, dropped := o.data, o.dropped
	if extra := len(data) - o.keep; extra > 0 {
		data, dropped = data[extra:], dropped+int64(extra)
	}

	if len(data) == 0 && dropped == 0 {
		return "No output. "
	}

	said := ""

	if dropped > 0 {
		if newline := bytes.IndexByte(data, '\n'); newline >= 0 && newline < len(data)-1 {
			data, dropped = data[newline+1:], dropped+int64(newline+1)
		}

		said = fmt.Sprintf("[The first %d bytes of the output are left out.]\n", dropped)
	}

	text := strings.ToValidUTF8(string(data), "\uFFFD")
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}

	return said + text
}
