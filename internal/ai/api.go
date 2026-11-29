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

	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/ui"
)

// maxTokens is the most an answer of the API may hold: its answers are
// streamed, so a long one is no timeout.
const maxTokens = 64000

// maxTurns is the most turns an investigation takes: the requests it
// sends, each answered with the tools the model uses, or with its answer.
const maxTurns = 50

// minTaskBudget is the least task budget the API takes, in tokens.
const minTaskBudget = 20000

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
	// Runner runs the commands of an investigation, as the invoking user,
	// in Dir, emergup's state directory, whose files it reads too.
	Runner runner.Runner
	Dir    string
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
	return a.send(ctx, conversation, request, a.quiet())
}

// Investigate implements Investigator: request, with the tools of emergup,
// which read the files of Dir and of limits' directories, and run limits'
// commands with Runner, in Dir. Each use is shown once done; the text of
// the turns, to nobody. It ends with the answer, after maxTurns, or once
// the turns have read and written limits.Tokens as the task budget counts
// them: the input not read from the cache, and the output. Only an
// investigation that ends with its answer joins the conversation.
func (a API) Investigate(ctx context.Context, conversation *Conversation, request Request, limits Limits,
) (string, error) {
	params, err := a.investigationParams(limits)
	if err != nil {
		return "", err
	}

	tools := newInvestigationTools(a.Runner, a.Dir, limits)
	spent := int64(0)

	messages := append(slices.Clip(conversation.messages), userMessage(request))

	for turn := 1; ; turn++ {
		params.Messages = messages

		answer, err := a.turn(ctx, params, a.quiet())
		if err != nil {
			return "", err
		}

		messages = append(messages, answer.ToParam())
		spent += answer.Usage.InputTokens + answer.Usage.CacheCreationInputTokens + answer.Usage.OutputTokens

		if answer.StopReason != anthropic.BetaStopReasonToolUse {
			if answer.StopReason == anthropic.BetaStopReasonMaxTokens {
				return "", fmt.Errorf("%w from %s: the answer was cut at the most tokens one answer may have",
					errNoAnswer, a.Name())
			}

			conversation.messages, conversation.Started = messages, true

			return textOf(answer), nil
		}

		results, err := a.useTools(ctx, tools, answer)
		if err != nil {
			return "", err
		}

		messages = append(messages, anthropic.NewBetaUserMessage(results...))

		if err := a.limitReached(limits, spent, turn); err != nil {
			return "", err
		}
	}
}

// Spending implements Investigator: limits.Tokens, in maxTurns turns.
func (a API) Spending(limits Limits) string {
	if limits.Tokens > 0 {
		return fmt.Sprintf("read and write at most %d tokens, in at most %d turns", limits.Tokens, maxTurns)
	}

	return fmt.Sprintf("read and write with no limit of tokens, in at most %d turns", maxTurns)
}

// investigationParams returns the parameters of the turns of an
// investigation within limits: what the model is told of the tools, the
// tools, the history cached, and the task budget, from limits.Tokens when
// the API takes it, the same in each turn, as the cache needs.
func (a API) investigationParams(limits Limits) (anthropic.BetaMessageNewParams, error) {
	tools, err := toolDefinitions()
	if err != nil {
		return anthropic.BetaMessageNewParams{}, err
	}

	params := a.params(nil)
	//nolint:exhaustruct_v5 // Text alone.
	params.System = []anthropic.BetaTextBlockParam{{Text: investigationSystem(a.Dir, limits)}}
	params.Tools = tools
	params.CacheControl = anthropic.NewBetaCacheControlEphemeralParam()

	if limits.Tokens >= minTaskBudget {
		//nolint:exhaustruct_v5 // The total alone: the API counts what remains.
		params.OutputConfig.TaskBudget = anthropic.BetaTokenTaskBudgetParam{Total: int64(limits.Tokens)}
		params.Betas = append(params.Betas, anthropic.AnthropicBetaTaskBudgets2026_03_13)
	}

	return params, nil
}

