// SPDX-License-Identifier: GPL-3.0-or-later

// Package ai sends emergup's requests to an AI backend, which answers them
// as the invoking user. Before a request is sent, the user is shown what it
// holds and asked whether to send it.
package ai

import (
	"context"
	"crypto/rand"
	_ "embed" // The instructions to the AI are files of their own.
	"fmt"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2"

	"github.com/OrbintSoft/emergup/internal/ui"
)

// explainFailure is what emergup asks of the AI about a failed step.
//
//go:embed explain-failure.txt
var explainFailure string

// explainNews is what emergup asks of the AI about the unread news items.
//
//go:embed explain-news.txt
var explainNews string

// explainUpdate and explainDepclean are what emergup asks of the AI about
// what the update and the depclean would do.
var (
	//go:embed explain-update.txt
	explainUpdate string
	//go:embed explain-depclean.txt
	explainDepclean string
)

// investigateFailure is what emergup asks of the AI that investigates a
// failed step.
//
//go:embed investigate-failure.txt
var investigateFailure string

// proposeNews is what emergup asks of the AI about the news items just
// read: the commands they need.
//
//go:embed propose-news.txt
var proposeNews string

// explainConfig, investigateConfig and mergeConfig are what emergup asks of
// the AI about a configuration file and its update: an explanation, an
// investigation, and the two merged.
var (
	//go:embed explain-config.txt
	explainConfig string
	//go:embed investigate-config.txt
	investigateConfig string
	//go:embed merge-config.txt
	mergeConfig string
)

// explainKernel is what emergup asks of the AI about the kernel an upgrade
// would build.
//
//go:embed explain-kernel.txt
var explainKernel string

// Part is one part of a request: what it is, and its text.
type Part struct {
	Title string
	Text  string
}

// Request is what emergup asks a backend: its own instructions, then the
// parts the answer is about.
type Request struct {
	Instructions string
	Parts        []Part
}

// Text returns the request as a backend reads it: the instructions, then
// each part under its title.
func (r Request) Text() string {
	var text strings.Builder

	text.WriteString(withNewline(r.Instructions))

	for _, part := range r.Parts {
		text.WriteString("\n## " + part.Title + "\n\n")
		text.WriteString(withNewline(part.Text))
	}

	return text.String()
}

// ExplainFailure returns the request to explain a failed step from parts,
// such as its failure report and the profile of the system.
func ExplainFailure(parts ...Part) Request {
	return Request{Instructions: explainFailure, Parts: parts}
}

// ExplainNews returns the request to explain the unread news items from
// parts, a part for each item, and the profile of the system.
func ExplainNews(parts ...Part) Request {
	return Request{Instructions: explainNews, Parts: parts}
}

// ExplainUpdate returns the request to explain what the update would do,
// from parts, such as emerge's command line and what its --pretend shows,
// and the profile of the system.
func ExplainUpdate(parts ...Part) Request {
	return Request{Instructions: explainUpdate, Parts: parts}
}

// ExplainDepclean returns the request to explain what the depclean would
// remove, from parts, as ExplainUpdate's.
func ExplainDepclean(parts ...Part) Request {
	return Request{Instructions: explainDepclean, Parts: parts}
}

// InvestigateFailure returns the request to investigate a failed step from
// parts, such as its failure report, where its files are and the profile
// of the system.
func InvestigateFailure(parts ...Part) Request {
	return Request{Instructions: investigateFailure, Parts: parts}
}

// ProposeNews returns the request for the commands the news items just
// read need before the update, from parts, a part for each item, and the
// profile of the system.
func ProposeNews(parts ...Part) Request {
	return Request{Instructions: proposeNews, Parts: parts}
}

// ExplainConfig returns the request to explain a configuration file's
// update from parts, such as the file, its update and their base, and the
// profile of the system.
func ExplainConfig(parts ...Part) Request {
	return Request{Instructions: explainConfig, Parts: parts}
}

