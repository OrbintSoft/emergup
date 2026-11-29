// SPDX-License-Identifier: GPL-3.0-or-later

package cli_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The API backend of the tests, and the question after a failure with it.
const (
	withAPI   = "\n[ai]\nbackend = \"api\"\n"
	apiPrompt = "==> Run this step again? [r/s/a/e/?] "
)

// fakeAPI is a fake of the Anthropic API that answers every request with
// testdata/api_answer.sse, and keeps the bodies it is sent.
type fakeAPI struct {
	t      *testing.T
	server *httptest.Server
	mu     sync.Mutex
	bodies []map[string]any
}

// newFakeAPI starts a fake API that the session's API backend calls.
func newFakeAPI(t *testing.T, sess *session) *fakeAPI {
	t.Helper()

	fake := &fakeAPI{t: t}
	fake.server = httptest.NewServer(fake)
	t.Cleanup(fake.server.Close)
	sess.api = fake

	return fake
}

func (f *fakeAPI) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	var body map[string]any

	data, err := io.ReadAll(request.Body)
	if !assert.NoError(f.t, err) || !assert.NoError(f.t, json.Unmarshal(data, &body)) {
		http.Error(writer, "unreadable request", http.StatusBadRequest)

		return
	}

	f.mu.Lock()
	f.bodies = append(f.bodies, body)
	f.mu.Unlock()

	answer, err := os.ReadFile("testdata/api_answer.sse")
	if !assert.NoError(f.t, err) {
		http.Error(writer, "no answer", http.StatusInternalServerError)

		return
	}

	writer.Header().Set("Content-Type", "text/event-stream")
	_, _ = writer.Write(answer)
}

// client returns a client of the fake API.
func (f *fakeAPI) client() anthropic.Client {
	return anthropic.NewClient(option.WithBaseURL(f.server.URL), option.WithAPIKey("test-key"),
		option.WithMaxRetries(0))
}

// requests returns the bodies the fake API was sent.
func (f *fakeAPI) requests() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.bodies
}

// firstText returns the text of the first message of body.
func firstText(t *testing.T, body map[string]any) string {
	t.Helper()

	messages, isList := body["messages"].([]any)
	require.True(t, isList)
	require.NotEmpty(t, messages)

	message, isObject := messages[0].(map[string]any)
	require.True(t, isObject)

	blocks, isList := message["content"].([]any)
	require.True(t, isList)
	require.NotEmpty(t, blocks)

	block, isObject := blocks[0].(map[string]any)
	require.True(t, isObject)

	text, isText := block["text"].(string)
	require.True(t, isText)

	return text
}

func TestAFailedStepIsExplainedByTheAPI(t *testing.T) {
	t.Parallel()

	sess := failingBuild(t, withAPI, 'y', 'e', 'y', 'a')
	fake := newFakeAPI(t, sess)

	code, stdout, _ := sess.run(t, commandRun)
	assert.Equal(t, 1, code)
	assert.Contains(t, stdout, apiPrompt+"explain the failure\n==> To send to claude-opus-5-5:\n",
		"e only: the API neither investigates nor chats")
	assert.Contains(t, stdout, "==> The answer of claude-opus-5-5:\nThe sources do not compile.\n"+
		apiPrompt+"end the run\n")

	requests := fake.requests()
	require.Len(t, requests, 1)
	assert.Equal(t, "claude-opus-5-5", requests[0]["model"])
	assert.Equal(t, map[string]any{"effort": "medium"}, requests[0]["output_config"])

	text := firstText(t, requests[0])
	assert.Contains(t, text, "A step of the update has just\nfailed")
	assert.Contains(t, text, "\n## The failure report's summary\n\n")
	assert.Contains(t, text, "\n## The system (emerge --version)\n\n"+emergeVersion+"\n")
	assert.Empty(t, claudeRuns(sess), "no program runs for the API")
}

func TestTheAPIBackendHasTheModelAndTheEffortOfTheConfiguration(t *testing.T) {
	t.Parallel()

	sess := failingBuild(t, withAPI+"\n[ai.api]\nmodel = \"claude-sonnet-5-5\"\neffort = \"high\"\n",
		'y', 'e', 'y', 'a')
	fake := newFakeAPI(t, sess)

	code, stdout, _ := sess.run(t, commandRun)
	assert.Equal(t, 1, code)
	assert.Contains(t, stdout, "==> Send them to claude-sonnet-5-5? ")

	requests := fake.requests()
	require.Len(t, requests, 1)
	assert.Equal(t, "claude-sonnet-5-5", requests[0]["model"])
	assert.Equal(t, map[string]any{"effort": "high"}, requests[0]["output_config"])
}

func TestThereIsNoAPIAsRoot(t *testing.T) {
	t.Parallel()

	sess := failingBuild(t, withAPI, 'y', 'a')
	sess.system.euid = 0
	fake := newFakeAPI(t, sess)

	code, stdout, _ := sess.run(t, commandRun)
	assert.Equal(t, 1, code)
	assert.Contains(t, stdout, noAIQuestion+"end the run\n", "AI is off as root")
	assert.Empty(t, fake.requests())
}
