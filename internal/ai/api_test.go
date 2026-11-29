// SPDX-License-Identifier: GPL-3.0-or-later

package ai_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/OrbintSoft/emergup/internal/ai"
	"github.com/OrbintSoft/emergup/internal/config"
	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/runner/runnertest"
	"github.com/OrbintSoft/emergup/internal/ui"
)

// The model of the API backend of the tests, its effort, the key the fake
// API is sent, and the program of the commands of the tests.
const (
	apiModel  = "claude-opus-5-5"
	apiEffort = "medium"
	apiKey    = "test-key"
	emerge    = "emerge"
	effortKey = "effort"
)

// apiAnswer is how the fake API answers a request: with status and the
// file of testdata that is its body, an event stream when status is 200.
type apiAnswer struct {
	status int
	file   string
}

// apiRequest is what the fake API was sent: the body, and the headers that
// name the betas and carry the credentials.
type apiRequest struct {
	body map[string]any
	beta string
	key  string
}

// apiServer is a fake of the Anthropic API, which answers each request
// with the next of its answers and keeps what it is sent.
type apiServer struct {
	t       *testing.T
	mu      sync.Mutex
	answers []apiAnswer
	got     []apiRequest
}

func (s *apiServer) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	var body map[string]any

	data, err := io.ReadAll(request.Body)
	if !assert.NoError(s.t, err) || !assert.NoError(s.t, json.Unmarshal(data, &body)) {
		http.Error(writer, "unreadable request", http.StatusBadRequest)

		return
	}

	s.mu.Lock()
	s.got = append(s.got, apiRequest{
		body: body, beta: request.Header.Get("Anthropic-Beta"), key: request.Header.Get("Authorization"),
	})
	answer := s.answers[0]
	s.answers = s.answers[1:]
	s.mu.Unlock()

	content, err := os.ReadFile("testdata/" + answer.file)
	if !assert.NoError(s.t, err) {
		http.Error(writer, "no such answer", http.StatusInternalServerError)

		return
	}

	if answer.status == http.StatusOK {
		writer.Header().Set("Content-Type", "text/event-stream")
	} else {
		writer.Header().Set("Content-Type", "application/json")
	}

	writer.WriteHeader(answer.status)
	_, _ = writer.Write(content)
}

// requests returns what the fake API was sent, in order.
func (s *apiServer) requests() []apiRequest {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.got
}

// newAPI returns the API backend of the tests, on a fake API that gives
// answers, and where it shows its answers.
func newAPI(t *testing.T, answers ...apiAnswer) (ai.API, *apiServer, *bytes.Buffer) {
	t.Helper()

	fake := &apiServer{t: t, answers: answers}
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)

	var out bytes.Buffer

	return ai.API{
		Client:  anthropic.NewClient(option.WithBaseURL(server.URL), option.WithAPIKey(apiKey), option.WithMaxRetries(0)),
		Model:   apiModel,
		Effort:  apiEffort,
		Printer: ui.Printer{Out: &out, Colors: config.Default().Colors, Color: false},
	}, fake, &out
}

// apiAnswered is the fake API's answer of a request that streams the answer
// of testdata/answer.sse: a thinking block, then "The compile phase dies.".
func apiAnswered() apiAnswer {
	return apiAnswer{status: http.StatusOK, file: "answer.sse"}
}

// sentText returns the text of the message at index of what request sent,
// and its role.
func sentText(t *testing.T, request apiRequest, index int) (string, string) {
	t.Helper()

	messages, isList := request.body["messages"].([]any)
	require.True(t, isList)
	require.Greater(t, len(messages), index)

	message, isObject := messages[index].(map[string]any)
	require.True(t, isObject)

	blocks, isList := message["content"].([]any)
	require.True(t, isList)

	var text strings.Builder

	for _, block := range blocks {
		if each, isObject := block.(map[string]any); isObject && each["type"] == "text" {
			text.WriteString(each["text"].(string)) //nolint:forcetypeassert // A text block has text, or the test fails.
		}
	}

	return message["role"].(string), text.String() //nolint:forcetypeassert // A message has a role, or the test fails.
}

