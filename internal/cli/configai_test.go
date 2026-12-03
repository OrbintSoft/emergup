// SPDX-License-Identifier: GPL-3.0-or-later

package cli_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/OrbintSoft/emergup/internal/cli"
	"github.com/OrbintSoft/emergup/internal/config"
	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/runner/runnertest"
	"github.com/OrbintSoft/emergup/internal/ui"
)

// What `emergup config ai` shows and runs, on the system of newAISession.
const (
	subcommandAI = "ai"
	otherClaude  = "/opt/claude/bin/claude-dev"
	aiDropIn     = "/etc/emergup/config.d/50-ai.toml"
	tempFile     = "/tmp/emergup-1"
	// installProgram puts a file in place, as root.
	installProgram = "install"
	writeQuestion  = "==> Write it? [Y/n/?] "
	ready          = "==> claude is installed and logged in.\n" +
		"==> The drop-in to write, " + aiDropIn + ":\n"
	loggedIn  = `{"loggedIn":true,"authMethod":"claude.ai","email":"someone@example.org"}` + "\n"
	loggedOut = `{"loggedIn":false,"authMethod":"none"}` + "\n"
	aiIsOn    = "==> AI assistance is on: the backend is claude-code, set in " + aiDropIn + ".\n"
)

// errNoSpace is the error of temporary files that cannot be written.
var errNoSpace = errors.New("no space left on device")

// authStatus is the command that asks whether the user is logged in.
//
//nolint:gochecknoglobals // The query several tests expect.
var authStatus = runner.Command{Args: []string{claudeCode, "auth", "status", "--json"}, Mode: runner.Save}

// installDropIn is the command that puts the drop-in in place, through
// sudo.
//
//nolint:gochecknoglobals // The command several tests expect.
var installDropIn = runner.Command{
	Args: []string{sudo, installProgram, "-D", "-m", "0644", tempFile, aiDropIn}, Mode: runner.Stream, Root: true,
}

// temps is a fake cli.TempFiles, which keeps the files in memory; with err
// set it cannot write them.
type temps struct {
	err     error
	files   map[string]string
	removed []string
}

func (t *temps) Write(content string) (string, error) {
	if t.err != nil {
		return "", t.err
	}

	t.files[tempFile] = content

	return tempFile, nil
}

func (t *temps) Remove(path string) error {
	t.removed = append(t.removed, path)
	delete(t.files, path)

	return nil
}

// claudeSystem is a runner.Runner for a system with Claude Code: claude auth
// status --json writes status and exits with statusCode; sudo -v exits
// with validateCode; install copies the temporary file it is given into
// root, unless it exits with installCode. It records every command.
type claudeSystem struct {
	recorded     runnertest.Fake
	status       string
	statusCode   int
	validateCode int
	installCode  int
	root         fstest.MapFS
	temps        *temps
}

func (w *claudeSystem) Run(ctx context.Context, cmd runner.Command) (runner.Result, error) {
	recorded := cmd
	recorded.Into = nil

	if _, err := w.recorded.Run(ctx, recorded); err != nil {
		return runner.Result{}, err //nolint:wrapcheck // The fake's own error.
	}

	switch {
	case slices.Equal(cmd.Args, sudoValidate.Args):
		return runner.Result{ExitCode: w.validateCode}, nil
	case slices.Contains(cmd.Args, "auth"):
		_, _ = io.WriteString(cmd.Into, w.status)

		return runner.Result{ExitCode: w.statusCode}, nil
	case slices.Contains(cmd.Args, installProgram) && w.installCode == 0:
		from, to := cmd.Args[len(cmd.Args)-2], cmd.Args[len(cmd.Args)-1]
		w.root[strings.TrimPrefix(to, "/")] = &fstest.MapFile{Data: []byte(w.temps.files[from])}
	}

	return runner.Result{ExitCode: w.installCode}, nil
}

// aiSession is a system for `emergup config ai`: an ordinary user with
// sudo and Claude Code, logged in, no configuration file, and a keyboard
// that answers with keys.
type aiSession struct {
	root   fstest.MapFS
	keys   keys
	system system
	runner claudeSystem
	temps  temps
}

func newAISession(t *testing.T, keys ...rune) *aiSession {
	t.Helper()

	sess := &aiSession{
		root:   fstest.MapFS{},
		system: system{programs: []string{sudo, claudeCode}, euid: userID},
		temps:  temps{files: map[string]string{}},
	}
	sess.keys.t, sess.keys.keys = t, keys
	sess.runner.status, sess.runner.root, sess.runner.temps = loggedIn, sess.root, &sess.temps

	return sess
}

