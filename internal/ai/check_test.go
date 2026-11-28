// SPDX-License-Identifier: GPL-3.0-or-later

package ai_test

import (
	"os/exec"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/OrbintSoft/emergup/internal/ai"
	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/runner/runnertest"
)

// What claude auth status --json says of a user logged in, and of one who
// is not; the values are made up.
const (
	loggedIn = `{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty",` +
		`"email":"someone@example.org","orgName":"Example"}` + "\n"
	loggedOut = `{"loggedIn":false,"authMethod":"none","apiProvider":"firstParty"}` + "\n"
)

// installed returns a lookPath that finds only programs, and keeps in
// asked the ones it is asked for.
func installed(asked *[]string, programs ...string) func(file string) (string, error) {
	return func(file string) (string, error) {
		*asked = append(*asked, file)

		if slices.Contains(programs, file) {
			return "/usr/bin/" + file, nil
		}

		return "", &exec.Error{Name: file, Err: exec.ErrNotFound}
	}
}

func TestClaudeCodeIsReadyOnceLoggedIn(t *testing.T) {
	t.Parallel()

	var (
		fake  runnertest.Fake
		asked []string
	)

	fake.Script(answered(loggedIn))

	err := ai.CheckClaudeCode(t.Context(), &fake, installed(&asked, program),
		[]string{program, safeMode, "--model", "sonnet"})
	require.NoError(t, err)
	assert.Equal(t, []string{program}, asked, "the program is the first word of the command")

	commands := fake.Commands()
	require.Len(t, commands, 1)
	assert.Equal(t, []string{program, "auth", "status", "--json"}, commands[0].Args,
		"the program alone, without the first arguments of the requests")
	assert.Equal(t, runner.Save, commands[0].Mode, "what it says, the email too, is read: neither shown nor logged")
	assert.False(t, commands[0].Root, "as the invoking user")
	assert.Nil(t, commands[0].Stdin)
}

func TestClaudeCodeIsNotReady(t *testing.T) {
	t.Parallel()

	const cannotTell = "cannot tell whether claude is logged in: "

	tests := []struct {
		name   string
		answer runnertest.Answer
		want   string
	}{
		{
			"logged out",
			runnertest.Answer{Result: runner.Result{ExitCode: 1, Output: []byte(loggedOut)}},
			"claude is not logged in: run claude, and log in",
		},
		{
			"a failure",
			runnertest.Answer{Result: runner.Result{ExitCode: 2}},
			cannotTell + "claude auth status exited with status 2",
		},
		{
			"an answer that is not JSON",
			answered("Logged in.\n"),
			cannotTell + "claude auth status --json does not say",
		},
		{
			"an answer without loggedIn",
			answered(`{"authMethod":"claude.ai"}` + "\n"),
			cannotTell + "claude auth status --json does not say",
		},
		{
			"Claude Code that does not start",
			runnertest.Answer{Result: runner.Result{ExitCode: -1}, Err: errBroken},
			cannotTell + "exec format error",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var (
				fake  runnertest.Fake
				asked []string
			)

			fake.Script(tt.answer)

			err := ai.CheckClaudeCode(t.Context(), &fake, installed(&asked, program), []string{program, safeMode})
			require.EqualError(t, err, tt.want)
		})
	}
}

func TestClaudeCodeIsNotInstalled(t *testing.T) {
	t.Parallel()

	var (
		fake  runnertest.Fake
		asked []string
	)

	err := ai.CheckClaudeCode(t.Context(), &fake, installed(&asked), []string{"/opt/claude/bin/claude", safeMode})
	require.EqualError(t, err, "/opt/claude/bin/claude is not installed: "+
		"install dev-util/claude-code, or name its program in [ai.claude-code] command")
	assert.Equal(t, []string{"/opt/claude/bin/claude"}, asked)
	assert.Empty(t, fake.Commands(), "nothing is run")
}
