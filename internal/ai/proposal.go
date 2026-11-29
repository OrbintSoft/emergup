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

// ErrNotAProposal is the error of an answer that is not a proposal, and
// ErrNotAFinding of one that is no finding: what it says, then why not.
var (
	ErrNotAProposal = errors.New("the answer is not a list of commands")
	ErrNotAFinding  = errors.New("the answer is not a diagnosis with a list of commands")
)

// The reasons why an answer is not a proposal, or not a finding.
var (
	errTrailing      = errors.New("something follows the object")
	errNoCommands    = errors.New("it lists no commands")
	errNoDiagnosis   = errors.New("it gives no diagnosis")
	errDiagnosisHere = errors.New(`json: unknown field "diagnosis"`)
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

// Finding is what an investigation ends with: a diagnosis, and the
// proposal of the commands that fix what it diagnoses.
type Finding struct {
	Diagnosis string
	Proposal  Proposal
}

// proposalObject is a proposal or a finding as the AI writes it: every
// field it may have, those it needs as pointers, to tell when one is
// missing.
type proposalObject struct {
	Diagnosis *string           `json:"diagnosis"`
	Commands  *[]proposedObject `json:"commands"`
	Notes     string            `json:"notes"`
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
	object, err := parseObject(answer)

	switch {
	case err == nil && object.Diagnosis != nil:
		err = errDiagnosisHere
	case err == nil:
		var proposal Proposal

		proposal, err = proposalOf(object)
		if err == nil {
			return proposal, nil
		}
	}

	return Proposal{Commands: nil, Notes: ""}, fmt.Errorf("%w: %w", ErrNotAProposal, err)
}

// ParseFinding returns the finding answer holds: the object of a proposal,
// as ParseProposal reads it, with a diagnosis too. An error wraps
// ErrNotAFinding and says why.
func ParseFinding(answer string) (Finding, error) {
	object, err := parseObject(answer)
	if err == nil && (object.Diagnosis == nil || strings.TrimSpace(*object.Diagnosis) == "") {
		err = errNoDiagnosis
	}

	var proposal Proposal
	if err == nil {
		proposal, err = proposalOf(object)
	}

	if err != nil {
		return Finding{Diagnosis: "", Proposal: Proposal{Commands: nil, Notes: ""}}, fmt.Errorf("%w: %w",
			ErrNotAFinding, err)
	}

	return Finding{Diagnosis: *object.Diagnosis, Proposal: proposal}, nil
}

// parseObject returns the one JSON object of answer, alone or in a fenced
// block, with only the fields a proposal or a finding has.
func parseObject(answer string) (proposalObject, error) {
	decoder := json.NewDecoder(strings.NewReader(unfenced(answer)))
	decoder.DisallowUnknownFields()

	var object proposalObject
	if err := decoder.Decode(&object); err != nil {
		return object, err //nolint:wrapcheck // The decoder's own reason, after what the answer is not.
	}

	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return object, errTrailing
	}

	return object, nil
}

// proposalOf returns the proposal of object, or why it has none.
func proposalOf(object proposalObject) (Proposal, error) {
	if object.Commands == nil {
		return Proposal{Commands: nil, Notes: ""}, errNoCommands
	}

	commands := make([]Proposed, 0, len(*object.Commands))

	for index, command := range *object.Commands {
		if reason := invalidCommand(command); reason != "" {
			//nolint:err113 // Says which command, and why.
			return Proposal{Commands: nil, Notes: ""}, fmt.Errorf("command %d: %s", index+1, reason)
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