// run runs emergup config ai with args, and returns the exit status and
// what was written to stdout and stderr.
func (s *aiSession) run(t *testing.T, args ...string) (int, string, string) {
	t.Helper()

	var stdout, stderr bytes.Buffer

	env := cli.Env{
		Stdout:    &stdout,
		Stderr:    &stderr,
		Root:      s.root,
		Keyboard:  &s.keys,
		NewRunner: func(io.Writer) runner.Runner { return &s.runner },
		System:    s.system,
		Temp:      &s.temps,
	}
	code := cli.Main(t.Context(), env, "emergup", append([]string{cmdConfig, subcommandAI}, args...))

	return code, stdout.String(), stderr.String()
}

// claudeCommandFile is a main configuration file whose Claude Code is
// program, with first arguments of its own.
func claudeCommandFile(program string) *fstest.MapFile {
	return file("[ai.claude-code]\ncommand = [\"" + program + "\", \"--model\", \"sonnet\"]\n")
}

// shownDropIn is the drop-in as `config ai` shows it.
func shownDropIn() string {
	var shown strings.Builder

	for line := range strings.Lines(config.AIDropInText) {
		shown.WriteString("    " + line)
	}

	return shown.String()
}

func TestConfigAIWritesTheDropInThroughTheElevation(t *testing.T) {
	t.Parallel()

	sess := newAISession(t, ui.KeyEnter)

	code, stdout, stderr := sess.run(t)
	assert.Equal(t, 0, code, stdout)
	assert.Empty(t, stderr)
	assert.Equal(t, ready+shownDropIn()+writeQuestion+"write it\n"+aiIsOn, stdout)
	assert.Equal(t, []runner.Command{authStatus, sudoValidate, installDropIn}, sess.runner.recorded.Commands(),
		"Claude Code asked as the user, the file put in place as root once sudo -v has authenticated the user")
	assert.Equal(t, config.AIDropInText, string(sess.root[config.AIDropIn].Data))
	assert.Equal(t, []string{tempFile}, sess.temps.removed, "the temporary file is removed")
}

func TestConfigAIWritesNothingWhenTheUserSaysNo(t *testing.T) {
	t.Parallel()

	sess := newAISession(t, 'n')

	code, stdout, _ := sess.run(t)
	assert.Equal(t, 0, code)
	assert.Equal(t, ready+shownDropIn()+writeQuestion+"write nothing\n==> you chose to write nothing\n", stdout)
	assert.Equal(t, []runner.Command{authStatus}, sess.runner.recorded.Commands())
	assert.Empty(t, sess.temps.files)
}

func TestConfigAIExitsWith130WhenItIsStopped(t *testing.T) {
	t.Parallel()

	for name, keys := range stopKeys() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			sess := newAISession(t, keys...)

			code, stdout, _ := sess.run(t)
			assert.Equal(t, 130, code)
			assert.Equal(t, ready+shownDropIn()+writeQuestion+"\n", stdout)
			assert.Equal(t, []runner.Command{authStatus}, sess.runner.recorded.Commands())
		})
	}
}

func TestConfigAISaysWhereTheBackendIsSet(t *testing.T) {
	t.Parallel()

	for _, backend := range []string{"none", "claude-code"} {
		sess := newAISession(t)
		sess.keys.silent = true
		sess.root[dropIn("10-ai.toml")] = file("[ai]\nbackend = \"" + backend + "\"\n")

		code, stdout, stderr := sess.run(t)
		assert.Equal(t, 0, code, backend)
		assert.Empty(t, stderr, backend)
		assert.Equal(t, "==> The AI backend is "+backend+", set in /etc/emergup/config.d/10-ai.toml: "+
			"nothing changed.\n", stdout, backend)
		assert.Empty(t, sess.runner.recorded.Commands(), "nothing asked of Claude Code")
	}
}

func TestConfigAIStopsWhenClaudeCodeIsNotReady(t *testing.T) {
	t.Parallel()

	t.Run("not installed", func(t *testing.T) {
		t.Parallel()

		sess := newAISession(t)
		sess.keys.silent = true
		sess.system.programs = []string{sudo}

		code, stdout, _ := sess.run(t)
		assert.Equal(t, 1, code)
		assert.Equal(t, "==> claude is not installed: install dev-util/claude-code, "+
			"or name its program in [ai.claude-code] command\n", stdout)
		assert.Empty(t, sess.runner.recorded.Commands())
	})

	t.Run("not logged in", func(t *testing.T) {
		t.Parallel()

		sess := newAISession(t)
		sess.keys.silent = true
		sess.runner.status, sess.runner.statusCode = loggedOut, 1

		code, stdout, _ := sess.run(t)
		assert.Equal(t, 1, code)
		assert.Equal(t, "==> claude is not logged in: run claude, and log in\n", stdout)
		assert.Equal(t, []runner.Command{authStatus}, sess.runner.recorded.Commands())
	})
}

