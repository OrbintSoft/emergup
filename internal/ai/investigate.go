// SPDX-License-Identifier: GPL-3.0-or-later

package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"github.com/OrbintSoft/emergup/internal/ui"
)

// Limits are what the agent of an investigation may do, besides reading the
// files of emergup's state directory: read the files of Directories, run
// the commands of Commands, each a program and its arguments run exactly
// so, or ending with " *" for any arguments after them, and never those of
// DeniedCommands, with any arguments. Budget is the most Claude Code
// spends, in dollars, and Tokens the most an investigation through the
// API reads and writes, as its task budget counts them; 0 sets no limit.
type Limits struct {
	Directories    []string
	Commands       []string
	DeniedCommands []string
	Budget         float64
	Tokens         int
}

// Investigator is a backend that also investigates: an agent that reads the
// system, within limits, before it answers.
type Investigator interface {
	Backend

	// Investigate sends request in conversation to an agent that may do
	// what limits allow, shows what it does as it does it, and returns its
	// answer, which it shows to nobody.
	Investigate(ctx context.Context, conversation *Conversation, request Request, limits Limits) (string, error)
	// Spending says what the agent may spend of limits, as the list of what
	// it may do says it.
	Spending(limits Limits) string
}

// errBudgetReached is the error of a request that reached the most it may
// spend.
var errBudgetReached = errors.New("it reached its budget")

// budgetReached is the subtype of the result of a request that reached the
// budget of --max-budget-usd.
const budgetReached = "error_max_budget_usd"

// Investigate implements Investigator: the request of Explain, in which
// Claude Code may read files and run commands, as limits say and nothing
// else, refused without asking. Each tool it uses is shown once its result
// comes; the pieces of text of its answer are shown to nobody.
func (c ClaudeCode) Investigate(ctx context.Context, conversation *Conversation, request Request, limits Limits,
) (string, error) {
	activity := &toolActivity{printer: c.Printer, agent: c.Name(), uses: map[string]toolAction{}}

	answer, err := c.send(ctx, conversation, request, c.quiet(), investigationOptions(limits), activity)
	if errors.Is(err, errBudgetReached) {
		return "", fmt.Errorf("%w from %s: it reached the budget of the investigation, $%s, which [ai.investigation] "+
			"budget sets", errNoAnswer, c.Name(), strconv.FormatFloat(limits.Budget, 'f', -1, 64))
	}

	return answer, err
}

// Spending implements Investigator: Budget, in dollars.
func (c ClaudeCode) Spending(limits Limits) string {
	if limits.Budget > 0 {
		return "spend at most $" + strconv.FormatFloat(limits.Budget, 'f', -1, 64)
	}

	return "spend with no limit"
}

// investigationOptions returns the options of Claude Code that let it do
// what limits allow and nothing else: no tool but reading, searching and
// the shell, nothing asked, so that whatever no rule allows is refused.
func investigationOptions(limits Limits) []string {
	options := []string{"--tools", "Read,Grep,Glob,Bash", "--permission-mode", "dontAsk"}

	if limits.Budget > 0 {
		options = append(options, "--max-budget-usd", strconv.FormatFloat(limits.Budget, 'f', -1, 64))
	}

	if len(limits.Directories) > 0 {
		options = append(append(options, "--add-dir"), limits.Directories...)
	}

	if len(limits.Commands) > 0 {
		options = append(options, "--allowedTools")

		for _, command := range limits.Commands {
			options = append(options, "Bash("+command+")")
		}
	}

	if len(limits.DeniedCommands) > 0 {
		options = append(options, "--disallowedTools")

		for _, command := range limits.DeniedCommands {
			program := strings.TrimSuffix(command, " *")
			options = append(options, "Bash("+program+")", "Bash("+program+" *)")
		}
	}

	return options
}

