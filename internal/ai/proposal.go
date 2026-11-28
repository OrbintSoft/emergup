// SPDX-License-Identifier: GPL-3.0-or-later

package ai

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
	"unicode"
)

// ErrNotAProposal is the error of an answer that is not a proposal: what
// it says, then why not.
var ErrNotAProposal = errors.New("the answer is not a list of commands")

// The reasons why an answer is not a proposal.
var (
	errTrailing   = errors.New("something follows the object")
	errNoCommands = errors.New("it lists no commands")
)

// Proposal is what the AI proposes to run: commands, each confirmed by the
// user before it runs, and notes on what the user does by hand.
type Proposal struct {
	Commands []Proposed
	Notes    string
}

// Proposed is a command the AI proposes.
type Proposed struct {
	// Args holds the program, then its arguments; no shell runs them.
	Args []string
	// Root is whether it needs root.
	Root bool
	// Why says what it is for.
	Why string
}

// proposalObject is a proposal as the AI writes it: every field it may
// have, those a proposal needs as pointers, to tell when one is missing.
type proposalObject struct {
	Commands *[]proposedObject `json:"commands"`
	Notes    string            `json:"notes"`
}

// proposedObject is a command of a proposal as the AI writes it.
type proposedObject struct {
	Command []string `json:"command"`
	Root    *bool    `json:"root"`
	Why     string   `json:"why"`
}

// ParseProposal returns the proposal answer holds: one JSON object, alone
// or in a fenced block, with a list of commands, each with its program and
// arguments, whether it needs root and what it is for, and notes. Nothing
// else may be in it. A program is a name or an absolute path, with no
// space in it. An error wraps ErrNotAProposal and says why.
func ParseProposal(answer string) (Proposal, error) {
	decoder := json.NewDecoder(strings.NewReader(unfenced(answer)))
	decoder.DisallowUnknownFields()

	var object proposalObject
	if err := decoder.Decode(&object); err != nil {
		return Proposal{Commands: nil, Notes: ""}, fmt.Errorf("%w: %w", ErrNotAProposal, err)
	}

	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return Proposal{Commands: nil, Notes: ""}, fmt.Errorf("%w: %w", ErrNotAProposal, errTrailing)
	}

	if object.Commands == nil {
		return Proposal{Commands: nil, Notes: ""}, fmt.Errorf("%w: %w", ErrNotAProposal, errNoCommands)
	}

	commands := make([]Proposed, 0, len(*object.Commands))

	for index, command := range *object.Commands {
		if reason := invalidCommand(command); reason != "" {
			return Proposal{Commands: nil, Notes: ""}, fmt.Errorf("%w: command %d: %s", ErrNotAProposal, index+1, reason)
		}

		commands = append(commands, Proposed{Args: command.Command, Root: *command.Root, Why: command.Why})
	}

	return Proposal{Commands: commands, Notes: object.Notes}, nil
}

// unfenced returns answer without the fence of a block around it, ```json
// or ``` alone, when it is in one; otherwise answer.
func unfenced(answer string) string {
	text := strings.TrimSpace(answer)

	first, rest, found := strings.Cut(text, "\n")
	if !found || !strings.HasPrefix(first, "```") || !strings.HasSuffix(rest, "```") {
		return text
	}

	if kind := strings.TrimSpace(strings.TrimPrefix(first, "```")); kind != "" && kind != "json" {
		return text
	}

	return strings.TrimSuffix(rest, "```")
}

// invalidCommand returns why command cannot be run as the proposal says,
// or nothing when it can.
func invalidCommand(command proposedObject) string {
	if len(command.Command) == 0 || command.Command[0] == "" {
		return "it has no program"
	}

	program := command.Command[0]

	switch {
	case strings.ContainsFunc(program, unicode.IsSpace):
		return fmt.Sprintf("the program %q has a space in it: its arguments go apart", program)
	case strings.Contains(program, "/") && !path.IsAbs(program):
		return fmt.Sprintf("the program %q is a relative path", program)
	case command.Root == nil:
		return "it does not say whether it needs root"
	case strings.TrimSpace(command.Why) == "":
		return "it does not say what it is for"
	}

	return ""
}
