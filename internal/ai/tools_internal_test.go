// SPDX-License-Identifier: GPL-3.0-or-later

package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/OrbintSoft/emergup/internal/config"
	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/runner/runnertest"
	"github.com/OrbintSoft/emergup/internal/ui"
)

// apiModel is the model of the tests of the tools of the API.
const apiModel = "claude-opus-5-5"

func TestTheToolsAreSentAsTheirFileDefinesThem(t *testing.T) {
	t.Parallel()

	tools, err := toolDefinitions()
	require.NoError(t, err)

	sent, err := json.Marshal(tools)
	require.NoError(t, err)

	var got, want any
	require.NoError(t, json.Unmarshal(sent, &got))
	require.NoError(t, json.Unmarshal(toolsJSON, &want))
	assert.Equal(t, want, got, "nothing of the file lost on the way")
}

// toolDefinition is what the tests read of a tool's definition.
type toolDefinition struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Strict      bool   `json:"strict"`
	InputSchema struct {
		Properties           map[string]any `json:"properties"`
		Required             []string       `json:"required"`
		AdditionalProperties *bool          `json:"additionalProperties"`
	} `json:"input_schema"` //nolint:tagliatelle // The API's name.
}

// jsonNames returns the names the fields of value are decoded from.
func jsonNames(value any) []string {
	fields := reflect.TypeOf(value)
	names := make([]string, 0, fields.NumField())

	for field := range fields.Fields() {
		names = append(names, field.Tag.Get("json"))
	}

	return names
}

func TestEachToolTakesWhatItsSchemaSays(t *testing.T) {
	t.Parallel()

	var definitions []toolDefinition
	require.NoError(t, json.Unmarshal(toolsJSON, &definitions))

	inputs := map[string]any{
		toolReadFile: readInput{}, toolListFiles: listInput{}, toolSearchFiles: searchInput{},
		toolRunCommand: commandInput{},
	}
	bounds := map[string][]string{
		toolReadFile:    {strconv.Itoa(defaultLines), strconv.Itoa(defaultLineBytes)},
		toolListFiles:   {strconv.Itoa(defaultEntries)},
		toolSearchFiles: {strconv.Itoa(defaultMatches)},
		toolRunCommand:  {"two minutes"},
	}

	require.Len(t, definitions, len(inputs))

	for _, tool := range definitions {
		input, known := inputs[tool.Name]
		require.True(t, known, tool.Name)

		names := make([]string, 0, len(tool.InputSchema.Properties))
		for name := range tool.InputSchema.Properties {
			names = append(names, name)
		}

		assert.ElementsMatch(t, jsonNames(input), names, tool.Name)
		assert.Subset(t, names, tool.InputSchema.Required, tool.Name)
		assert.True(t, tool.Strict, "%s: the API holds the model to the schema", tool.Name)

		if assert.NotNil(t, tool.InputSchema.AdditionalProperties, "%s: strict needs it", tool.Name) {
			assert.False(t, *tool.InputSchema.AdditionalProperties, tool.Name)
		}

		for _, bound := range bounds[tool.Name] {
			assert.Contains(t, tool.Description, bound, "%s says its bounds", tool.Name)
		}
	}

	assert.Equal(t, 2*60, int(commandTime.Seconds()), "two minutes")
}

func TestTheModelIsToldWhatTheToolsAllow(t *testing.T) {
	t.Parallel()

	got := investigationSystem("/home/user/.local/state/emergup", Limits{
		Directories: []string{"/etc/portage", "/var/log/portage"}, Commands: []string{infoLine, qlistAny},
		DeniedCommands: []string{"ps"}, Budget: 1,
	})
	assert.Contains(t, got, "\n- /home/user/.local/state/emergup\n- /etc/portage\n- /var/log/portage\n")
	assert.Contains(t, got, "\n- emerge --info\n- qlist *\n")
	assert.Contains(t, got, "\n- ps\n")
	assert.NotContains(t, got, "{", "every list in its place")

	got = investigationSystem("/state", Limits{})
	assert.Contains(t, got, "\n- /state\n")
	assert.Contains(t, got, "any arguments:\n- none\n", "no command")
}

// toolsTesting returns the tools of the tests, which read the first and
// second directories of box, the first being the state directory, and
// run emerge --info with the fake runner they return.
func toolsTesting(t *testing.T, box sandbox) (investigationTools, *runnertest.Fake) {
	t.Helper()

	fake := &runnertest.Fake{}
	tools := newInvestigationTools(fake, box.first, Limits{
		Directories: []string{box.second}, Commands: []string{infoLine}, DeniedCommands: []string{"ps"},
	})

	return tools, fake
}

