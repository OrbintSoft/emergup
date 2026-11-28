// SPDX-License-Identifier: GPL-3.0-or-later

package cli_test

import (
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/OrbintSoft/emergup/internal/config"
	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/ui"
)

// The lines of a sudo -v that fails before a command run as root.
const (
	typeAgain      = "==> Type the sudo password again to go on? [Y/n/?] "
	notAuthentic   = " did not run: sudo could not authenticate you (sudo -v exited with status 1)"
	snapshotFailed = "==> hook snapshot (before the run) failed: " + snapshotProgram + notAuthentic + "\n"
	snapshotLine   = "==> hook snapshot (before the run), as root: " + snapshotProgram + "\n"
	sudoValidates  = "sudo -v"
)

// snapshotProgram is the program of the hook of snapshotHook.
const snapshotProgram = "/usr/local/bin/snapshot"

// snapshotHook is a configuration with a hook run as root before the run.
const snapshotHook = "[hooks.snapshot]\nat = \"before-run\"\ncommand = [\"" + snapshotProgram + "\"]\nelevated = true\n"

// unauthenticated returns a session whose sudo -v fails, with the hook of
// snapshotHook and the configuration more, and a keyboard that answers
// with keys.
func unauthenticated(t *testing.T, more string, keys ...rune) *session {
	t.Helper()

	sess := newSession(t, keys...)
	sess.root = fstest.MapFS{configFile: {Data: []byte(snapshotHook + more)}}
	sess.runner.codes = map[string]int{sudoValidates: 1}

	return sess
}

// ranSnapshot reports whether commands ran the hook of snapshotHook.
func ranSnapshot(commands []runner.Command) bool {
	return slices.ContainsFunc(commands, func(cmd runner.Command) bool {
		return slices.Contains(cmd.Args, snapshotProgram)
	})
}

func TestRunAsksWhetherToAuthenticateAgain(t *testing.T) {
	t.Parallel()

	sess := unauthenticated(t, "", ui.KeyEnter, 'n')

	code, stdout, _ := sess.run(t, commandRun)
	assert.Equal(t, 1, code)

	failure := "==> " + snapshotProgram + notAuthentic + "\n"
	assert.True(t, strings.HasPrefix(stdout, snapshotLine+failure+typeAgain+"type it again\n"+
		failure+typeAgain+"give up\n"+snapshotFailed), stdout)
	assert.Equal(t, []runner.Command{sudoValidate, sudoValidate}, sess.runner.Commands(),
		"sudo -v again after Enter, and the hook never")
}

func TestRunUnderYesDoesNotAuthenticateAgain(t *testing.T) {
	t.Parallel()

	sess := unauthenticated(t, "")
	sess.keys.silent = true

	code, stdout, _ := sess.run(t, commandRun, optionYes)
	assert.Equal(t, 1, code)
	assert.True(t, strings.HasPrefix(stdout, snapshotLine+snapshotFailed), stdout)
	assert.Equal(t, []runner.Command{sudoValidate}, sess.runner.Commands())
}

func TestRunStopsAtTheQuestionAfterAFailedAuthentication(t *testing.T) {
	t.Parallel()

	for name, keys := range stopKeys() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			sess := unauthenticated(t, "", keys...)

			code, stdout, _ := sess.run(t, commandRun)
			assert.Equal(t, 130, code)
			assert.True(t, strings.HasSuffix(stdout, stopped+logLine), stdout)
			assert.NotContains(t, stdout, snapshotFailed, "stopped, not failed")
			assert.False(t, ranSnapshot(sess.runner.Commands()))
		})
	}
}

func TestRunWithoutValidateDoesNotAuthenticateFirst(t *testing.T) {
	t.Parallel()

	sess := unauthenticated(t, "\n[elevation]\nvalidate = false\n")
	sess.keys.silent = true

	code, _, _ := sess.run(t, commandRun, optionYes)
	assert.Equal(t, 0, code)

	commands := sess.runner.Commands()
	require.NotEmpty(t, commands)
	assert.NotContains(t, commands, sudoValidate)
	assert.True(t, ranSnapshot(commands[:1]), "the hook first, through sudo alone")
}

func TestNewsAsksWhetherToAuthenticateAgain(t *testing.T) {
	t.Parallel()

	sess, _ := newNewsSession(t, ui.KeyEnter, 'n')
	sess.runner.codes = map[string]int{sudoValidates: 1}

	code, stdout, _ := sess.run(t, commandNews)
	assert.Equal(t, 1, code)
	assert.Contains(t, stdout, readQuestion+"read them\n==> eselect"+notAuthentic+"\n"+typeAgain+"give up\n")
	assert.Equal(t, []runner.Command{listRepositories, sudoValidate}, sess.runner.Commands())
}

func TestNewsStopsAtTheQuestionAfterAFailedAuthentication(t *testing.T) {
	t.Parallel()

	for name, keys := range stopKeys() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			sess, _ := newNewsSession(t, append([]rune{ui.KeyEnter}, keys...)...)
			sess.runner.codes = map[string]int{sudoValidates: 1}

			code, stdout, _ := sess.run(t, commandNews)
			assert.Equal(t, 130, code)
			assert.Contains(t, stdout, typeAgain)
			assert.Equal(t, 1, strings.Count(stdout, "eselect"+notAuthentic), "stopped, not failed: "+stdout)
		})
	}
}

func TestConfigAIAsksWhetherToAuthenticateAgain(t *testing.T) {
	t.Parallel()

	sess := newAISession(t, 'y', 'n')
	sess.runner.validateCode = 1

	code, stdout, _ := sess.run(t)
	assert.Equal(t, 1, code)
	assert.True(t, strings.HasSuffix(stdout, writeQuestion+"write it\n==> install"+notAuthentic+"\n"+
		typeAgain+"give up\n==> could not write "+aiDropIn+": install"+notAuthentic+"\n"), stdout)
	assert.Equal(t, []runner.Command{authStatus, sudoValidate}, sess.runner.recorded.Commands())
	assert.NotContains(t, sess.root, config.AIDropIn)
	assert.Equal(t, []string{tempFile}, sess.temps.removed, "the temporary file is removed all the same")
}

func TestConfigAIStopsAtTheQuestionAfterAFailedAuthentication(t *testing.T) {
	t.Parallel()

	for name, keys := range stopKeys() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			sess := newAISession(t, append([]rune{'y'}, keys...)...)
			sess.runner.validateCode = 1

			code, stdout, _ := sess.run(t)
			assert.Equal(t, 130, code)
			assert.Contains(t, stdout, typeAgain)
			assert.NotContains(t, stdout, "could not write", "stopped, not failed")
			assert.NotContains(t, sess.root, config.AIDropIn)
			assert.Equal(t, []string{tempFile}, sess.temps.removed)
		})
	}
}

func TestConfigAIWithoutValidateDoesNotAuthenticateFirst(t *testing.T) {
	t.Parallel()

	sess := newAISession(t, 'y')
	sess.root[config.MainFile] = file("[elevation]\nvalidate = false\n")

	code, stdout, _ := sess.run(t)
	assert.Equal(t, 0, code, stdout)
	assert.Equal(t, []runner.Command{authStatus, installDropIn}, sess.runner.recorded.Commands())
}
