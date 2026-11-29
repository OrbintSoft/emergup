// SPDX-License-Identifier: GPL-3.0-or-later

// Command emergup-test-api is a fake of the Anthropic API for the
// integration tests of emergup. It answers every request to /v1/messages
// with the event stream of a streamed answer: for a request for commands,
// the proposal a test has installed, when there is one, and otherwise an
// explanation. It records each request, one JSON object a line, so that a
// test can tell what emergup sent.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"
)

// Where the fake listens, the files it writes and reads, and what it
// answers.
const (
	address      = "127.0.0.1:8099"
	requests     = "/tmp/emergup-test-api-requests"
	ready        = "/tmp/emergup-test-api-ready"
	proposalFile = "/usr/local/share/emergup-test/proposal.json"
	proposing    = "Answer with one JSON object and nothing else"
	explanation  = "The compile phase of emergup-test/upgrade-1.2 dies: this version does not build.\n"
	// fileMode is the mode of the files the fake writes.
	fileMode = 0o600
)

// request is what the fake reads of a request.
type request struct {
	Model        string `json:"model"`
	OutputConfig struct {
		Effort string `json:"effort"`
	} `json:"output_config"` //nolint:tagliatelle // The API's name.
	Messages []struct {
		Role    string `json:"role"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	} `json:"messages"`
}

// record is what the fake records of a request: its credentials, its
// model, its effort, how many messages it has and the text of the last.
type record struct {
	Authorization string `json:"authorization"`
	Model         string `json:"model"`
	Effort        string `json:"effort"`
	Messages      int    `json:"messages"`
	Text          string `json:"text"`
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "emergup-test-api:", err)
		os.Exit(1)
	}
}

// run listens, says it is ready, and serves until it is killed.
func run() error {
	var config net.ListenConfig

	listener, err := config.Listen(context.Background(), "tcp", address)
	if err != nil {
		return fmt.Errorf("listening on %s: %w", address, err)
	}

	if err := os.WriteFile(ready, nil, fileMode); err != nil {
		return fmt.Errorf("saying it is ready: %w", err)
	}

	//nolint:exhaustruct_v5 // The server's defaults, but for its handler and a limit on reading.
	server := &http.Server{Handler: http.HandlerFunc(serve), ReadHeaderTimeout: time.Minute}

	return server.Serve(listener) //nolint:wrapcheck // It ends only when the fake is killed.
}

// serve answers one request and records it.
func serve(writer http.ResponseWriter, got *http.Request) {
	var asked request
	if err := json.NewDecoder(got.Body).Decode(&asked); err != nil {
		http.Error(writer, err.Error(), http.StatusBadRequest)

		return
	}

	text := lastText(asked)
	if err := keep(record{
		Authorization: got.Header.Get("Authorization"), Model: asked.Model, Effort: asked.OutputConfig.Effort,
		Messages: len(asked.Messages), Text: text,
	}); err != nil {
		http.Error(writer, err.Error(), http.StatusInternalServerError)

		return
	}

	answer := explanation

	if strings.Contains(text, proposing) {
		if proposal, err := os.ReadFile(proposalFile); err == nil {
			answer = string(proposal)
		} else if !errors.Is(err, os.ErrNotExist) {
			http.Error(writer, err.Error(), http.StatusInternalServerError)

			return
		}
	}

	writer.Header().Set("Content-Type", "text/event-stream")
	stream(writer, asked.Model, answer)
}

// lastText returns the text of the last message of asked.
func lastText(asked request) string {
	if len(asked.Messages) == 0 {
		return ""
	}

	var text strings.Builder

	for _, block := range asked.Messages[len(asked.Messages)-1].Content {
		if block.Type == textType {
			text.WriteString(block.Text)
		}
	}

	return text.String()
}

// keep appends got to the file of the requests.
func keep(got record) error {
	line, err := json.Marshal(got)
	if err != nil {
		return fmt.Errorf("writing the request down: %w", err)
	}

	file, err := os.OpenFile(requests, os.O_WRONLY|os.O_CREATE|os.O_APPEND, fileMode)
	if err != nil {
		return fmt.Errorf("opening %s: %w", requests, err)
	}

	_, err = file.Write(append(line, '\n'))

	return errors.Join(err, file.Close())
}

// The types of the content blocks and of the event of a piece of text.
const (
	textType  = "text"
	deltaType = "content_block_delta"
)

// The events of a streamed answer, as the API writes them.
type (
	messageStart struct {
		Type    string       `json:"type"`
		Message startMessage `json:"message"`
	}
	startMessage struct {
		ID           string   `json:"id"`
		Type         string   `json:"type"`
		Role         string   `json:"role"`
		Model        string   `json:"model"`
		Content      []string `json:"content"`
		StopReason   *string  `json:"stop_reason"`   //nolint:tagliatelle // The API's name.
		StopSequence *string  `json:"stop_sequence"` //nolint:tagliatelle // The API's name.
		Usage        usage    `json:"usage"`
	}
	usage struct {
		InputTokens  int `json:"input_tokens"`  //nolint:tagliatelle // The API's name.
		OutputTokens int `json:"output_tokens"` //nolint:tagliatelle // The API's name.
	}
	blockStart struct {
		Type         string    `json:"type"`
		Index        int       `json:"index"`
		ContentBlock textBlock `json:"content_block"` //nolint:tagliatelle // The API's name.
	}
	textBlock struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	blockDelta struct {
		Type  string    `json:"type"`
		Index int       `json:"index"`
		Delta textPiece `json:"delta"`
	}
	textPiece struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	blockStop struct {
		Type  string `json:"type"`
		Index int    `json:"index"`
	}
	messageDelta struct {
		Type  string    `json:"type"`
		Delta stopDelta `json:"delta"`
		Usage usage     `json:"usage"`
	}
	stopDelta struct {
		StopReason   string  `json:"stop_reason"`   //nolint:tagliatelle // The API's name.
		StopSequence *string `json:"stop_sequence"` //nolint:tagliatelle // The API's name.
	}
	messageStop struct {
		Type string `json:"type"`
	}
)

// stream writes the events of a streamed answer of model whose text is
// answer, in two pieces.
func stream(writer io.Writer, model, answer string) {
	half := len(answer) / 2 //nolint:mnd // Two pieces.

	events := []struct {
		kind string
		data any
	}{
		{"message_start", messageStart{Type: "message_start", Message: startMessage{
			ID: "msg_test", Type: "message", Role: "assistant", Model: model, Content: []string{}, StopReason: nil,
			StopSequence: nil, Usage: usage{InputTokens: 1, OutputTokens: 1},
		}}},
		{"content_block_start", blockStart{
			Type: "content_block_start", Index: 0, ContentBlock: textBlock{Type: textType, Text: ""},
		}},
		{deltaType, blockDelta{Type: deltaType, Index: 0, Delta: textPiece{Type: "text_delta", Text: answer[:half]}}},
		{deltaType, blockDelta{Type: deltaType, Index: 0, Delta: textPiece{Type: "text_delta", Text: answer[half:]}}},
		{"content_block_stop", blockStop{Type: "content_block_stop", Index: 0}},
		{"message_delta", messageDelta{
			Type: "message_delta", Delta: stopDelta{StopReason: "end_turn", StopSequence: nil},
			Usage: usage{InputTokens: 0, OutputTokens: 1},
		}},
		{"message_stop", messageStop{Type: "message_stop"}},
	}

	for _, each := range events {
		data, err := json.Marshal(each.data)
		if err != nil {
			return
		}

		if _, err := fmt.Fprintf(writer, "event: %s\ndata: %s\n\n", each.kind, data); err != nil {
			return
		}
	}
}
