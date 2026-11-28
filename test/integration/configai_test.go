// SPDX-License-Identifier: GPL-3.0-or-later

//go:build integration

package integration_test

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// What `emergup config ai` writes, and where the Claude Code of the tests
// records the questions about the login, and learns that there is none.
const (
	aiDropIn    = "/etc/emergup/config.d/50-ai.toml"
	claudeAuth  = "/tmp/emergup-test-claude-auth"
	loggedOut   = "/tmp/emergup-test-claude-logged-out"
	mentionLine = "claude is installed: emergup config ai turns AI assistance on with it.\n"
)

// AI-11: with Claude Code installed and logged in, `config check`
// mentions `config ai`, which shows the drop-in, asks, and writes it
// through sudo, root's and readable by every user; the backend is then
// claude-code, from that file, and `config check` no longer mentions it.
func TestAI11_ConfigAIWritesTheDropInThroughSudo(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	installClaudeCode(ctr)

	check := ctr.emergup("config", "check")
	require.Equal(t, 0, check.code, check.stderr)
	assert.True(t, strings.HasSuffix(check.stdout, "The configuration is valid.\n"+mentionLine), check.stdout)
	assert.False(t, ctr.exists(claudeAuth), "config check runs no command")

	got := ctr.emergupInput("y\n", "config", "ai")
	require.Equal(t, 0, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
	assertInOrder(t, got.stdout,
		"==> claude is installed and logged in.\n==> The drop-in to write, "+aiDropIn+":\n",
		"\n    [ai]\n    backend = \"claude-code\"\n==> Write it? [Y/n/?] write it\n",
		"==> AI assistance is on: the backend is claude-code, set in "+aiDropIn+".\n")
	assert.NotContains(t, got.stdout, "tester@example.org", "what auth status says is not shown")

	assert.Equal(t, "user=tester args=auth status --json\n", ctr.readAsTester(claudeAuth),
		"asked of Claude Code as the invoking user, the program alone")

	owner := ctr.exec(root, "", "stat", "--format", "%U:%G %a", configDirectory, aiDropIn)
	require.Equal(t, 0, owner.code, owner.stderr)
	assert.Equal(t, "root:root 755\nroot:root 644\n", owner.stdout, "config.d made, and the drop-in, root's")

	want, err := os.ReadFile("../../internal/config/ai-claude-code.toml")
	require.NoError(t, err)
	assert.Equal(t, string(want), ctr.readAsTester(aiDropIn), "readable by every user")

	left := ctr.exec(root, "", "find", "/tmp", "-maxdepth", "1", "-regex", `/tmp/emergup-[0-9]+`)
	require.Equal(t, 0, left.code, left.stderr)
	assert.Empty(t, left.stdout, "the temporary file is removed")

	show := ctr.emergup("config", "show")
	require.Equal(t, 0, show.code, show.stderr)
	assert.Contains(t, show.stdout, "\n"+`backend = "claude-code"  # `+aiDropIn+"\n")

	check = ctr.emergup("config", "check")
	require.Equal(t, 0, check.code, check.stderr)
	assert.NotContains(t, check.stdout, "config ai", "the backend is set now")
}

// AI-11: `config ai` writes nothing, and exits with 1, as root, without
// Claude Code, or with Claude Code not logged in; each time it says what
// to do.
func TestAI11_ConfigAIStopsWhenClaudeCodeIsNotReady(t *testing.T) {
	t.Parallel()

	ctr := start(t)

	got := ctr.emergup("config", "ai")
	assert.Equal(t, result{
		stdout: "==> claude is not installed: install dev-util/claude-code, " +
			"or name its program in [ai.claude-code] command\n",
		stderr: "",
		code:   1,
	}, got)

	installClaudeCode(ctr)
	ctr.root("touch", loggedOut)

	got = ctr.emergup("config", "ai")
	assert.Equal(t, result{stdout: "==> claude is not logged in: run claude, and log in\n", stderr: "", code: 1}, got)

	got = ctr.emergupAs(root, "y\n", "config", "ai")
	assert.Equal(t, result{
		stdout: "==> AI assistance is off in a run as root: run emergup config ai as the user who will use it\n",
		stderr: "",
		code:   1,
	}, got)

	assert.Equal(t, "user=tester args=auth status --json\n", ctr.readAsTester(claudeAuth),
		"once, for the user; nothing asked as root")
	assert.False(t, ctr.exists(aiDropIn), "nothing written")
}

// AI-11: with the backend set in a file, `config ai` says where and
// changes nothing, asking Claude Code nothing.
func TestAI11_ConfigAIChangesNothingWhenTheBackendIsSet(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	withClaudeCode(ctr)

	assert.Equal(t, result{
		stdout: "==> The AI backend is claude-code, set in /etc/emergup/config.d/40-ai.toml: nothing changed.\n",
		stderr: "",
		code:   0,
	}, ctr.emergup("config", "ai"))
	assert.False(t, ctr.exists(aiDropIn))
	assert.False(t, ctr.exists(claudeAuth))
}