func TestConfigAIAsksClaudeCodeByItsConfiguredProgram(t *testing.T) {
	t.Parallel()

	sess := newAISession(t, 'n')
	sess.system.programs = []string{sudo, otherClaude}
	sess.root[config.MainFile] = claudeCommandFile(otherClaude)

	code, stdout, _ := sess.run(t)
	assert.Equal(t, 0, code, stdout)
	assert.Contains(t, stdout, "==> claude-dev is installed and logged in.\n")

	commands := sess.runner.recorded.Commands()
	require.NotEmpty(t, commands)
	assert.Equal(t, []string{otherClaude, "auth", "status", "--json"}, commands[0].Args,
		"the program alone, without the first arguments of the requests")
}

func TestConfigAINeverReplacesTheDropIn(t *testing.T) {
	t.Parallel()

	sess := newAISession(t)
	sess.keys.silent = true
	sess.root[config.AIDropIn] = file("# kept by the administrator\n")

	code, stdout, _ := sess.run(t)
	assert.Equal(t, 1, code)
	assert.Equal(t, "==> "+aiDropIn+" exists already: nothing changed\n", stdout)
	assert.Empty(t, sess.runner.recorded.Commands())
	assert.Equal(t, "# kept by the administrator\n", string(sess.root[config.AIDropIn].Data))
}

func TestConfigAIReportsAnInvalidConfiguration(t *testing.T) {
	t.Parallel()

	sess := newAISession(t)
	sess.keys.silent = true
	sess.root[config.MainFile] = file(invalidSyncKey)

	code, stdout, stderr := sess.run(t)
	assert.Equal(t, 1, code)
	assert.Empty(t, stdout)
	assert.Contains(t, stderr, "1 problem in the configuration.\n")
	assert.Empty(t, sess.runner.recorded.Commands())
}

func TestConfigAIRefusesToRunAsRoot(t *testing.T) {
	t.Parallel()

	sess := newAISession(t)
	sess.keys.silent = true
	sess.system.euid = 0

	code, stdout, _ := sess.run(t)
	assert.Equal(t, 1, code)
	assert.Equal(t, "==> AI assistance is off in a run as root: "+
		"run emergup config ai as the user who will use it\n", stdout)
	assert.Empty(t, sess.runner.recorded.Commands())
}

func TestConfigAIWithoutAnElevationToolAsksNothing(t *testing.T) {
	t.Parallel()

	sess := newAISession(t)
	sess.keys.silent = true
	sess.system.programs = []string{claudeCode}

	code, stdout, _ := sess.run(t)
	assert.Equal(t, 1, code)
	assert.Equal(t, "==> writing "+aiDropIn+" needs root: "+noTool+"\n", stdout)
	assert.Equal(t, []runner.Command{authStatus}, sess.runner.recorded.Commands())
}

func TestConfigAISaysWhenItCannotWrite(t *testing.T) {
	t.Parallel()

	t.Run("install fails", func(t *testing.T) {
		t.Parallel()

		sess := newAISession(t, 'y')
		sess.runner.installCode = 1

		code, stdout, _ := sess.run(t)
		assert.Equal(t, 1, code)
		assert.True(t, strings.HasSuffix(stdout, writeQuestion+"write it\n"+
			"==> could not write "+aiDropIn+": install exited with status 1\n"), stdout)
		assert.Equal(t, []string{tempFile}, sess.temps.removed, "the temporary file is removed all the same")
		assert.NotContains(t, sess.root, config.AIDropIn)
	})

	t.Run("no temporary file", func(t *testing.T) {
		t.Parallel()

		sess := newAISession(t, 'y')
		sess.temps.err = errNoSpace

		code, stdout, _ := sess.run(t)
		assert.Equal(t, 1, code)
		assert.True(t, strings.HasSuffix(stdout, "write it\n==> could not write "+aiDropIn+": "+
			"no space left on device\n"), stdout)
		assert.Equal(t, []runner.Command{authStatus}, sess.runner.recorded.Commands())
	})
}

func TestConfigAITakesNoArgument(t *testing.T) {
	t.Parallel()

	sess := newAISession(t)
	sess.keys.silent = true

	code, stdout, stderr := sess.run(t, "--yes")
	assert.Equal(t, 2, code)
	assert.Empty(t, stdout)
	require.Contains(t, stderr, `emergup config ai: unexpected argument "--yes"`)
	assert.Empty(t, sess.runner.recorded.Commands())
}