func TestTheToolsDoWhatTheModelAsks(t *testing.T) {
	t.Parallel()

	box := newSandbox(t)
	log := filepath.Join(box.first, "build.log")
	writeFile(t, log, "error: abc\n")
	writeFile(t, filepath.Join(box.second, "make.conf"), "USE=\"x\"\n")

	tools, fake := toolsTesting(t, box)
	fake.Script(output("Portage 3.0\n", 0))

	tests := []struct {
		tool, input string
		action      toolAction
		text        string
	}{
		{
			toolReadFile, `{"path": "` + log + `", "offset": 1, "limit": 1}`,
			reading(log),
			"     1\terror: abc\nLines 1 to 1 of 1.",
		},
		{
			toolListFiles, `{"directory": "` + box.second + `"}`,
			listing(box.second),
			"make.conf (8 bytes)\n",
		},
		{
			toolListFiles, `{"directory": "` + box.first + `", "pattern": "*.log"}`,
			listing("*.log in " + box.first),
			"build.log (11 bytes)\n",
		},
		{
			toolSearchFiles, `{"pattern": "abc", "path": "` + log + `"}`,
			searching(`for "abc" in ` + log),
			log + ":1: error: abc\n",
		},
		{
			toolSearchFiles, `{"pattern": "a.c", "path": "` + box.first + `", "regex": true, "name": "*.log"}`,
			searching(`for "a.c" in ` + box.first + " (*.log)"),
			log + ":1: error: abc\n",
		},
		{
			toolRunCommand, `{"command": ["emerge", "--info"]}`,
			running(infoLine),
			"Portage 3.0\nExit status 0.",
		},
	}
	for _, tt := range tests {
		used, err := tools.use(t.Context(), tt.tool, json.RawMessage(tt.input))
		require.NoError(t, err, tt.input)
		assert.Equal(t, toolUse{action: tt.action, text: tt.text, failed: false, refused: false}, used, tt.input)
	}

	commands := fake.Commands()
	require.Len(t, commands, 1)
	assert.Equal(t, box.first, commands[0].Dir, "in the state directory")
}

func TestTheToolsSayWhatTheyMayNotDo(t *testing.T) {
	t.Parallel()

	box := newSandbox(t)
	tools, fake := toolsTesting(t, box)

	refused := []struct {
		tool, input string
		action      toolAction
	}{
		{toolReadFile, `{"path": "` + box.secret + `"}`, reading(box.secret)},
		{toolListFiles, `{"directory": "` + box.outside + `"}`, listing(box.outside)},
		{toolSearchFiles, `{"pattern": "a", "path": "` + box.outside + `"}`, searching(`for "a" in ` + box.outside)},
		{toolRunCommand, `{"command": ["ps", "aux"]}`, running("ps aux")},
		{toolRunCommand, `{"command": ["sh", "-c", "cat /etc/shadow"]}`, running("sh -c 'cat /etc/shadow'")},
	}
	for _, tt := range refused {
		used, err := tools.use(t.Context(), tt.tool, json.RawMessage(tt.input))
		require.NoError(t, err, tt.input)
		assert.True(t, used.failed, tt.input)
		assert.True(t, used.refused, tt.input)
		assert.Equal(t, tt.action, used.action, tt.input)
		assert.True(t, strings.HasPrefix(used.text, "not allowed: "), used.text)
	}

	assert.Empty(t, fake.Commands(), "nothing refused runs")
}

func TestTheToolsSayWhatFailed(t *testing.T) {
	t.Parallel()

	box := newSandbox(t)
	tools, _ := toolsTesting(t, box)
	missing := filepath.Join(box.first, "missing")
	readFile := using(toolReadFile)

	tests := []struct {
		name, tool, input string
		action            toolAction
		text              string
	}{
		{
			"a missing file", toolReadFile, `{"path": "` + missing + `"}`,
			reading(missing),
			"no such file or directory",
		},
		{"an unknown field", toolReadFile, `{"path": "/a", "mode": "w"}`, readFile, `unknown field "mode"`},
		{"a wrong type", toolReadFile, `{"path": 1}`, readFile, "cannot unmarshal number"},
		{"more after the input", toolReadFile, `{"path": "/a"} {}`, readFile, "more after the input"},
		{"no JSON", toolReadFile, `{"path": `, readFile, "unexpected EOF"},
		{"no such tool", "write_file", `{}`, using("write_file"), "no such tool"},
	}
	for _, tt := range tests {
		used, err := tools.use(t.Context(), tt.tool, json.RawMessage(tt.input))
		require.NoError(t, err, tt.name)
		assert.True(t, used.failed, tt.name)
		assert.False(t, used.refused, "%s: a failure, not a refusal", tt.name)
		assert.Equal(t, tt.action, used.action, tt.name)
		assert.Contains(t, used.text, tt.text, tt.name)

		if tt.tool == toolReadFile && tt.name != "a missing file" {
			assert.Contains(t, used.text, "an input that does not fit the tool's schema", tt.name)
		}
	}
}

func TestAToolUseStopsWithTheRun(t *testing.T) {
	t.Parallel()

	box := newSandbox(t)
	writeFile(t, filepath.Join(box.first, "log"), "a\n")
	tools, _ := toolsTesting(t, box)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := tools.use(ctx, toolReadFile, json.RawMessage(`{"path": "`+filepath.Join(box.first, "log")+`"}`))
	require.ErrorIs(t, err, context.Canceled)
}

func TestTheLineOfAToolUseSaysWhetherItWasRefused(t *testing.T) {
	t.Parallel()

	var out bytes.Buffer

	printer := ui.Printer{Out: &out, Colors: config.Default().Colors, Color: false}

	showUse(printer, apiModel, reading("/var/log/a\nb"), false)
	showUse(printer, apiModel, running(runner.CommandLine([]string{"ps"})), true)
	assert.Equal(t, "==> claude-opus-5-5 reads /var/log/a?b\n==> claude-opus-5-5 may not run ps\n", out.String())
}
