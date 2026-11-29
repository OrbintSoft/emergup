// SPDX-License-Identifier: GPL-3.0-or-later

package ai_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/OrbintSoft/emergup/internal/ai"
	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/runner/runnertest"
)

// limits are what the investigations of the tests may do.
func limits() ai.Limits {
	return ai.Limits{
		Directories:    []string{"/etc/portage", "/var/db/pkg"},
		Commands:       []string{"emerge --pretend *", "emerge --info"},
		DeniedCommands: []string{"ps", "who *"},
		Budget:         1.5,
	}
}

// The refusal Claude Code gives a tool it may not use, and the option that
// names the tools of a request.
const (
	refusal            = "Permission to use Bash has been denied because Claude Code is running in don't ask mode."
	investigationTools = "--tools"
)

// investigated returns the events of an investigation in session: it reads
// a file, runs a command, is refused a command, is refused a search, whose
// result comes as a list, fails to list files, which is no refusal, and
// answers with answer.
func investigated(session, answer string) string {
	lines := []string{
		`{"type":"system","subtype":"init","session_id":"` + session + `"}`,
		`{"type":"stream_event","event":{"type":"content_block_delta","index":0,` +
			`"delta":{"type":"text_delta","text":"Let me look at the log."}},"session_id":"` + session + `"}`,
		toolUse(session, "t1", "Read", `{"file_path":"/etc/portage/make.conf"}`),
		toolResult(session, "t1", `"1\tCFLAGS=\"-O2\""`, false),
		toolUse(session, "t2", "Bash", `{"command":"emerge --info","description":"Show Portage's settings"}`),
		toolResult(session, "t2", `"Portage 3.0.83"`, false),
		toolUse(session, "t3", "Bash", `{"command":"cat /home/someone/.bashrc"}`),
		toolResult(session, "t3", `"`+refusal+`"`, true),
		toolUse(session, "t4", "Grep", `{"pattern":"error:","path":"/var/tmp/portage"}`),
		toolResult(session, "t4", `[{"type":"text","text":"Permission to use Grep has been denied."}]`, true),
		toolUse(session, "t5", "Glob", `{"pattern":"**/build.log"}`),
		toolResult(session, "t5", `"No files found"`, true),
		`{"type":"result","subtype":"success","is_error":false,"result":"` + answer + `","session_id":"` + session + `"}`,
	}

	return strings.Join(lines, "\n") + "\n"
}

// toolUse is the event of the use, so named, that Claude Code makes of
// the tool name with input.
func toolUse(session, use, name, input string) string {
	return `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"` + use + `","name":"` + name +
		`","input":` + input + `}]},"session_id":"` + session + `"}`
}

// toolResult is the event of the result of the tool's use so named,
// content, an error when failed.
func toolResult(session, use, content string, failed bool) string {
	isError := "false"
	if failed {
		isError = "true"
	}

	return `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"` + use + `","content":` +
		content + `,"is_error":` + isError + `}]},"session_id":"` + session + `"}`
}

func TestClaudeCodeInvestigatesWithinItsLimits(t *testing.T) {
	t.Parallel()

	var fake runnertest.Fake

	conversation := ai.NewConversation()
	fake.Script(answered(investigated(conversation.ID, "The diagnosis.")))

	backend, out := claude(&fake)

	answer, err := backend.Investigate(t.Context(), conversation, failure(), limits())
	require.NoError(t, err)
	assert.Equal(t, "The diagnosis.", answer, "the text of the result")
	assert.True(t, conversation.Started)

	assert.Equal(t, "==> claude reads /etc/portage/make.conf\n"+
		"==> claude runs emerge --info\n"+
		"==> claude may not run cat /home/someone/.bashrc\n"+
		"==> claude may not search for \"error:\" in /var/tmp/portage\n"+
		"==> claude lists **/build.log\n", out.String(),
		"what it does as it is done, its text not shown")

	commands := fake.Commands()
	require.Len(t, commands, 1)
	assert.Equal(t, requestArgs(
		investigationTools, "Read,Grep,Glob,Bash", "--permission-mode", "dontAsk", "--max-budget-usd", "1.5",
		"--add-dir", "/etc/portage", "/var/db/pkg",
		"--allowedTools", "Bash(emerge --pretend *)", "Bash(emerge --info)",
		"--disallowedTools", "Bash(ps)", "Bash(ps *)", "Bash(who)", "Bash(who *)",
		startSession, conversation.ID,
	), commands[0].Args)
	assert.False(t, commands[0].Root, "the agent runs as the invoking user")
	assert.Equal(t, runner.Save, commands[0].Mode)
	assert.Equal(t, stateDir, commands[0].Dir, "the state directory, where the failure report is")
	assert.Equal(t, []string{failure().Text()}, fake.Inputs())
}

