// SPDX-License-Identifier: GPL-3.0-or-later

package ai

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/runner/runnertest"
)

// The state directory of the tests of run_command, where its commands run,
// and words of their commands.
const (
	commandDir = "/home/user/.local/state/emergup"
	emerge     = "emerge"
	info       = "--info"
	pretend    = "--pretend"
	syncOption = "--sync"
	gcc        = "gcc"
	infoLine   = "emerge --info"
	qlistAny   = "qlist *"
)

// errCannotStart is the error of a command that cannot start.
var errCannotStart = errors.New(`running emerge: exec: "emerge": executable file not found in $PATH`)

// emergeInfo returns the command emerge --info.
func emergeInfo() []string {
	return []string{emerge, info}
}

// newCommandTesting returns the tool that runs commands of the tests, with
// the fake runner it runs them with, which answers with answers.
func newCommandTesting(answers ...runnertest.Answer) (commandTool, *runnertest.Fake) {
	fake := &runnertest.Fake{}
	fake.Script(answers...)

	return newCommandTool(fake, commandDir, Limits{
		Commands:       []string{infoLine, "emerge --pretend *", qlistAny, "ps *", "emerge *", "*"},
		DeniedCommands: []string{"ps", "hostname", "emerge --sync"},
	}), fake
}

// output is the answer of a command that writes text and ends with code.
func output(text string, code int) runnertest.Answer {
	return runnertest.Answer{Result: runner.Result{ExitCode: code, Output: []byte(text)}}
}

func TestRunCommandRunsAnAllowedCommandQuietly(t *testing.T) {
	t.Parallel()

	tool, fake := newCommandTesting(output("Portage 3.0\n", 0))

	got, err := tool.runCommand(t.Context(), commandInput{Command: emergeInfo()})
	require.NoError(t, err)
	assert.Equal(t, "Portage 3.0\nExit status 0.", got)

	commands := fake.Commands()
	require.Len(t, commands, 1)
	assert.Equal(t, emergeInfo(), commands[0].Args, "as it was given, without a shell")
	assert.Equal(t, runner.Quiet, commands[0].Mode, "nothing shown, both streams read")
	assert.False(t, commands[0].Root, "never elevated")
	assert.Equal(t, commandDir, commands[0].Dir, "in the state directory")
	assert.Nil(t, commands[0].Stdin, "with nothing to read")
	assert.Empty(t, commands[0].Env)
}

func TestRunCommandRunsOnlyTheCommandsItMay(t *testing.T) {
	t.Parallel()

	allowed := [][]string{
		emergeInfo(),
		{emerge, pretend},
		{emerge, pretend, "--verbose", gcc},
		{"qlist"},
		{"qlist", "-I", gcc},
		{emerge, info, gcc},
	}
	for _, argv := range allowed {
		tool, fake := newCommandTesting()

		_, err := tool.runCommand(t.Context(), commandInput{Command: argv})
		require.NoError(t, err, argv)
		assert.Len(t, fake.Commands(), 1, argv)
	}

	tool, fake := newCommandTesting()
	tool.allowed = []string{infoLine, "emerge --pretend *", qlistAny, "*"}

	refused := [][]string{
		{emerge, info, gcc},
		{emerge},
		{"/usr/bin/emerge", info},
		{infoLine},
		{"sh", "-c", infoLine},
		{"qlis"},
	}
	for _, argv := range refused {
		_, err := tool.runCommand(t.Context(), commandInput{Command: argv})
		require.ErrorIs(t, err, errRefused, argv)
		require.ErrorContains(t, err, "is none of the commands this investigation may run: emerge --info, "+
			"emerge --pretend *, qlist *, *", argv)
	}

	assert.Empty(t, fake.Commands(), "nothing refused runs")
}

func TestRunCommandNeverRunsADeniedCommand(t *testing.T) {
	t.Parallel()

	tool, fake := newCommandTesting()

	for _, argv := range [][]string{
		{"ps"}, {"ps", "aux"}, {"/bin/ps", "aux"}, {"hostname"}, {emerge, syncOption}, {emerge, syncOption, "--quiet"},
	} {
		_, err := tool.runCommand(t.Context(), commandInput{Command: argv})
		require.ErrorIs(t, err, errRefused, argv)
		require.ErrorContains(t, err, "is among the commands this investigation never runs: ps, hostname, emerge --sync",
			argv)
	}

	assert.Empty(t, fake.Commands(), "even when commands allows them")

	_, err := tool.runCommand(t.Context(), commandInput{Command: []string{emerge, pretend, syncOption}})
	require.NoError(t, err, "a denied command is its words, then any arguments")
}