func TestTheAPIExplainsAsTheAnswerArrives(t *testing.T) {
	t.Parallel()

	backend, fake, out := newAPI(t, apiAnswered())
	assert.Equal(t, apiModel, backend.Name())

	conversation := ai.NewConversation()
	require.NoError(t, backend.Explain(t.Context(), conversation, failure()))
	assert.Equal(t, "The compile phase dies.\n", out.String(), "the text as it arrives, the reasoning not shown")
	assert.True(t, conversation.Started)

	requests := fake.requests()
	require.Len(t, requests, 1)
	assert.Equal(t, "Bearer "+apiKey, requests[0].key, "the credentials of the client")
	assert.Equal(t, apiModel, requests[0].body["model"])
	assert.InDelta(t, 64000, requests[0].body["max_tokens"], 0, "streamed, so it may be long")
	assert.Equal(t, map[string]any{effortKey: apiEffort}, requests[0].body["output_config"])
	assert.Equal(t, "default", requests[0].body["fallbacks"], "server-side fallbacks")
	assert.Contains(t, requests[0].beta, "server-side-fallback-2026-07-01")

	role, text := sentText(t, requests[0], 0)
	assert.Equal(t, "user", role)
	assert.Equal(t, failure().Text(), text, "the request as one message")
}

func TestTheAPIKeepsTheConversationOfAQuestion(t *testing.T) {
	t.Parallel()

	backend, fake, _ := newAPI(t, apiAnswered(), apiAnswered())

	conversation := ai.NewConversation()
	require.NoError(t, backend.Explain(t.Context(), conversation, failure()))

	answer, err := backend.Answer(t.Context(), conversation, ai.ExplainNews(ai.Part{Title: "News", Text: "Foo"}))
	require.NoError(t, err)
	assert.Equal(t, "The compile phase dies.", answer)

	requests := fake.requests()
	require.Len(t, requests, 2)

	messages, isList := requests[1].body["messages"].([]any)
	require.True(t, isList)
	require.Len(t, messages, 3, "the first request, its answer, the second request")

	role, text := sentText(t, requests[1], 1)
	assert.Equal(t, "assistant", role)
	assert.Equal(t, "The compile phase dies.", text)

	role, _ = sentText(t, requests[1], 2)
	assert.Equal(t, "user", role)
}

func TestTheAPIAnswersWithoutShowingIt(t *testing.T) {
	t.Parallel()

	backend, _, out := newAPI(t, apiAnswered())

	answer, err := backend.Answer(t.Context(), ai.NewConversation(), failure())
	require.NoError(t, err)
	assert.Equal(t, "The compile phase dies.", answer)
	assert.Empty(t, out.String())
}

func TestTheAPISaysWhenItGivesNoAnswer(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		answer apiAnswer
		want   string
	}{
		{
			"a refusal",
			apiAnswer{status: http.StatusOK, file: "refusal.sse"},
			"no answer from claude-opus-5-5: the API declined the request (cyber)",
		},
		{
			"credentials refused",
			apiAnswer{status: http.StatusUnauthorized, file: "unauthorized.json"},
			"no answer from claude-opus-5-5: invalid x-api-key (status 401)",
		},
		{
			"an error without a message",
			apiAnswer{status: http.StatusInternalServerError, file: "server_error.json"},
			"no answer from claude-opus-5-5: Internal Server Error (status 500)",
		},
		{
			"a rate limit",
			apiAnswer{status: http.StatusTooManyRequests, file: "rate_limited.json"},
			"no answer from claude-opus-5-5: Number of request tokens has exceeded your rate limit. (status 429)",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			backend, _, out := newAPI(t, tt.answer)
			conversation := ai.NewConversation()

			require.EqualError(t, backend.Explain(t.Context(), conversation, failure()), tt.want)
			assert.False(t, conversation.Started, "nothing kept of a request with no answer")
			assert.Empty(t, out.String())
		})
	}
}

func TestTheAPIStopsWithTheRun(t *testing.T) {
	t.Parallel()

	backend, _, _ := newAPI(t, apiAnswered())

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	err := backend.Explain(ctx, ai.NewConversation(), failure())
	require.ErrorIs(t, err, context.Canceled)
}

