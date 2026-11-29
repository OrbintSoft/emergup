// SPDX-License-Identifier: GPL-3.0-or-later

package ai

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2"

	"github.com/OrbintSoft/emergup/internal/ui"
)

// maxTokens is the most an answer of the API may hold: its answers are
// streamed, so a long one is no timeout.
const maxTokens = 64000

// API is the backend that calls the Anthropic API from emergup itself, as
// the invoking user: Client holds that user's credentials, as the SDK finds
// them. Model answers, thinking as much as Effort says.
type API struct {
	Client anthropic.Client
	Model  string
	// Effort is one of low, medium, high, xhigh and max.
	Effort string
	// Printer shows the answers, and keeps them in the log.
	Printer ui.Printer
}

// Name implements Backend: the model that answers.
func (a API) Name() string {
	return a.Model
}

// Explain implements Backend: the answer is shown as it arrives, the
// model's reasoning not.
func (a API) Explain(ctx context.Context, conversation *Conversation, request Request) error {
	_, err := a.send(ctx, conversation, request, a.Printer)

	return err
}

// Answer implements Backend: the answer of Explain's request, shown to
// nobody.
func (a API) Answer(ctx context.Context, conversation *Conversation, request Request) (string, error) {
	quiet := a.Printer
	quiet.Out, quiet.Log = io.Discard, nil

	return a.send(ctx, conversation, request, quiet)
}

// send sends request after the messages of conversation, showing each
// piece of text of the answer with printer, and returns its text; the
// request and its answer join the conversation. A request the API's safety
// classifiers decline is served by a fallback model the API chooses.
func (a API) send(ctx context.Context, conversation *Conversation, request Request, printer ui.Printer,
) (string, error) {
	messages := append(slices.Clip(conversation.messages),
		anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock(request.Text())))

	//nolint:exhaustruct_v5 // The SDK's optional parameters keep the API's defaults.
	stream := a.Client.Beta.Messages.NewStreaming(ctx, anthropic.BetaMessageNewParams{
		Model:     a.Model,
		MaxTokens: maxTokens,
		Messages:  messages,
		//nolint:exhaustruct_v5 // Only the effort; the rest keep the API's defaults.
		OutputConfig: anthropic.BetaOutputConfigParam{Effort: anthropic.BetaOutputConfigEffort(a.Effort)},
		Fallbacks:    anthropic.BetaFallbacksParamOfDefault(),
		Betas:        []anthropic.AnthropicBeta{anthropic.AnthropicBetaServerSideFallback2026_07_01},
	})

	defer func() { _ = stream.Close() }()

	var (
		answer anthropic.BetaMessage
		shown  textShown
	)

	for stream.Next() {
		event := stream.Current()
		if err := answer.Accumulate(event); err != nil {
			return "", fmt.Errorf("%w from %s: %w", errNoAnswer, a.Name(), err)
		}

		if delta, isDelta := event.AsAny().(anthropic.BetaRawContentBlockDeltaEvent); isDelta {
			if text, isText := delta.Delta.AsAny().(anthropic.BetaTextDelta); isText {
				shown.show(printer, text.Text)
			}
		}
	}

	shown.end(printer)

	if err := stream.Err(); err != nil {
		return "", fmt.Errorf("%w from %s: %w", errNoAnswer, a.Name(), apiFailure(err))
	}

	if answer.StopReason == anthropic.BetaStopReasonRefusal {
		return "", fmt.Errorf("%w from %s: the API declined the request%s", errNoAnswer, a.Name(),
			category(answer.StopDetails.Category))
	}

	messages = append(messages, answer.ToParam())
	conversation.messages, conversation.Started = messages, true

	return textOf(answer), nil
}

// textShown is the text of an answer shown so far.
type textShown struct {
	any  bool
	last byte
}

// show shows piece, a piece of text of the answer, with printer.
func (s *textShown) show(printer ui.Printer, piece string) {
	if piece == "" {
		return
	}

	printer.Text(piece)
	s.any, s.last = true, piece[len(piece)-1]
}

// end ends the text shown with a newline, when it has none.
func (s *textShown) end(printer ui.Printer) {
	if s.any && s.last != '\n' {
		printer.Text("\n")
	}
}

// textOf returns the text of the answer, without its reasoning.
func textOf(answer anthropic.BetaMessage) string {
	var text strings.Builder

	for _, block := range answer.Content {
		if each, isText := block.AsAny().(anthropic.BetaTextBlock); isText {
			text.WriteString(each.Text)
		}
	}

	return text.String()
}

// category returns the category of a refusal, in brackets, or nothing when
// it has none.
func category(category anthropic.BetaRefusalStopDetailsCategory) string {
	if category == "" {
		return ""
	}

	return " (" + string(category) + ")"
}

// statusError is an error the API answered with: what it said, and its
// status.
type statusError struct {
	said   string
	status int
}

func (e statusError) Error() string {
	return fmt.Sprintf("%s (status %d)", e.said, e.status)
}

// apiFailure returns err, the failure of a request, as the user reads it:
// what the API said and its status, for an error it answered with.
func apiFailure(err error) error {
	var failed *anthropic.Error
	if !errors.As(err, &failed) {
		return err
	}

	said := failed.Message
	if said == "" {
		said = http.StatusText(failed.StatusCode)
	}

	return statusError{said: said, status: failed.StatusCode}
}
