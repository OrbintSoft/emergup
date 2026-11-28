// SPDX-License-Identifier: GPL-3.0-or-later

package elevation_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/OrbintSoft/emergup/internal/elevation"
	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/runner/runnertest"
)

// errNoSudo is the error of a sudo that does not start.
var errNoSudo = errors.New("sudo is missing")

// sudoValidate returns the command line with which sudo authenticates the
// invoking user.
func sudoValidate() []string {
	return []string{sudo, "-v"}
}

// failedOnce is the answer of a sudo -v whose authentication failed.
func failedOnce() runnertest.Answer {
	return runnertest.Answer{Result: runner.Result{ExitCode: 1}}
}

// notAuthenticated is the error of a @world update for which sudo -v
// exited with status 1.
const notAuthenticated = "emerge did not run: sudo could not authenticate you (sudo -v exited with status 1)"

// validating returns a Runner through sudo, on fake, that authenticates
// first and asks retry whether to try again.
func validating(fake *runnertest.Fake, retry func(context.Context, error) bool) elevation.Runner {
	return elevation.Runner{Next: fake, Program: sudo, Keep: nil, LookupEnv: environment, Validate: true, Retry: retry}
}

// rootUpdate is a @world update as root.
func rootUpdate() runner.Command {
	return runner.Command{Args: worldUpdate(), Mode: runner.Stream, Root: true}
}

func TestSudoAuthenticatesBeforeEachCommandAsRoot(t *testing.T) {
	t.Parallel()

	var fake runnertest.Fake

	elevated := validating(&fake, nil)
	update := runner.Command{Args: worldUpdate(), Mode: runner.Capture, Root: true, Env: []string{hookIs}}
	query := archQuery()

	for _, cmd := range []runner.Command{update, query, update} {
		_, err := elevated.Run(t.Context(), cmd)
		require.NoError(t, err)
	}

	validate := runner.Command{Args: sudoValidate(), Mode: runner.Stream}
	asRoot := runner.Command{
		Args: append([]string{sudo, "--preserve-env=EMERGUP_HOOK"}, worldUpdate()...), Mode: runner.Capture, Root: true,
		Env: []string{hookIs},
	}
	assert.Equal(t, []runner.Command{validate, asRoot, query, validate, asRoot}, fake.Commands(),
		"sudo -v alone, shown, before each command as root; none before a command as the user")
}

func TestOnlySudoAuthenticatesFirst(t *testing.T) {
	t.Parallel()

	for name, program := range map[string]string{doas: doas, run0: run0, "as root": ""} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var fake runnertest.Fake

			elevated := elevation.Runner{Next: &fake, Program: program, Keep: nil, LookupEnv: environment, Validate: true}
			_, err := elevated.Run(t.Context(), rootUpdate())
			require.NoError(t, err)
			assert.Len(t, fake.Commands(), 1, "the command alone")
		})
	}
}

func TestAFailedAuthenticationRunsNothing(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		answer runnertest.Answer
		why    string
	}{
		{"an exit status", failedOnce(), "(sudo -v exited with status 1)"},
		{"a signal", runnertest.Answer{Result: runner.Result{ExitCode: -1}}, "(sudo -v was ended by a signal)"},
		{"a sudo that does not start", runnertest.Answer{Err: errNoSudo}, "(sudo -v: sudo is missing)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var fake runnertest.Fake

			fake.Script(tt.answer)

			_, err := validating(&fake, nil).Run(t.Context(), rootUpdate())
			require.ErrorIs(t, err, elevation.ErrNotAuthenticated)
			require.EqualError(t, err, "emerge did not run: sudo could not authenticate you "+tt.why)
			assert.Len(t, fake.Commands(), 1, "sudo -v alone: the update does not run")
		})
	}
}

func TestAFailedAuthenticationIsTriedAgainWhenRetrySaysSo(t *testing.T) {
	t.Parallel()

	var fake runnertest.Fake

	fake.Script(failedOnce(), failedOnce())

	var asked []string

	retry := func(_ context.Context, failure error) bool {
		require.ErrorIs(t, failure, elevation.ErrNotAuthenticated)

		asked = append(asked, failure.Error())

		return true
	}

	_, err := validating(&fake, retry).Run(t.Context(), rootUpdate())
	require.NoError(t, err)
	assert.Equal(t, []string{notAuthenticated, notAuthenticated}, asked, "asked after each failure")

	commands := fake.Commands()

	args := make([][]string, 0, len(commands))
	for _, cmd := range commands {
		args = append(args, cmd.Args)
	}

	assert.Equal(t, [][]string{sudoValidate(), sudoValidate(), sudoValidate(), append([]string{sudo}, worldUpdate()...)},
		args, "the update runs once sudo -v succeeds")
}

func TestAFailedAuthenticationThatRetryGivesUp(t *testing.T) {
	t.Parallel()

	var fake runnertest.Fake

	fake.Script(failedOnce())

	asked := 0
	retry := func(context.Context, error) bool {
		asked++

		return false
	}

	_, err := validating(&fake, retry).Run(t.Context(), rootUpdate())
	require.EqualError(t, err, notAuthenticated)
	assert.Equal(t, 1, asked)
	assert.Len(t, fake.Commands(), 1, "sudo -v alone: the update does not run")
}

func TestNoRetryOnceTheContextHasEnded(t *testing.T) {
	t.Parallel()

	var fake runnertest.Fake

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	retry := func(context.Context, error) bool {
		t.Error("asked whether to try again")

		return false
	}

	_, err := validating(&fake, retry).Run(ctx, rootUpdate())
	require.ErrorIs(t, err, context.Canceled)
	require.ErrorIs(t, err, elevation.ErrNotAuthenticated)
	assert.Len(t, fake.Commands(), 1, "sudo -v alone: the update does not run")
}