func TestTheAPIInvestigatesButDoesNotChat(t *testing.T) {
	t.Parallel()

	var backend ai.Backend = ai.API{}

	_, chats := backend.(ai.Chatter)
	assert.False(t, chats)

	_, investigates := backend.(ai.Investigator)
	assert.True(t, investigates)
}

// The state directory of the API's investigations in the tests, which has
// no file, and the limits of the investigation.
const apiStateDir = "/home/user/.local/state/emergup"

// apiLimits returns the limits of the investigations of the tests, which
// read and write at most tokens.
func apiLimits(tokens int) ai.Limits {
	return ai.Limits{
		Directories: []string{"/var/log/portage"}, Commands: []string{"emerge --info"},
		DeniedCommands: []string{"ps"}, Budget: 1, Tokens: tokens,
	}
}

// The answers of the fake API in an investigation: a turn that uses two
// tools, run_command emerge --info and read_file /etc/shadow, which reads
// 1000 tokens, 200 of them written to the cache, 100000 read from it,
// and writes 100; then the finding.
func toolsTurn() apiAnswer { return apiAnswer{status: http.StatusOK, file: "investigate_tools.sse"} }

func findingTurn() apiAnswer {
	return apiAnswer{status: http.StatusOK, file: "investigate_finding.sse"}
}

// investigating returns the API backend of the tests, which investigates
// in apiStateDir with a fake runner, which it returns, on a fake API that
// gives answers.
func investigating(t *testing.T, answers ...apiAnswer) (ai.API, *apiServer, *bytes.Buffer, *runnertest.Fake) {
	t.Helper()

	backend, fake, out := newAPI(t, answers...)
	run := &runnertest.Fake{}
	run.Script(runnertest.Answer{Result: runner.Result{ExitCode: 0, Output: []byte("Portage 3.0\n")}})
	backend.Runner, backend.Dir = run, apiStateDir

	return backend, fake, out, run
}

// findingText is the finding of investigate_finding.sse.
const findingText = `{"diagnosis": "The compile phase dies.", "commands": [], "notes": ""}`

func TestTheAPIInvestigatesWithTheToolsOfEmergup(t *testing.T) {
	t.Parallel()

	backend, fake, out, run := investigating(t, toolsTurn(), findingTurn())
	conversation := ai.NewConversation()

	answer, err := backend.Investigate(t.Context(), conversation, failure(), apiLimits(250000))
	require.NoError(t, err)
	assert.JSONEq(t, findingText, answer)
	assert.Equal(t, "==> "+apiModel+" runs emerge --info\n==> "+apiModel+" may not read /etc/shadow\n", out.String(),
		"each use once done, none of the text")
	assert.True(t, conversation.Started)

	commands := run.Commands()
	require.Len(t, commands, 1)
	assert.Equal(t, []string{emerge, "--info"}, commands[0].Args)
	assert.Equal(t, apiStateDir, commands[0].Dir)

	requests := fake.requests()
	require.Len(t, requests, 2)

	first := requests[0]
	assert.Equal(t, map[string]any{"type": "ephemeral"}, first.body["cache_control"], "the history cached")
	assert.Equal(t, map[string]any{
		effortKey: apiEffort, "task_budget": map[string]any{"type": "tokens", "total": float64(250000)},
	}, first.body["output_config"], "the model told its budget")
	assert.Contains(t, first.beta, "task-budgets-2026-03-13")
	assert.Contains(t, first.beta, "server-side-fallback-2026-07-01")
	assert.Equal(t, []string{"read_file", "list_files", "search_files", "run_command"}, toolNames(t, first))

	system := systemText(t, first)
	assert.Contains(t, system, "\n- "+apiStateDir+"\n- /var/log/portage\n", "the directories it may read")
	assert.Contains(t, system, "\n- emerge --info\n", "the commands it may run")

	second := requests[1]
	assert.Equal(t, first.body["output_config"], second.body["output_config"], "the same budget, as the cache needs")

	results := sentResults(t, second)
	require.Len(t, results, 2)
	assert.Equal(t, sentResult{id: "toolu_1", text: "Portage 3.0\nExit status 0.", failed: false}, results[0])
	assert.Equal(t, "toolu_2", results[1].id)
	assert.True(t, results[1].failed, "an error the model reads")
	assert.True(t, strings.HasPrefix(results[1].text, "not allowed: /etc/shadow is outside"), results[1].text)
}

