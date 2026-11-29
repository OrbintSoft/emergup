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
	apiFailPrompt  = "==> Run this step again? [r/s/a/e/?] "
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
	Authorization string `json:"authorization"`
	Model         string `json:"model"`
	Effort        string `json:"effort"`
	Messages      int    `json:"messages"`
	Text          string `json:"text"`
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
// step offers to explain it, and neither to investigate nor to chat;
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
