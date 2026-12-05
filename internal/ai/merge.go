// SPDX-License-Identifier: GPL-3.0-or-later

package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/OrbintSoft/emergup/internal/ui"
)

// ErrAnswered is the error of an AI action that answered its question
// itself, such as a merge it installed: Offer then returns the action, as
// if the user had chosen it.
var ErrAnswered = errors.New("the AI action answered the question")

// ErrNotAMerge is the error of an answer that is not a merged file.
var ErrNotAMerge = errors.New("the answer is not a merged file")

// Why an answer is not a merged file, besides what the decoder says.
var (
	errNoFile        = errors.New("it has no file")
	errConflictsLeft = errors.New("it still marks a conflict")
)

// Merging is what the d action of a question about a configuration file
// and its update needs: it asks the AI for the two merged, shows how it
// resolved the conflicts, and hands the file to Install.
type Merging struct {
	// Name names the action on the question.
	Name string
	// Request gives the request for the merge; the profile of the system is
	// added to it.
	Request func(ctx context.Context) Request
	// Install shows the merged file and installs it once the user confirms
	// it, and reports whether that answered the question.
	Install func(ctx context.Context, file string) (bool, error)
}

// Merge is the merged file an AI proposes, and how it resolved the
// conflicts.
type Merge struct {
	File  string
	Notes string
}

// mergeObject is a merge as the AI writes it, the file as a pointer, to
// tell when it is missing.
type mergeObject struct {
	File  *string `json:"file"`
	Notes string  `json:"notes"`
}

// merge returns the d action of a question, in conversation: once the
// user sends the request, the answer, a merged file, is read, its notes
// shown, and the file handed to merging's Install; an installation that
// answers the question ends the action with ErrAnswered. An answer that is
// not a merged file is shown as it came, and is the action's error. Once
// the AI has answered, sent says that the conversation has the question's
// material.
func (a *Assistant) merge(merging *Merging, conversation *Conversation, sent *bool) Help {
	return Help{
		Action: ui.Action{Key: 'd', Name: merging.Name},
		Do: func(ctx context.Context) error {
			name := a.Backend.Name()

			request, send, err := Confirm(ctx, a.Menu, name, a.complete(ctx, merging.Request(ctx)), a.Extras)
			if err != nil || !send {
				return err
			}

			a.Menu.Printer.Info("Waiting for the merge of " + name + ".")

			answer, err := a.Backend.Answer(ctx, conversation, request)
			if err != nil {
				return err //nolint:wrapcheck // A backend's error says what failed already.
			}

			*sent = true

			merge, err := ParseMerge(answer)
			if err != nil {
				a.Menu.Printer.Info("The answer of " + name + ":")
				rows(a.Menu.Printer, answer)

				return err
			}

			if notes := strings.TrimSpace(merge.Notes); notes != "" {
				a.Menu.Printer.Info("How " + name + " merged them:")
				rows(a.Menu.Printer, notes)
			}

			answered, err := merging.Install(ctx, merge.File)

			switch {
			case err != nil:
				return err
			case answered:
				return ErrAnswered
			}

			return nil
		},
	}
}

// ParseMerge returns the merge answer holds: one JSON object, alone or in
// a fenced block, with the whole merged file and how the conflicts were
// resolved; nothing else may be in it, and the file may mark no conflict.
// An error wraps ErrNotAMerge and says why.
func ParseMerge(answer string) (Merge, error) {
	decoder := json.NewDecoder(strings.NewReader(unfenced(answer)))
	decoder.DisallowUnknownFields()

	var object mergeObject

	err := decoder.Decode(&object)

	switch {
	case err != nil:
	case !atEnd(decoder):
		err = errTrailing
	case object.File == nil:
		err = errNoFile
	case marksConflict(*object.File):
		err = errConflictsLeft
	}

	if err != nil {
		return Merge{File: "", Notes: ""}, fmt.Errorf("%w: %w", ErrNotAMerge, err)
	}

	return Merge{File: *object.File, Notes: object.Notes}, nil
}

// atEnd reports whether decoder has read everything.
func atEnd(decoder *json.Decoder) bool {
	_, err := decoder.Token()

	return errors.Is(err, io.EOF)
}

// marksConflict reports whether file still has a line that opens a
// conflict, as diff3 marks it.
func marksConflict(file string) bool {
	for line := range strings.Lines(file) {
		if strings.HasPrefix(line, "<<<<<<< ") {
			return true
		}
	}

	return false
}