// toolNames returns the names of the tools request sent.
func toolNames(t *testing.T, request apiRequest) []string {
	t.Helper()

	tools, isList := request.body["tools"].([]any)
	require.True(t, isList)

	names := make([]string, 0, len(tools))

	for _, tool := range tools {
		definition, isObject := tool.(map[string]any)
		require.True(t, isObject)

		names = append(names, definition["name"].(string)) //nolint:forcetypeassert // A tool has a name, or the test fails.
	}

	return names
}

// systemText returns the system prompt request sent.
func systemText(t *testing.T, request apiRequest) string {
	t.Helper()

	blocks, isList := request.body["system"].([]any)
	require.True(t, isList)
	require.Len(t, blocks, 1)

	block, isObject := blocks[0].(map[string]any)
	require.True(t, isObject)

	return block["text"].(string) //nolint:forcetypeassert // A text block has text, or the test fails.
}

// sentResult is what the tests read of a tool's result sent: the use it
// answers, its text, and whether it is an error.
type sentResult struct {
	id, text string
	failed   bool
}

// sentResults returns the results of tools in the last message request
// sent.
func sentResults(t *testing.T, request apiRequest) []sentResult {
	t.Helper()

	messages, isList := request.body["messages"].([]any)
	require.True(t, isList)

	message, isObject := messages[len(messages)-1].(map[string]any)
	require.True(t, isObject)
	require.Equal(t, "user", message["role"])

	blocks, isList := message["content"].([]any)
	require.True(t, isList)

	results := make([]sentResult, 0, len(blocks))

	for _, each := range blocks {
		block, isObject := each.(map[string]any)
		require.True(t, isObject)
		require.Equal(t, "tool_result", block["type"])

		content, isList := block["content"].([]any)
		require.True(t, isList)
		require.Len(t, content, 1)

		text, isObject := content[0].(map[string]any)
		require.True(t, isObject)

		//nolint:forcetypeassert // A result has these, or the test fails.
		results = append(results, sentResult{
			id: block["tool_use_id"].(string), text: text["text"].(string), failed: block["is_error"].(bool),
		})
	}

	return results
}

func TestTheConversationGoesOnAfterAnInvestigation(t *testing.T) {
	t.Parallel()

	backend, fake, _, _ := investigating(t, toolsTurn(), findingTurn(), apiAnswered())
	conversation := ai.NewConversation()

	_, err := backend.Investigate(t.Context(), conversation, failure(), apiLimits(250000))
	require.NoError(t, err)

	_, err = backend.Answer(t.Context(), conversation, ai.ExplainNews(ai.Part{Title: "News", Text: "Foo"}))
	require.NoError(t, err)

	requests := fake.requests()
	require.Len(t, requests, 3)

	messages, isList := requests[2].body["messages"].([]any)
	require.True(t, isList)
	assert.Len(t, messages, 5, "the request, the uses, their results, the finding, the next request")
	assert.Nil(t, requests[2].body["tools"], "no tools out of the investigation")
	assert.Nil(t, requests[2].body["system"])
}

func TestTheAPIInvestigationCountsTheTokensAsTheBudgetDoes(t *testing.T) {
	t.Parallel()

	// 1000 read, 200 of them written to the cache, and 100 written: 1300; the
	// 100000 read from the cache are not counted.
	backend, fake, _, _ := investigating(t, toolsTurn(), findingTurn())
	conversation := ai.NewConversation()

	_, err := backend.Investigate(t.Context(), conversation, failure(), apiLimits(1301))
	require.NoError(t, err, "below the limit after the first turn")

	requests := fake.requests()
	require.Len(t, requests, 2)
	assert.Nil(t, requests[0].body["output_config"].(map[string]any)["task_budget"], //nolint:forcetypeassert // Sent.
		"no budget below the API's least, 20000")
	assert.NotContains(t, requests[0].beta, "task-budgets")

	backend, fake, _, _ = investigating(t, toolsTurn(), findingTurn())

	_, err = backend.Investigate(t.Context(), conversation, failure(), apiLimits(1300))
	require.EqualError(t, err, "no answer from claude-opus-5-5: it reached the most tokens of an investigation, 1300, "+
		"which [ai.investigation] tokens sets")
	assert.Len(t, fake.requests(), 1, "no turn after the limit")
	assert.True(t, conversation.Started, "the conversation before it is kept as it was")
}

