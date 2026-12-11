// SPDX-License-Identifier: GPL-3.0-or-later

// Command emergup-test-api is a fake of the Anthropic API for the
// integration tests of emergup. It answers every request to /v1/messages
// with the event stream of a streamed answer: for a request for commands,
// the proposal a test has installed, when there is one, and otherwise an
// explanation. A request with tools is a turn of an investigation: the
// first uses four of them, one of which is refused; the next, once their
// results come, answers with the finding a test has installed. It records
// each request, one JSON object a line, so that a test can tell what
// emergup sent.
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
	findingFile  = "/usr/local/share/emergup-test/finding.json"
	proposing    = "Answer with one JSON object and nothing else"
	whereReport  = "## Where the failure report is\n\n"
	explanation  = "The compile phase of emergup-test/upgrade-1.2 dies: this version does not build.\n"
	// fileMode is the mode of the files the fake writes.
	fileMode = 0o600
)

// request is what the fake reads of a request.
type request struct {
	Model        string `json:"model"`
	OutputConfig struct {
		Effort     string `json:"effort"`
		TaskBudget struct {
			Total int `json:"total"`
		} `json:"task_budget"` //nolint:tagliatelle // The API's name.
	} `json:"output_config"` //nolint:tagliatelle // The API's name.
	Tools    []json.RawMessage `json:"tools"`
	Messages []struct {
		Role    string         `json:"role"`
		Content []contentBlock `json:"content"`
	} `json:"messages"`
}

// contentBlock is a block of a message: text, or the result of a tool's
// use, with its own blocks of text.
type contentBlock struct {
	Type      string `json:"type"`
	Text      string `json:"text"`
	ToolUseID string `json:"tool_use_id"` //nolint:tagliatelle // The API's name.
	IsError   bool   `json:"is_error"`    //nolint:tagliatelle // The API's name.
	Content   []struct {
		Text string `json:"text"`
	} `json:"content"`
}

// record is what the fake records of a request: its credentials, its
// model, its effort and task budget, how many tools and messages it has,
// the text of the last message, and the results of tools it holds.
type record struct {
	Authorization string       `json:"authorization"`
	Model         string       `json:"model"`
	Effort        string       `json:"effort"`
	TaskBudget    int          `json:"task_budget"` //nolint:tagliatelle // As the API names it.
	Tools         int          `json:"tools"`
	Messages      int          `json:"messages"`
	Text          string       `json:"text"`
	ToolResults   []toolResult `json:"tool_results"` //nolint:tagliatelle // As the API names them.
}

// toolResult is what the fake records of the result of a tool's use.
type toolResult struct {
	ID      string `json:"id"`
	Text    string `json:"text"`
	IsError bool   `json:"is_error"` //nolint:tagliatelle // As the API names it.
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

	//nolint:gosec // The /tmp of the test's own container.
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

	text, results := lastText(asked), lastResults(asked)
	if err := keep(record{
		Authorization: got.Header.Get("Authorization"), Model: asked.Model, Effort: asked.OutputConfig.Effort,
		TaskBudget: asked.OutputConfig.TaskBudget.Total, Tools: len(asked.Tools), Messages: len(asked.Messages),
		Text: text, ToolResults: results,
	}); err != nil {
		http.Error(writer, err.Error(), http.StatusInternalServerError)

		return
	}

	blocks, stopReason, err := answerOf(asked, text, results)
	if err != nil {
		http.Error(writer, err.Error(), http.StatusInternalServerError)

		return
	}

	writer.Header().Set("Content-Type", "text/event-stream")
	stream(writer, asked.Model, blocks, stopReason)
}

// answerOf returns the blocks of the answer to asked, whose last message
// has text and results, and why it stops.
func answerOf(asked request, text string, results []toolResult) ([]block, string, error) {
	switch {
	case len(asked.Tools) > 0 && len(results) == 0:
		return toolUses(reportOf(asked)), "tool_use", nil
	case len(asked.Tools) > 0:
		finding, err := installed(findingFile, explanation)

		return []block{{text: finding, tool: "", id: "", input: ""}}, endTurn, err
	case strings.Contains(text, proposing):
		proposal, err := installed(proposalFile, explanation)

		return []block{{text: proposal, tool: "", id: "", input: ""}}, endTurn, err
	}

	return []block{{text: explanation, tool: "", id: "", input: ""}}, endTurn, nil
}

// endTurn is why an answer that is no use of tools stops.
const endTurn = "end_turn"

// installed returns the content of the file a test has installed at path,
// or otherwise.
func installed(path, otherwise string) (string, error) {
	content, err := os.ReadFile(path) //nolint:gosec // One of the fake's own files, which tests install.
	if errors.Is(err, os.ErrNotExist) {
		return otherwise, nil
	}

	if err != nil {
		return "", fmt.Errorf("reading %s: %w", path, err)
	}

	return string(content), nil
}

