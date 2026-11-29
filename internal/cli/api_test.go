// SPDX-License-Identifier: GPL-3.0-or-later

package cli_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"sync"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/OrbintSoft/emergup/internal/runner"
)

// The API backend of the tests, the question after a failure with it, the
// key of the effort it is sent, and the program of emerge.
const (
	withAPI   = "\n[ai]\nbackend = \"api\"\n"
	apiPrompt = "==> Run this step again? [r/s/a/e/i/?] "
	effortKey = "effort"
	emerge    = "emerge"
)

// fakeAPI is a fake of the Anthropic API that answers each request with
// the next of its answers, files of testdata, then with
// testdata/api_answer.sse, and keeps the bodies it is sent.
type fakeAPI struct {
	t       *testing.T
	server  *httptest.Server
	mu      sync.Mutex
	answers []string
	bodies  []map[string]any
}

// newFakeAPI starts a fake API that the session's API backend calls, which
// gives answers first.
func newFakeAPI(t *testing.T, sess *session, answers ...string) *fakeAPI {
	t.Helper()

	fake := &fakeAPI{t: t, answers: answers}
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

	file := "api_answer.sse"
	if len(f.answers) > 0 {
		file, f.answers = f.answers[0], f.answers[1:]
	}
	f.mu.Unlock()

	answer, err := os.ReadFile("testdata/" + file)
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
		"e and i: the API investigates, and does not chat")
	assert.Contains(t, stdout, "==> The answer of claude-opus-5-5:\nThe sources do not compile.\n"+
		apiPrompt+"end the run\n")

	requests := fake.requests()
	require.Len(t, requests, 1)
	assert.Equal(t, "claude-opus-5-5", requests[0]["model"])
	assert.Equal(t, map[string]any{effortKey: "medium"}, requests[0]["output_config"])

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
	assert.Equal(t, map[string]any{effortKey: "high"}, requests[0]["output_config"])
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

func TestAFailedStepIsInvestigatedByTheAPI(t *testing.T) {
	t.Parallel()

	sess := failingBuild(t, withAPI+"\n[ai.investigation]\ntokens = 30000\n", 'y', 'i', 'y', 'a')
	fake := newFakeAPI(t, sess, "api_tools.sse", "api_finding.sse")

	code, stdout, _ := sess.run(t, commandRun)
	assert.Equal(t, 1, code)
	assert.Contains(t, stdout, apiPrompt+"investigate the failure\n"+
		"==> What claude-opus-5-5 may do while it investigates:\n")
	assert.Contains(t, stdout, "    read and write at most 30000 tokens, in at most 50 turns\n", "the tokens configured")
	assert.Contains(t, stdout, "==> claude-opus-5-5 runs emerge --info\n")
	assert.Contains(t, stdout, "==> claude-opus-5-5 proposes no command.\n"+apiPrompt+"end the run\n")

	index := slices.IndexFunc(sess.runner.Commands(), func(command runner.Command) bool {
		return command.Mode == runner.Quiet
	})
	require.GreaterOrEqual(t, index, 0, "the command of the investigation ran")

	command := sess.runner.Commands()[index]
	assert.Equal(t, []string{emerge, "--info"}, command.Args)
	assert.False(t, command.Root, "as the invoking user")
	assert.Equal(t, stateDir, command.Dir, "in the state directory")

	requests := fake.requests()
	require.Len(t, requests, 2)
	assert.Equal(t, map[string]any{
		effortKey: "medium", "task_budget": map[string]any{"type": "tokens", "total": float64(30000)},
	}, requests[0]["output_config"])

	system, isList := requests[0]["system"].([]any)
	require.True(t, isList)
	require.Len(t, system, 1)
	assert.Contains(t, system[0], "text")
	assert.Contains(t, system[0].(map[string]any)["text"], "\n- "+stateDir+"\n- /etc/portage\n", //nolint:forcetypeassert,lll // A block.
		"it reads the state directory and the directories of the configuration")
}
