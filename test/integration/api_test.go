// SPDX-License-Identifier: GPL-3.0-or-later

//go:build integration

package integration_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Where the fake API of the container listens, what it records, and the
// questions with the API's actions.
const (
	fakeAPIURL     = "http://127.0.0.1:8099"
	apiRequests    = "/tmp/emergup-test-api-requests"
	apiReady       = "/tmp/emergup-test-api-ready"
	apiFailPrompt  = "==> Run this step again? [r/s/a/e/i/?] "
	apiSendPrompt  = "==> Send them to claude-opus-5-5? [Y/v/p/i/n/?] "
	apiAnswerLabel = "==> The answer of claude-opus-5-5:\n"
)

// withTheAPI makes the Anthropic API the backend and starts the fake API
// in the container, as tester.
func withTheAPI(ctr *container) {
	ctr.t.Helper()

	ctr.dropIns("ai-api")

	started := ctr.command(context.WithoutCancel(ctr.t.Context()), nil,
		"exec", "--detach", "--user", tester, ctr.id, fakeAPI)
	require.Equal(ctr.t, 0, started.code, "the fake API does not start: %s", started.stderr)

	waited := ctr.exec(tester, "", "sh", "-c",
		"for i in $(seq 100); do [ -e "+apiReady+" ] && exit 0; sleep 0.1; done; exit 1")
	require.Equal(ctr.t, 0, waited.code, "the fake API is not ready")
}

// apiEnv is the environment of a user whose credentials are a key, and
// that sends the API's requests to the fake API.
func apiEnv() []string {
	return []string{"ANTHROPIC_BASE_URL=" + fakeAPIURL, "ANTHROPIC_API_KEY=test-key"}
}

// apiRecord is what the fake API recorded of a request.
type apiRecord struct {
	Authorization string          `json:"authorization"`
	Model         string          `json:"model"`
	Effort        string          `json:"effort"`
	TaskBudget    int             `json:"task_budget"` //nolint:tagliatelle // As the fake records it.
	Tools         int             `json:"tools"`
	Messages      int             `json:"messages"`
	Text          string          `json:"text"`
	ToolResults   []apiToolResult `json:"tool_results"` //nolint:tagliatelle // As the fake records it.
}

// apiToolResult is what the fake API recorded of the result of a tool's
// use.
type apiToolResult struct {
	ID      string `json:"id"`
	Text    string `json:"text"`
	IsError bool   `json:"is_error"` //nolint:tagliatelle // As the fake records it.
}

// apiRequestsOf returns what the fake API recorded of each request, in
// order: none when it was sent none.
func (c *container) apiRequestsOf() []apiRecord {
	c.t.Helper()

	if !c.exists(apiRequests) {
		return nil
	}

	var records []apiRecord

	for line := range strings.Lines(c.readAsTester(apiRequests)) {
		var record apiRecord
		require.NoError(c.t, json.Unmarshal([]byte(line), &record), "a request recorded: %q", line)

		records = append(records, record)
	}

	return records
}

