// SPDX-License-Identifier: GPL-3.0-or-later

package ai_test

import (
	"bytes"
	"context"
	"encoding/json"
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
	"github.com/OrbintSoft/emergup/internal/ui"
)

// The model of the API backend of the tests, and the key the fake API is
// sent.
const (
	apiModel = "claude-opus-5-5"
	apiKey   = "test-key"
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
		Effort:  "medium",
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
	assert.Equal(t, map[string]any{"effort": "medium"}, requests[0].body["output_config"])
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

func TestTheAPIDoesNotChatOrInvestigate(t *testing.T) {
	t.Parallel()

	var backend ai.Backend = ai.API{}

	_, chats := backend.(ai.Chatter)
	assert.False(t, chats)

	_, investigates := backend.(ai.Investigator)
	assert.False(t, investigates)
}