// useTools does, in order, the uses of the tools that answer asks for,
// showing each once done, and returns their results.
func (a API) useTools(ctx context.Context, tools investigationTools, answer anthropic.BetaMessage,
) ([]anthropic.BetaContentBlockParamUnion, error) {
	results := make([]anthropic.BetaContentBlockParamUnion, 0, len(answer.Content))

	for _, block := range answer.Content {
		if block.Type != "tool_use" {
			continue
		}

		used, err := tools.use(ctx, block.Name, block.Input)
		if err != nil {
			return nil, err
		}

		showUse(a.Printer, a.Name(), used.action, used.refused)
		results = append(results, anthropic.NewBetaToolResultBlock(block.ID, used.text, used.failed))
	}

	return results, nil
}

// limitReached returns the error of an investigation within limits that
// has spent tokens in turns, and may go on no more.
func (a API) limitReached(limits Limits, spent int64, turns int) error {
	switch {
	case limits.Tokens > 0 && spent >= int64(limits.Tokens):
		return fmt.Errorf("%w from %s: it reached the most tokens of an investigation, %d, which [ai.investigation] "+
			"tokens sets", errNoAnswer, a.Name(), limits.Tokens)
	case turns >= maxTurns:
		return fmt.Errorf("%w from %s: it took the most turns of an investigation, %d, without an answer", errNoAnswer,
			a.Name(), maxTurns)
	}

	return nil
}

// quiet returns the printer of the answers shown to nobody.
func (a API) quiet() ui.Printer {
	quiet := a.Printer
	quiet.Out, quiet.Log = io.Discard, nil

	return quiet
}

// send sends request after the messages of conversation, showing each
// piece of text of the answer with printer, and returns its text; the
// request and its answer join the conversation.
func (a API) send(ctx context.Context, conversation *Conversation, request Request, printer ui.Printer,
) (string, error) {
	messages := append(slices.Clip(conversation.messages), userMessage(request))

	answer, err := a.turn(ctx, a.params(messages), printer)
	if err != nil {
		return "", err
	}

	messages = append(messages, answer.ToParam())
	conversation.messages, conversation.Started = messages, true

	return textOf(answer), nil
}

// userMessage returns the message of request, from the user.
func userMessage(request Request) anthropic.BetaMessageParam {
	return anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock(request.Text()))
}

// params returns the parameters of a request of messages. A request the
// API's safety classifiers decline is served by a fallback model the API
// chooses.
func (a API) params(messages []anthropic.BetaMessageParam) anthropic.BetaMessageNewParams {
	//nolint:exhaustruct_v5 // The SDK's optional parameters keep the API's defaults.
	return anthropic.BetaMessageNewParams{
		Model:     a.Model,
		MaxTokens: maxTokens,
		Messages:  messages,
		//nolint:exhaustruct_v5 // Only the effort; the rest keep the API's defaults.
		OutputConfig: anthropic.BetaOutputConfigParam{Effort: anthropic.BetaOutputConfigEffort(a.Effort)},
		Fallbacks:    anthropic.BetaFallbacksParamOfDefault(),
		Betas:        []anthropic.AnthropicBeta{anthropic.AnthropicBetaServerSideFallback2026_07_01},
	}
}

// turn sends the request of params, showing each piece of text of its
// answer with printer, and returns the answer: an error when the API
// declined it.
func (a API) turn(ctx context.Context, params anthropic.BetaMessageNewParams, printer ui.Printer,
) (anthropic.BetaMessage, error) {
	stream := a.Client.Beta.Messages.NewStreaming(ctx, params)

	defer func() { _ = stream.Close() }()

	var (
		answer anthropic.BetaMessage
		shown  textShown
	)

	for stream.Next() {
		event := stream.Current()
		if err := answer.Accumulate(event); err != nil {
			return answer, fmt.Errorf("%w from %s: %w", errNoAnswer, a.Name(), err)
		}

		if delta, isDelta := event.AsAny().(anthropic.BetaRawContentBlockDeltaEvent); isDelta {
			if text, isText := delta.Delta.AsAny().(anthropic.BetaTextDelta); isText {
				shown.show(printer, text.Text)
			}
		}
	}

	shown.end(printer)

	if err := stream.Err(); err != nil {
		return answer, fmt.Errorf("%w from %s: %w", errNoAnswer, a.Name(), apiFailure(err))
	}

	if answer.StopReason == anthropic.BetaStopReasonRefusal {
		return answer, fmt.Errorf("%w from %s: the API declined the request%s", errNoAnswer, a.Name(),
			category(answer.StopDetails.Category))
	}

	return answer, nil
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