// toolUses returns the uses of tools of the first turn of an
// investigation, about the failure report at report: run emerge --info,
// list the report, read make.conf, and read /etc/shadow, which is refused.
func toolUses(report string) []block {
	listing, _ := json.Marshal(map[string]string{"directory": report}) //nolint:errchkjson // A map of strings.

	return []block{
		{text: "", tool: "run_command", id: "toolu_1", input: `{"command": ["emerge", "--info"]}`},
		{text: "", tool: "list_files", id: "toolu_2", input: string(listing)},
		{text: "", tool: "read_file", id: "toolu_3", input: `{"path": "/etc/portage/make.conf", "limit": 5}`},
		{text: "", tool: "read_file", id: "toolu_4", input: `{"path": "/etc/shadow"}`},
	}
}

// reportOf returns where the failure report of the request of asked is,
// as its first message says.
func reportOf(asked request) string {
	if len(asked.Messages) == 0 {
		return ""
	}

	for _, each := range asked.Messages[0].Content {
		if _, after, found := strings.Cut(each.Text, whereReport); found {
			report, _, _ := strings.Cut(after, "\n")

			return report
		}
	}

	return ""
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

// lastResults returns the results of tools of the last message of asked.
func lastResults(asked request) []toolResult {
	if len(asked.Messages) == 0 {
		return nil
	}

	var results []toolResult

	for _, block := range asked.Messages[len(asked.Messages)-1].Content {
		if block.Type != "tool_result" {
			continue
		}

		var text strings.Builder
		for _, each := range block.Content {
			text.WriteString(each.Text)
		}

		results = append(results, toolResult{ID: block.ToolUseID, Text: text.String(), IsError: block.IsError})
	}

	return results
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

// The types of the content blocks and of the event of a piece of a block.
const (
	textType  = "text"
	deltaType = "content_block_delta"
	startType = "content_block_start"
)

// block is a block of an answer: text, or, when tool names one, its use,
// id, with input, JSON.
type block struct {
	text, tool, id, input string
}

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
		Type         string `json:"type"`
		Index        int    `json:"index"`
		ContentBlock any    `json:"content_block"` //nolint:tagliatelle // The API's name.
	}
	textBlock struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	toolUseBlock struct {
		Type  string   `json:"type"`
		ID    string   `json:"id"`
		Name  string   `json:"name"`
		Input struct{} `json:"input"`
	}
	blockDelta struct {
		Type  string `json:"type"`
		Index int    `json:"index"`
		Delta any    `json:"delta"`
	}
	textPiece struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	inputPiece struct {
		Type        string `json:"type"`
		PartialJSON string `json:"partial_json"` //nolint:tagliatelle // The API's name.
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

// event is an event of a streamed answer: its kind, and its data.
type event struct {
	kind string
	data any
}

// stream writes the events of a streamed answer of model made of blocks,
// which stops for stopReason: the text of a block in two pieces, the input
// of a use of a tool in one.
func stream(writer io.Writer, model string, blocks []block, stopReason string) {
	// A start, the events of each block, a delta and a stop.
	events := make([]event, 0, 3+4*len(blocks)) //nolint:mnd // As counted.
	events = append(events, event{"message_start", messageStart{Type: "message_start", Message: startMessage{
		ID: "msg_test", Type: "message", Role: "assistant", Model: model, Content: []string{}, StopReason: nil,
		StopSequence: nil, Usage: usage{InputTokens: 1, OutputTokens: 1},
	}}})

	for index, each := range blocks {
		events = append(events, blockEvents(index, each)...)
	}

	events = append(events,
		event{"message_delta", messageDelta{
			Type: "message_delta", Delta: stopDelta{StopReason: stopReason, StopSequence: nil},
			Usage: usage{InputTokens: 0, OutputTokens: 1},
		}},
		event{"message_stop", messageStop{Type: "message_stop"}})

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

// blockEvents returns the events of the block at index of an answer.
func blockEvents(index int, each block) []event {
	stop := event{"content_block_stop", blockStop{Type: "content_block_stop", Index: index}}

	if each.tool != "" {
		return []event{
			{startType, blockStart{
				Type: startType, Index: index,
				ContentBlock: toolUseBlock{Type: "tool_use", ID: each.id, Name: each.tool, Input: struct{}{}},
			}},
			{deltaType, blockDelta{
				Type: deltaType, Index: index, Delta: inputPiece{Type: "input_json_delta", PartialJSON: each.input},
			}},
			stop,
		}
	}

	half := len(each.text) / 2 //nolint:mnd // Two pieces.

	return []event{
		{startType, blockStart{
			Type: startType, Index: index, ContentBlock: textBlock{Type: textType, Text: ""},
		}},
		{deltaType, blockDelta{Type: deltaType, Index: index, Delta: textPiece{Type: "text_delta", Text: each.text[:half]}}},
		{deltaType, blockDelta{Type: deltaType, Index: index, Delta: textPiece{Type: "text_delta", Text: each.text[half:]}}},
		stop,
	}
}