func TestAnAPIInvestigationWithoutALimitSendsNoBudget(t *testing.T) {
	t.Parallel()

	backend, fake, _, _ := investigating(t, toolsTurn(), findingTurn())

	_, err := backend.Investigate(t.Context(), ai.NewConversation(), failure(), apiLimits(0))
	require.NoError(t, err)
	assert.Equal(t, map[string]any{effortKey: apiEffort}, fake.requests()[0].body["output_config"])
}

func TestTheAPIInvestigationEndsAtItsTurns(t *testing.T) {
	t.Parallel()

	turns := make([]apiAnswer, 0, 50)
	for range 50 {
		turns = append(turns, toolsTurn())
	}

	backend, fake, _, _ := investigating(t, turns...)
	conversation := ai.NewConversation()

	_, err := backend.Investigate(t.Context(), conversation, failure(), apiLimits(0))
	require.EqualError(t, err, "no answer from claude-opus-5-5: it took the most turns of an investigation, 50, "+
		"without an answer")
	assert.Len(t, fake.requests(), 50)
	assert.False(t, conversation.Started, "nothing kept of an investigation without an answer")
}

func TestTheAPIInvestigationSaysWhyItGotNoAnswer(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		answers []apiAnswer
		want    string
	}{
		{
			"a cut answer",
			[]apiAnswer{{status: http.StatusOK, file: "cut.sse"}},
			"no answer from claude-opus-5-5: the answer was cut at the most tokens one answer may have",
		},
		{
			"a refusal",
			[]apiAnswer{toolsTurn(), {status: http.StatusOK, file: "refusal.sse"}},
			"no answer from claude-opus-5-5: the API declined the request (cyber)",
		},
		{
			"a failure",
			[]apiAnswer{{status: http.StatusTooManyRequests, file: "rate_limited.json"}},
			"no answer from claude-opus-5-5: Number of request tokens has exceeded your rate limit. (status 429)",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			backend, _, _, _ := investigating(t, tt.answers...)
			conversation := ai.NewConversation()

			_, err := backend.Investigate(t.Context(), conversation, failure(), apiLimits(0))
			require.EqualError(t, err, tt.want)
			assert.False(t, conversation.Started)
		})
	}
}

func TestTheAPIInvestigationStopsWithTheRun(t *testing.T) {
	t.Parallel()

	backend, fake, _, _ := investigating(t, toolsTurn())

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := backend.Investigate(ctx, ai.NewConversation(), failure(), apiLimits(0))
	require.ErrorIs(t, err, context.Canceled)
	assert.Empty(t, fake.requests(), "nothing sent")
}

// cancellingRunner is a runner whose command ends the run it runs in.
type cancellingRunner struct {
	cancel context.CancelFunc
}

func (c cancellingRunner) Run(ctx context.Context, _ runner.Command) (runner.Result, error) {
	c.cancel()

	return runner.Result{ExitCode: -1, Output: nil, Duration: 0}, fmt.Errorf("running: %w", ctx.Err())
}

func TestTheAPIInvestigationStopsWithTheRunDuringAUse(t *testing.T) {
	t.Parallel()

	backend, fake, out, _ := investigating(t, toolsTurn(), findingTurn())

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	backend.Runner = cancellingRunner{cancel: cancel}

	_, err := backend.Investigate(ctx, ai.NewConversation(), failure(), apiLimits(0))
	require.ErrorIs(t, err, context.Canceled)
	assert.Empty(t, out.String(), "no line of a use the run ended")
	assert.Len(t, fake.requests(), 1, "no turn after it")
}

func TestTheAPISaysWhatAnInvestigationMaySpend(t *testing.T) {
	t.Parallel()

	var backend ai.Investigator = ai.API{}

	assert.Equal(t, "read and write at most 250000 tokens, in at most 50 turns", backend.Spending(apiLimits(250000)))
	assert.Equal(t, "read and write with no limit of tokens, in at most 50 turns", backend.Spending(apiLimits(0)))
}