// InvestigateConfig returns the request to investigate a configuration
// file's update from parts, as ExplainConfig's.
func InvestigateConfig(parts ...Part) Request {
	return Request{Instructions: investigateConfig, Parts: parts}
}

// MergeConfig returns the request for a configuration file merged with its
// update from parts, as ExplainConfig's.
func MergeConfig(parts ...Part) Request {
	return Request{Instructions: mergeConfig, Parts: parts}
}

// ExplainKernel returns the request to explain what is new in the kernel
// an upgrade would build from parts, such as the running kernel, the newer
// tree, their packages and the running configuration, and the profile of
// the system.
func ExplainKernel(parts ...Part) Request {
	return Request{Instructions: explainKernel, Parts: parts}
}

// Backend answers requests.
type Backend interface {
	// Name names it to the user, as the question before a request does.
	Name() string
	// Explain sends request in conversation, and shows the answer, and
	// keeps it in the log, as it arrives.
	Explain(ctx context.Context, conversation *Conversation, request Request) error
	// Answer sends request in conversation and returns the answer, which
	// it shows to nobody.
	Answer(ctx context.Context, conversation *Conversation, request Request) (string, error)
}

// Conversation is the conversation of one question, which its AI actions
// share: a backend that keeps conversations goes on with it from one
// request to the next.
type Conversation struct {
	// ID names it to the backend.
	ID string
	// Started reports whether the backend has started it.
	Started bool
	// messages are the messages of the conversation so far, for a backend
	// that keeps them in emergup's memory, the API.
	messages []anthropic.BetaMessageParam
}

// NewConversation returns a conversation not started yet, named by a new
// random UUID.
func NewConversation() *Conversation {
	random := make([]byte, uuidBytes)
	_, _ = rand.Read(random) // It never fails.

	random[6] = random[6]&versionMask | version4
	random[8] = random[8]&variantMask | variantRFC

	return &Conversation{
		ID:       fmt.Sprintf("%x-%x-%x-%x-%x", random[0:4], random[4:6], random[6:8], random[8:10], random[10:]),
		Started:  false,
		messages: nil,
	}
}

// What makes random bytes a random UUID: its 16 bytes, the version 4 in the
// high bits of the seventh, the variant of RFC 9562 in those of the ninth.
const (
	uuidBytes   = 16
	versionMask = 0x0f
	version4    = 0x40
	variantMask = 0x3f
	variantRFC  = 0x80
)

// Chatter is a backend that also opens an interactive chat, going on with
// a conversation.
type Chatter interface {
	Backend

	// Chat opens the chat, and returns when it ends.
	Chat(ctx context.Context, conversation *Conversation) error
}

// Chat opens a chat with backend in conversation. When nothing was sent in
// it yet, it first sends request, once the user agrees, as Ask does; with
// nothing sent, there is no chat.
func Chat(ctx context.Context, menu ui.Menu, backend Chatter, conversation *Conversation, request Request,
	extras Extras,
) error {
	if !conversation.Started {
		if err := Ask(ctx, menu, backend, conversation, request, extras); err != nil || !conversation.Started {
			return err
		}
	}

	return backend.Chat(ctx, conversation) //nolint:wrapcheck // A backend's error says what failed already.
}

// Ask shows on menu what request holds and asks whether to send it to
// backend, with extras to add; once the user says to, it sends it, the
// answer shown as it arrives. A request the user does not send is no
// error; Ctrl-C or the end of the input at the question is ui.ErrAborted.
func Ask(ctx context.Context, menu ui.Menu, backend Backend, conversation *Conversation, request Request,
	extras Extras,
) error {
	request, send, err := Confirm(ctx, menu, backend.Name(), request, extras)
	if err != nil || !send {
		return err
	}

	menu.Printer.Info("The answer of " + backend.Name() + ":")

	return backend.Explain(ctx, conversation, request) //nolint:wrapcheck // A backend's error says what failed already.
}

// withNewline returns text ending with exactly one newline.
func withNewline(text string) string {
	return strings.TrimRight(text, "\n") + "\n"
}