// toolActivity shows with printer what the agent named agent does: a line
// for each tool it uses, once the result comes, which says whether it was
// refused.
type toolActivity struct {
	printer ui.Printer
	agent   string
	// uses are the tools used whose results have not come yet, by the id
	// of their use.
	uses map[string]toolAction
}

// toolAction is what the use of a tool does, as its line says it: the
// verb, as in "reads", and as in "may not read", then what it is done to.
type toolAction struct {
	does, do, what string
}

// contentBlock is a block of the content of a message of Claude Code that
// toolActivity reads: a tool's use, in a message of the agent, and its
// result, in the next message to it.
type contentBlock struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"` //nolint:tagliatelle // Claude Code's name.
	IsError   bool            `json:"is_error"`    //nolint:tagliatelle // Claude Code's name.
	Content   json.RawMessage `json:"content"`
}

// read reads content, the content of a message of kind "assistant", the
// agent's, or "user", the results of its tools; content that is no list of
// blocks has no tool in it.
func (a *toolActivity) read(kind string, content json.RawMessage) {
	var blocks []contentBlock
	if json.Unmarshal(content, &blocks) != nil {
		return
	}

	for _, block := range blocks {
		switch {
		case kind == "assistant" && block.Type == "tool_use":
			a.uses[block.ID] = actionOf(block.Name, block.Input)
		case kind == "user" && block.Type == "tool_result":
			action, used := a.uses[block.ToolUseID]
			if !used {
				continue
			}

			delete(a.uses, block.ToolUseID)
			showUse(a.printer, a.agent, action, block.IsError && refused(block.Content))
		}
	}
}

// actionOf returns what the use of the tool name with input does.
func actionOf(name string, input json.RawMessage) toolAction {
	var fields struct {
		FilePath string `json:"file_path"` //nolint:tagliatelle // Claude Code's name.
		Command  string `json:"command"`
		Pattern  string `json:"pattern"`
		Path     string `json:"path"`
	}

	_ = json.Unmarshal(input, &fields) // A tool without these fields is named alone.

	switch name {
	case "Read":
		return reading(fields.FilePath)
	case "Bash":
		return running(fields.Command)
	case "Grep":
		return searching("for " + strconv.Quote(fields.Pattern) + in(fields.Path))
	case "Glob":
		return listing(fields.Pattern + in(fields.Path))
	}

	return using(name)
}

// The actions of the tools, which read, run, search, list, or anything
// else, what.
func reading(what string) toolAction   { return toolAction{does: "reads", do: "read", what: what} }
func running(what string) toolAction   { return toolAction{does: "runs", do: "run", what: what} }
func searching(what string) toolAction { return toolAction{does: "searches", do: "search", what: what} }
func listing(what string) toolAction   { return toolAction{does: "lists", do: "list", what: what} }
func using(what string) toolAction     { return toolAction{does: "uses", do: "use", what: what} }

// in returns " in dir", or nothing when dir is not given: the directory
// the agent runs in.
func in(dir string) string {
	if dir == "" {
		return ""
	}

	return " in " + dir
}

// refused reports whether content, the result of a tool's use that failed,
// says the use was refused.
func refused(content json.RawMessage) bool {
	return strings.Contains(resultText(content), "has been denied")
}

// resultText returns the text of content, the result of a tool's use: a
// string, or a list of blocks of text.
func resultText(content json.RawMessage) string {
	var text string
	if json.Unmarshal(content, &text) == nil {
		return text
	}

	var blocks []struct {
		Text string `json:"text"`
	}

	_ = json.Unmarshal(content, &blocks) // Anything else has no text.

	texts := make([]string, 0, len(blocks))
	for _, block := range blocks {
		texts = append(texts, block.Text)
	}

	return strings.Join(texts, "\n")
}

// printable returns text with each control character, a newline among
// them, as a question mark: what an agent wrote can neither break the line
// it is shown on nor drive the terminal.
func printable(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return '?'
		}

		return r
	}, text)
}