func TestAnInvestigationWithNothingToAllowLeavesItsOptionsOut(t *testing.T) {
	t.Parallel()

	var fake runnertest.Fake

	conversation := &ai.Conversation{ID: aSession, Started: true}
	fake.Script(answered(events(aSession, "Done.")))

	backend, _ := claude(&fake)

	_, err := backend.Investigate(t.Context(), conversation, failure(), ai.Limits{})
	require.NoError(t, err)
	assert.Equal(t,
		requestArgs(investigationTools, "Read,Grep,Glob,Bash", "--permission-mode", "dontAsk", resume, aSession),
		fake.Commands()[0].Args, "no budget, no directory, no command allowed or denied")
}

func TestAnInvestigationThatReachesItsBudgetSaysSo(t *testing.T) {
	t.Parallel()

	var fake runnertest.Fake

	fake.Script(answered(`{"type":"system","subtype":"init","session_id":"s"}` + "\n" +
		`{"type":"result","subtype":"error_max_budget_usd","is_error":true,"session_id":"s"}` + "\n"))

	backend, _ := claude(&fake)

	_, err := backend.Investigate(t.Context(), ai.NewConversation(), failure(), limits())
	require.EqualError(t, err,
		"no answer from claude: it reached the budget of the investigation, $1.5, which [ai.investigation] budget sets")
}

func TestAnInvestigationFailsAsAnExplanationDoes(t *testing.T) {
	t.Parallel()

	var fake runnertest.Fake

	fake.Script(runnertest.Answer{Result: runner.Result{ExitCode: 1}})

	backend, _ := claude(&fake)

	_, err := backend.Investigate(t.Context(), ai.NewConversation(), failure(), limits())
	require.EqualError(t, err, "no answer from claude: it exited with status 1")
}

func TestClaudeCodeInvestigates(t *testing.T) {
	t.Parallel()

	var backend ai.Backend = ai.ClaudeCode{}

	_, investigates := backend.(ai.Investigator)
	assert.True(t, investigates)

	backend = ai.Command{}
	_, investigates = backend.(ai.Investigator)
	assert.False(t, investigates, "a command answers; it does not investigate")
}

func TestWhatTheAgentDoesIsShownWithoutControlCharacters(t *testing.T) {
	t.Parallel()

	var fake runnertest.Fake

	fake.Script(answered(strings.Join([]string{
		`{"type":"system","subtype":"init","session_id":"s"}`,
		toolUse("s", "t1", "Bash", `{"command":"qlist -I\nfoo \u001b[31mred"}`),
		toolResult("s", "t1", `"foo"`, false),
		toolUse("s", "t2", "WebFetch", `{"url":"https://example.org"}`),
		toolResult("s", "t2", `"No such tool available"`, true),
		toolResult("s", "t9", `"a result of no use"`, false),
		`{"type":"user","message":{"content":"a message that is text"},"session_id":"s"}`,
		`{"type":"result","subtype":"success","is_error":false,"result":"Done.","session_id":"s"}`,
	}, "\n") + "\n"))

	backend, out := claude(&fake)

	_, err := backend.Investigate(t.Context(), ai.NewConversation(), failure(), limits())
	require.NoError(t, err)
	assert.Equal(t, "==> claude runs qlist -I?foo ?[31mred\n==> claude uses WebFetch\n", out.String(),
		"one line each, a tool without what it acts on named; a result of no use, or text, shows nothing")
}