// AI-13, AI-1, AI-6: with the API backend, the question after a failed
// step offers to explain it and to investigate it, not to chat;
// emergup itself sends the request, with the invoking user's credentials,
// the configured model and effort; the answer is shown as it arrives and
// kept in the log, and the same question comes again.
func TestAI13_AFailedStepIsExplainedByTheAPI(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	withBrokenUpdate(ctr)
	withTheAPI(ctr)

	got := ctr.emergupInputWith(apiEnv(), "y\ne\ny\na\n", "run")
	assert.Equal(t, 1, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
	assertInOrder(t, got.stdout,
		apiFailPrompt+"explain the failure\n==> To send to claude-opus-5-5:\n",
		apiSendPrompt+"send them\n"+apiAnswerLabel+aiAnswer+apiFailPrompt+"end the run\n")

	requests := ctr.apiRequestsOf()
	require.Len(t, requests, 1)
	assert.Equal(t, "Bearer test-key", requests[0].Authorization, "the user's credentials")
	assert.Equal(t, "claude-opus-5-5", requests[0].Model)
	assert.Equal(t, "medium", requests[0].Effort)
	assertInOrder(t, requests[0].Text, "A step of the update has just\nfailed",
		"\n## The failure report's summary\n\nThe failure report of an emergup run.\n",
		"\n## The system (emerge --version)\n\nPortage 3.")

	assert.Contains(t, ctr.runLog(tester, got.stdout), aiAnswer, "the answer is in the log")
}

// AI-13, AI-9, AI-7: after the news are read, the API explains them, then
// proposes their commands in the same conversation, which goes with the
// second request; the commands run once confirmed.
func TestAI13_TheAPIKeepsTheConversationOfTheQuestion(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	withNews(ctr)
	withTheAPI(ctr)
	withPreparedAnswer(ctr, "testdata/ai-script/proposal.json", "proposal.json")

	// Read them, explain them and send, ask for the commands and send, run
	// both, go on with the run.
	keys := strings.Join([]string{"r", "e", "y", "d", "y", "r", "r", "y"}, "\n") + "\n"
	got := ctr.emergupInputWith(apiEnv(), keys, "run")
	assert.Equal(t, 0, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
	assertInOrder(t, got.stdout,
		aiGoOnQuestion+"explain the news items\n", apiAnswerLabel+aiAnswer,
		aiGoOnQuestion+proposeCommands, "==> Waiting for the commands of claude-opus-5-5.\n",
		"==> Command 2 of 2: touch "+userAction+"\n", aiGoOnQuestion+"go on with the run\n")

	requests := ctr.apiRequestsOf()
	require.Len(t, requests, 2)
	assert.Equal(t, 1, requests[0].Messages)
	assert.Equal(t, 3, requests[1].Messages, "the explanation and its answer, then the request for commands")
	assert.Contains(t, requests[1].Text, proposingLine)

	assert.Equal(t, root, ctr.owner(rootAction), "run elevated, as the AI says it needs root")
	assert.Equal(t, tester, ctr.owner(userAction))
}

// AI-13: a user without credentials is told so at the request, and the
// question comes back; nothing reaches the API.
func TestAI13_WithoutCredentialsTheRequestSaysSo(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	withBrokenUpdate(ctr)
	withTheAPI(ctr)

	got := ctr.emergupInputWith([]string{"ANTHROPIC_BASE_URL=" + fakeAPIURL}, "y\ne\ny\na\n", "run")
	assert.Equal(t, 1, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
	assertInOrder(t, got.stdout, apiSendPrompt+"send them\n", "==> no answer from claude-opus-5-5: ",
		apiFailPrompt+"end the run\n")
	assert.Contains(t, strings.ToLower(got.stdout), "credentials")
	assert.Empty(t, ctr.apiRequestsOf())
}

// The lines of the investigations through the API: what it may do, and
// its uses of the tools.
const (
	apiMayDo = "==> What claude-opus-5-5 may do while it investigates:\n" +
		"    read the run directories and their failure reports, and the files of /etc/portage, /var/db/repos, " +
		"/var/db/pkg, /var/log/portage, /var/tmp/portage, /usr/src/linux\n"
	apiRunsInfo = "==> claude-opus-5-5 runs emerge --info\n"
)

// AI-14, AI-4, AI-6, PRIV-6: with the API, i investigates the failed update
// with the tools of emergup, within the limits of the configuration, which
// the screen says; each use is shown once done, the refused one among
// them, and the model reads what each gave: the output of a command run as
// the invoking user, the failure report, a file of /etc/portage, and the
// refusal of a file elsewhere; then its diagnosis, and its fix, which runs
// elevated once confirmed; then the failed step's question comes back.
func TestAI14_TheAPIInvestigatesWithTheToolsOfEmergup(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	withBrokenUpdate(ctr)
	withTheAPI(ctr)
	withPreparedAnswer(ctr, "testdata/api-investigation/finding.json", "finding.json")

	got := ctr.emergupInputWith(apiEnv(), "y\ni\ny\nr\na\n", "run")
	assert.Equal(t, 1, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
	assertInOrder(t, got.stdout,
		apiFailPrompt+"investigate the failure\n"+apiMayDo,
		"    read and write at most 250000 tokens, in at most 50 turns\n",
		apiSendPrompt+"send them\n==> The investigation of claude-opus-5-5:\n"+apiRunsInfo+
			"==> claude-opus-5-5 lists "+testerRuns, "/failure\n"+
			"==> claude-opus-5-5 reads /etc/portage/make.conf\n"+
			"==> claude-opus-5-5 may not read /etc/shadow\n"+
			"==> The diagnosis of claude-opus-5-5:\n"+
			"    The compile phase of emergup-test/upgrade-1.2 dies: this version does not build.\n"+
			"==> The commands of claude-opus-5-5:\n"+
			"    1. as root: touch "+fixMade+"\n",
		"==> Command 1 of 1, as root: touch "+fixMade+"\n==> Run it? [r/s/a/?] run it\n",
		apiFailPrompt+"end the run\n")

	requests := ctr.apiRequestsOf()
	require.Len(t, requests, 2, "the turn of the uses, then the one of the finding")
	assert.Equal(t, 4, requests[0].Tools)
	assert.Equal(t, 250000, requests[0].TaskBudget, "the model told its budget")
	assertInOrder(t, requests[0].Text, "Investigate the failure.", whereReport, "/failure\n")

	results := requests[1].ToolResults
	require.Len(t, results, 4)
	assert.False(t, results[0].IsError)
	assertInOrder(t, results[0].Text, "Portage 3.", "Exit status 0.")
	assert.False(t, results[1].IsError)
	assert.Contains(t, results[1].Text, "summary.txt (", "the failure report, listed")
	assert.False(t, results[2].IsError)
	assert.Contains(t, results[2].Text, "COMMON_FLAGS=", "a file of /etc/portage")
	assert.True(t, results[3].IsError, "a file elsewhere, refused")
	assert.Contains(t, results[3].Text, "not allowed: /etc/shadow is outside the directories")

	assert.Equal(t, root, ctr.owner(fixMade), "the fix ran elevated, as the model says it needs root")

	log := ctr.runLog(tester, got.stdout)
	assert.Regexp(t, ranCommand("emerge --info"), log, "the command of the investigation is in the log")
	assert.Regexp(t, ranCommand("sudo touch "+fixMade), log, "the fix is in the log")
}

// AI-14: an investigation that reaches its tokens ends, saying so, and the
// failed step's question comes back; the model was not told a budget below
// the API's least.
func TestAI14_AnInvestigationEndsAtItsTokens(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	withBrokenUpdate(ctr)
	withTheAPI(ctr)
	ctr.dropIns("ai-api-tokens")

	got := ctr.emergupInputWith(apiEnv(), "y\ni\ny\na\n", "run")
	assert.Equal(t, 1, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
	assertInOrder(t, got.stdout,
		apiFailPrompt+"investigate the failure\n"+apiMayDo,
		"    read and write at most 1 tokens, in at most 50 turns\n",
		"==> The investigation of claude-opus-5-5:\n"+apiRunsInfo,
		"==> no answer from claude-opus-5-5: it reached the most tokens of an investigation, 1, which "+
			"[ai.investigation] tokens sets\n",
		apiFailPrompt+"end the run\n")

	requests := ctr.apiRequestsOf()
	require.Len(t, requests, 1, "no turn after the limit")
	assert.Zero(t, requests[0].TaskBudget)
	assert.False(t, ctr.exists(fixMade))
}