func TestRunCommandNeedsAProgram(t *testing.T) {
	t.Parallel()

	tool, fake := newCommandTesting()

	for _, argv := range [][]string{nil, {""}, {"", info}} {
		_, err := tool.runCommand(t.Context(), commandInput{Command: argv})
		require.ErrorIs(t, err, errNoCommand, argv)
		require.NotErrorIs(t, err, errRefused, argv)
	}

	assert.Empty(t, fake.Commands())
}

func TestRunCommandSaysHowTheCommandEnded(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		answer runnertest.Answer
		want   string
	}{
		{"a failure", output("not found\n", 2), "not found\nExit status 2."},
		{"a signal", output("", -1), "No output. Ended by a signal."},
		{"no output", output("", 0), "No output. Exit status 0."},
		{"no newline at the end", output("a", 0), "a\nExit status 0."},
		{"no UTF-8", output("a\xff\n", 0), "a\uFFFD\nExit status 0."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			tool, _ := newCommandTesting(tt.answer)

			got, err := tool.runCommand(t.Context(), commandInput{Command: emergeInfo()})
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestRunCommandReturnsTheEndOfTheOutput(t *testing.T) {
	t.Parallel()

	tool, _ := newCommandTesting(output("line1\nline2\nline3\n", 0))
	tool.keep = 10

	got, err := tool.runCommand(t.Context(), commandInput{Command: emergeInfo()})
	require.NoError(t, err)
	assert.Equal(t, "[The first 12 bytes of the output are left out.]\nline3\nExit status 0.", got, "whole lines")
}

func TestTheTailOfTheOutputKeepsTheLastBytes(t *testing.T) {
	t.Parallel()

	tail := &outputTail{keep: 10, data: nil, dropped: 0}

	for range 100 {
		n, err := io.WriteString(tail, "abc\n")
		require.NoError(t, err)
		assert.Equal(t, 4, n)
	}

	assert.LessOrEqual(t, cap(tail.data), 64, "it keeps no more than it may return, and what comes")
	assert.Equal(t, "[The first 392 bytes of the output are left out.]\n"+strings.Repeat("abc\n", 2), tail.text())

	long := &outputTail{keep: 4, data: nil, dropped: 0}
	_, _ = io.WriteString(long, "abcdefgh")
	assert.Equal(t, "[The first 4 bytes of the output are left out.]\nefgh\n", long.text(), "a line too long, cut")

	last := &outputTail{keep: 4, data: nil, dropped: 0}
	_, _ = io.WriteString(last, "abcdefg\n")
	assert.Equal(t, "[The first 4 bytes of the output are left out.]\nefg\n", last.text(), "the end of the last line")
}

// slowRunner is a runner whose command writes "partial\n", then runs until
// its context ends; it keeps the deadline it was given.
type slowRunner struct {
	deadline time.Time
}

func (s *slowRunner) Run(ctx context.Context, cmd runner.Command) (runner.Result, error) {
	s.deadline, _ = ctx.Deadline()
	_, _ = io.WriteString(cmd.Into, "partial\n")

	<-ctx.Done()

	return runner.Result{ExitCode: -1, Output: nil, Duration: 0}, fmt.Errorf("running %s: %w", cmd.Args[0], ctx.Err())
}

func TestRunCommandStopsACommandThatRunsTooLong(t *testing.T) {
	t.Parallel()

	tool, _ := newCommandTesting()
	assert.Equal(t, 2*time.Minute, tool.timeout, "two minutes at most")

	slow := &slowRunner{deadline: time.Time{}}
	tool.run, tool.timeout = slow, 10*time.Millisecond
	start := time.Now()

	got, err := tool.runCommand(t.Context(), commandInput{Command: emergeInfo()})
	require.NoError(t, err)
	assert.Equal(t, "partial\nStopped after 10ms, the most a command may run.", got)
	assert.WithinDuration(t, start.Add(10*time.Millisecond), slow.deadline, time.Second)
}

func TestRunCommandStopsWithTheRun(t *testing.T) {
	t.Parallel()

	tool, _ := newCommandTesting()
	tool.run = &slowRunner{deadline: time.Time{}}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := tool.runCommand(ctx, commandInput{Command: emergeInfo()})
	require.ErrorIs(t, err, context.Canceled)

	ended, stop := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer stop()

	_, err = tool.runCommand(ended, commandInput{Command: emergeInfo()})
	require.ErrorIs(t, err, context.DeadlineExceeded, "the run's own end, not the command's")
}

func TestRunCommandSaysACommandThatCannotStart(t *testing.T) {
	t.Parallel()

	tool, _ := newCommandTesting(runnertest.Answer{Result: runner.Result{ExitCode: 0}, Err: errCannotStart})

	_, err := tool.runCommand(t.Context(), commandInput{Command: emergeInfo()})
	require.ErrorIs(t, err, errCannotStart)
	require.NotErrorIs(t, err, errRefused)
}
