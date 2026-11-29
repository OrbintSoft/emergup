// SPDX-License-Identifier: GPL-3.0-or-later

package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"

	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/ui"
)

// errNoResult is the error of a request Claude Code ended without
// answering.
var errNoResult = errors.New("it ended without one")

// ClaudeCode is the backend that runs Claude Code as the invoking user, in
// Dir: Claude Code keeps its sessions for the directory it runs in, so the
// requests and the chats of a conversation run in the same one.
type ClaudeCode struct {
	// Runner runs Claude Code; it never runs it as root.
	Runner runner.Runner
	// Args holds its program, then its first arguments.
	Args []string
	// Dir is the directory it runs in.
	Dir string
	// Printer shows the answers, and keeps them in the log.
	Printer ui.Printer
}

// Name implements Backend: the name of the program.
func (c ClaudeCode) Name() string {
	return path.Base(c.Args[0])
}

// Explain implements Backend: one request without tools, in the session of
// conversation, started by the first one. Claude Code writes events, from
// which each piece of the answer is shown as it arrives.
func (c ClaudeCode) Explain(ctx context.Context, conversation *Conversation, request Request) error {
	_, err := c.send(ctx, conversation, request, c.Printer, noTools(), nil)

	return err
}

// Answer implements Backend: the request of Explain, whose answer is the
// text of the result event, the pieces of text shown to nobody.
func (c ClaudeCode) Answer(ctx context.Context, conversation *Conversation, request Request) (string, error) {
	return c.send(ctx, conversation, request, c.quiet(), noTools(), nil)
}

// noTools are the options of a request without tools.
func noTools() []string {
	return []string{"--tools", ""}
}

// Chat implements Chatter: Claude Code on the terminal, going on with the
// session of conversation.
func (c ClaudeCode) Chat(ctx context.Context, conversation *Conversation) error {
	result, err := c.Runner.Run(ctx, runner.Command{
		Args: slices.Concat(c.Args, []string{"--resume", conversation.ID}), Mode: runner.Terminal, Root: false,
		Env: nil, Watch: nil, Into: nil, Stdin: nil, Dir: c.Dir,
	})

	switch {
	case err != nil:
		return fmt.Errorf("the chat with %s: %w", c.Name(), err)
	case result.ExitCode != 0:
		return exitedError{command: "the chat with " + c.Name(), code: result.ExitCode}
	}

	return nil
}

// quiet returns c's printer, writing nowhere.
func (c ClaudeCode) quiet() ui.Printer {
	quiet := c.Printer
	quiet.Out, quiet.Log = io.Discard, nil

	return quiet
}

// send sends request in the session of conversation, with the options
// tools that say which tools Claude Code may use, showing each piece of
// text of the answer with printer and, when activity is set, each tool it
// uses; it returns the text of the result. One that reaches its budget is
// errBudgetReached.
func (c ClaudeCode) send(ctx context.Context, conversation *Conversation, request Request, printer ui.Printer,
	tools []string, activity *toolActivity,
) (string, error) {
	session := []string{"--session-id", conversation.ID}
	if conversation.Started {
		session = []string{"--resume", conversation.ID}
	}

	args := slices.Concat(c.Args, []string{
		"-p", "--output-format", "stream-json", "--include-partial-messages", "--verbose",
	}, tools, session)

	answer := &streamDecoder{
		printer: printer, activity: activity, partial: nil, shown: false, last: 0, inSession: false, ended: false,
		failure: "", result: "", budgetReached: false,
	}

	result, err := c.Runner.Run(ctx, runner.Command{
		Args: args, Mode: runner.Save, Root: false, Env: nil, Watch: nil, Into: answer,
		Stdin: strings.NewReader(request.Text()), Dir: c.Dir,
	})

	answer.finish()

	if answer.inSession {
		conversation.Started = true
	}

	switch {
	case err != nil:
		return "", fmt.Errorf("%w from %s: %w", errNoAnswer, c.Name(), err)
	case answer.budgetReached:
		return "", fmt.Errorf("%w from %s: %w", errNoAnswer, c.Name(), errBudgetReached)
	case answer.failure != "":
		return "", fmt.Errorf("%w from %s: %s", errNoAnswer, c.Name(), answer.failure)
	case result.ExitCode != 0:
		return "", fmt.Errorf("%w from %s: it exited with status %d", errNoAnswer, c.Name(), result.ExitCode)
	case !answer.ended:
		return "", fmt.Errorf("%w from %s: %w", errNoAnswer, c.Name(), errNoResult)
	}

	return answer.result, nil
}

// streamDecoder reads the events Claude Code writes, one JSON object on
// each line, and shows the pieces of text of the answer as they arrive and,
// with activity, each tool Claude Code uses.
type streamDecoder struct {
	printer  ui.Printer
	activity *toolActivity
	// partial is the start of a line not ended yet.
	partial []byte
	// shown is the text shown so far, last its last character.
	shown bool
	last  byte
	// inSession is whether an event named the session: Claude Code has
	// started it.
	inSession bool
	// ended is whether the last event, the result, came; failure is what
	// it says went wrong, if anything, and result its text.
	ended   bool
	failure string
	result  string
	// budgetReached is whether the result says the request reached the
	// most it may spend.
	budgetReached bool
}

// event is what an event of Claude Code holds that the decoder reads.
type event struct {
	Type      string `json:"type"`
	SessionID string `json:"session_id"` //nolint:tagliatelle // Claude Code's name.
	Event     struct {
		Type  string `json:"type"`
		Delta struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"delta"`
	} `json:"event"`
	Message struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
	IsError bool   `json:"is_error"` //nolint:tagliatelle // Claude Code's name.
	Result  string `json:"result"`
	Subtype string `json:"subtype"`
}

// Write implements io.Writer: it reads each line that data ends.
func (d *streamDecoder) Write(data []byte) (int, error) {
	d.partial = append(d.partial, data...)

	for {
		end := bytes.IndexByte(d.partial, '\n')
		if end < 0 {
			return len(data), nil
		}

		d.read(d.partial[:end])
		d.partial = d.partial[end+1:]
	}
}

// finish reads the last line, when it has no newline, and ends the text
// shown with one.
func (d *streamDecoder) finish() {
	if len(d.partial) > 0 {
		d.read(d.partial)
		d.partial = nil
	}

	if d.shown && d.last != '\n' {
		d.printer.Text("\n")
	}
}

// read reads the event of line; a line that is no event is left aside.
func (d *streamDecoder) read(line []byte) {
	var got event
	if json.Unmarshal(line, &got) != nil {
		return
	}

	if got.SessionID != "" {
		d.inSession = true
	}

	switch got.Type {
	case "stream_event":
		d.show(got)
	case "assistant", "user":
		if d.activity != nil {
			d.activity.read(got.Type, got.Message.Content)
		}
	case "result":
		d.ended, d.result = true, got.Result
		d.budgetReached = got.Subtype == budgetReached

		if got.IsError {
			d.failure = cmpOr(got.Result, got.Subtype)
		}
	}
}

// show shows the piece of text of the answer that got, a stream event,
// holds, if any.
func (d *streamDecoder) show(got event) {
	delta := got.Event.Delta
	if got.Event.Type != "content_block_delta" || delta.Type != "text_delta" || delta.Text == "" {
		return
	}

	d.printer.Text(delta.Text)
	d.shown, d.last = true, delta.Text[len(delta.Text)-1]
}

// cmpOr returns the first of values that is not empty.
func cmpOr(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}

	return ""
}
