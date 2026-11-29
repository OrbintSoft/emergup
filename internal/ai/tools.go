// SPDX-License-Identifier: GPL-3.0-or-later

package ai

import (
	"bytes"
	"context"
	_ "embed" // The definitions of the tools and the instructions are files of their own.
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2"

	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/ui"
)

// toolsJSON defines the tools of an investigation through the API, as the
// API is sent them.
//
//go:embed investigate-tools.json
var toolsJSON []byte

// investigateAPI is what the API is told of the tools of an investigation
// and of what they allow, with {directories}, {commands} and {denied} for
// the lists of the investigation's limits.
//
//go:embed investigate-api.txt
var investigateAPI string

// The names of the tools of an investigation through the API.
const (
	toolReadFile    = "read_file"
	toolListFiles   = "list_files"
	toolSearchFiles = "search_files"
	toolRunCommand  = "run_command"
)

// The errors of a use of a tool the model asks for wrongly.
var (
	errNoSuchTool = errors.New("no such tool: the tools are " + toolReadFile + ", " + toolListFiles + ", " +
		toolSearchFiles + " and " + toolRunCommand)
	errBadInput = errors.New("an input that does not fit the tool's schema")
	errMore     = errors.New("more after the input")
)

// toolDefinitions returns the tools of an investigation, as the API is
// sent them.
func toolDefinitions() ([]anthropic.BetaToolUnionParam, error) {
	var tools []anthropic.BetaToolParam
	if err := json.Unmarshal(toolsJSON, &tools); err != nil {
		return nil, fmt.Errorf("the definitions of the tools: %w", err)
	}

	unions := make([]anthropic.BetaToolUnionParam, 0, len(tools))
	for i := range tools {
		unions = append(unions, anthropic.BetaToolUnionParam{OfTool: &tools[i]}) //nolint:exhaustruct_v5 // A union holds one.
	}

	return unions, nil
}

// investigationSystem returns what the API is told of the tools of an
// investigation within limits, whose files are those of stateDir too.
func investigationSystem(stateDir string, limits Limits) string {
	return strings.NewReplacer(
		"{directories}", listed(append([]string{stateDir}, limits.Directories...)),
		"{commands}", listed(limits.Commands),
		"{denied}", listed(limits.DeniedCommands),
	).Replace(investigateAPI)
}

// listed returns entries as the lines of a list; "- none" when there are
// none.
func listed(entries []string) string {
	if len(entries) == 0 {
		return "- none"
	}

	return "- " + strings.Join(entries, "\n- ")
}

// investigationTools are the tools of an investigation through the API:
// those that read files and the one that runs commands.
type investigationTools struct {
	files    fileTools
	commands commandTool
}

// newInvestigationTools returns the tools of an investigation within
// limits, which read the files of stateDir too and run commands with run,
// in stateDir.
func newInvestigationTools(run runner.Runner, stateDir string, limits Limits) investigationTools {
	return investigationTools{
		files:    newFileTools(append([]string{stateDir}, limits.Directories...)),
		commands: newCommandTool(run, stateDir, limits),
	}
}

// toolUse is what a use of a tool did: its action, as its line shows it,
// and the text the model is answered, an error when failed, which refused
// says the limits of the investigation refused.
type toolUse struct {
	action  toolAction
	text    string
	failed  bool
	refused bool
}

// use does the use of the tool name with input that the model asks for.
// The error is the run's own end, which ends the investigation; any other
// is the text of a failed use, which the model reads.
func (t investigationTools) use(ctx context.Context, name string, input json.RawMessage) (toolUse, error) {
	action, text, err := t.do(ctx, name, input)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return toolUse{action: action, text: "", failed: true, refused: false}, ctxErr //nolint:wrapcheck // The run's own.
	}

	if err != nil {
		return toolUse{action: action, text: err.Error(), failed: true, refused: errors.Is(err, errRefused)}, nil
	}

	return toolUse{action: action, text: text, failed: false, refused: false}, nil
}

// do does the use of the tool name with input, and returns its action and
// what it gave.
func (t investigationTools) do(ctx context.Context, name string, input json.RawMessage) (toolAction, string, error) {
	switch name {
	case toolReadFile:
		return withInput(name, input, func(read readInput) (toolAction, string, error) {
			text, err := t.files.readFile(ctx, read)

			return reading(read.Path), text, err
		})
	case toolListFiles:
		return withInput(name, input, func(list listInput) (toolAction, string, error) {
			text, err := t.files.listFiles(list)

			what := list.Directory
			if list.Pattern != "" {
				what = list.Pattern + in(list.Directory)
			}

			return listing(what), text, err
		})
	case toolSearchFiles:
		return withInput(name, input, func(search searchInput) (toolAction, string, error) {
			text, err := t.files.searchFiles(ctx, search)

			what := "for " + strconv.Quote(search.Pattern) + in(search.Path)
			if search.Name != "" {
				what += " (" + search.Name + ")"
			}

			return searching(what), text, err
		})
	case toolRunCommand:
		return withInput(name, input, func(command commandInput) (toolAction, string, error) {
			text, err := t.commands.runCommand(ctx, command)

			return running(runner.CommandLine(command.Command)), text, err
		})
	}

	return using(name), "", errNoSuchTool
}

// withInput decodes input, the input of the tool name, strictly, and
// returns what use does with it; an input that does not fit is an error.
func withInput[T any](name string, input json.RawMessage, use func(T) (toolAction, string, error)) (
	toolAction, string, error,
) {
	var decoded T

	decoder := json.NewDecoder(bytes.NewReader(input))
	decoder.DisallowUnknownFields()

	err := decoder.Decode(&decoded)
	if err == nil && decoder.More() {
		err = errMore
	}

	if err != nil {
		return using(name), "", fmt.Errorf("%w: %w", errBadInput, err)
	}

	return use(decoded)
}

// showUse shows with printer the line of agent's use of a tool, its
// action: refused, or done.
func showUse(printer ui.Printer, agent string, action toolAction, refused bool) {
	if refused {
		printer.Notice(agent + " may not " + action.do + " " + printable(action.what))

		return
	}

	printer.Info(agent + " " + action.does + " " + printable(action.what))
}
