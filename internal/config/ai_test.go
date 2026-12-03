// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The keys of the AI backend, and Claude Code's program.
const (
	claude       = "claude"
	safeMode     = "--safe-mode"
	keyBackend   = "ai.backend"
	keyAICommand = "ai.command.command"
)

// backendNames is how a problem with the backend says what it can be.
const backendNames = "expected one of none, command, claude-code, api"

// The key of the API's effort, and how a problem with it says what it can
// be.
const (
	keyEffort    = "ai.api.effort"
	effortChoice = "expected one of low, medium, high, xhigh, max"
)

// noCommand is what config check says of a command backend without one.
const noCommand = "the command backend has no command: give the program that answers in [ai.command] command"

// defaultInvestigation is what an investigation may do by default.
func defaultInvestigation() Investigation {
	return Investigation{
		Directories: Entries{
			"/etc/portage", "/var/db/repos", "/var/db/pkg", "/var/log/portage", "/var/tmp/portage", "/usr/src/linux",
		},
		Commands: Entries{
			"emerge --pretend *", "emerge --info", "emerge --version", "portageq *", "qlist *", "qfile *",
			"qdepends *", "quse *", "qsize *", "equery *", "eix *", "eselect profile show", "eselect profile list",
			"gcc --version", "uname -a", "df -h", "free -h",
		},
		DeniedCommands: Entries{"ps", "hostname", "who", "w", "last"},
		Budget:         1,
		Tokens:         250000,
	}
}

func TestTheDefaultHasNoAIBackend(t *testing.T) {
	t.Parallel()

	assert.Equal(t, AI{
		Backend:       BackendNone,
		ClaudeCode:    ClaudeCodeBackend{Command: []string{claude, safeMode}},
		Command:       CommandBackend{Command: []string{}},
		API:           APIBackend{Model: "claude-opus-5-5", Effort: EffortMedium},
		Investigation: defaultInvestigation(),
	}, Default().AI)
}

func TestLoadReadsTheAPIBackend(t *testing.T) {
	t.Parallel()

	cfg, err := Load(t.Context(), fstest.MapFS{
		MainFile: file("[ai]\nbackend = \"api\"\n\n[ai.api]\nmodel = \"claude-sonnet-5-5\"\neffort = \"high\"\n"),
	})
	require.NoError(t, err)
	assert.Equal(t, BackendAPI, cfg.AI.Backend)
	assert.Equal(t, APIBackend{Model: "claude-sonnet-5-5", Effort: EffortHigh}, cfg.AI.API)

	for name, effort := range map[string]Effort{
		"low": EffortLow, "medium": EffortMedium, "high": EffortHigh, "xhigh": EffortXHigh, "max": EffortMax,
	} {
		cfg, err := Load(t.Context(), fstest.MapFS{MainFile: file("[ai.api]\neffort = \"" + name + "\"\n")})
		require.NoError(t, err, name)
		assert.Equal(t, effort, cfg.AI.API.Effort, name)

		text, err := effort.MarshalText()
		require.NoError(t, err)
		assert.Equal(t, name, string(text), "written as it is read")
	}
}

func TestTheFilesAddUpWhatAnInvestigationMayDo(t *testing.T) {
	t.Parallel()

	cfg, err := Load(t.Context(), fstest.MapFS{
		MainFile: file("[ai.investigation]\ncommands = [\"eix-diff *\"]\nbudget = 0.5\ntokens = 100000\n"),
		dropIn("50.toml"): file("[ai.investigation]\ndirectories = [\"-/usr/src/linux\", \"/var/db/overlay\"]\n" +
			"denied-commands = [\"-*\", \"ps\", \"sudo\"]\n"),
	})
	require.NoError(t, err)

	want := defaultInvestigation()
	want.Commands = append(want.Commands, "eix-diff *")
	want.Directories = append(want.Directories[:len(want.Directories)-1], "/var/db/overlay")
	want.DeniedCommands = Entries{"ps", "sudo"}
	want.Budget = 0.5
	want.Tokens = 100000
	assert.Equal(t, want, cfg.AI.Investigation, "the lists add up as Entries do; sudo may be denied")

	cfg, err = Load(t.Context(), fstest.MapFS{MainFile: file("[ai.investigation]\nbudget = 0\ntokens = 0\n")})
	require.NoError(t, err)
	assert.Zero(t, cfg.AI.Investigation.Budget, "0, no limit")
	assert.Zero(t, cfg.AI.Investigation.Tokens, "0, no limit")

	_, err = Load(t.Context(), fstest.MapFS{MainFile: file("[ai.investigation]\ndirectories = [\"/\"]\n")})
	require.NoError(t, err, "the user may let it read the whole system")
}

// The keys of an investigation, and what a wrong budget or limit of
// tokens says.
const (
	keyDirectories = "ai.investigation.directories"
	keyCommands    = "ai.investigation.commands"
	keyDenied      = "ai.investigation.denied-commands"
	keyBudget      = "ai.investigation.budget"
	keyTokens      = "ai.investigation.tokens"
	noBudget       = "must be 0 or more; 0 sets no limit"
)

// wrongInvestigation is a value of [ai.investigation] that a file gives
// key, which Load rejects saying want.
type wrongInvestigation struct {
	name, value, key, want string
}

// wrongInvestigations are the values of [ai.investigation] Load rejects.
func wrongInvestigations() []wrongInvestigation {
	return []wrongInvestigation{
		{
			"a relative directory", `directories = ["etc/portage"]`, keyDirectories,
			`directory "etc/portage" is not an absolute path`,
		},
		{"an empty directory", `directories = [""]`, keyDirectories, emptyEntry},
		{
			"a relative directory after a removal", `directories = ["-/usr/src/linux", "etc"]`, keyDirectories,
			`directory "etc" is not an absolute path`,
		},
		{"a shell character after a removal", `commands = ["-qlist *", "qlist | sh"]`, keyCommands, `has "|"`},
		{"an empty command", `commands = [""]`, keyCommands, emptyEntry},
		{"a blank command", `commands = ["  "]`, keyCommands, `command "  " has no program`},
		{"a star alone", `commands = ["*"]`, keyCommands, `command "*" has no program`},
		{
			"a star in the middle", `commands = ["emerge * --info"]`, keyCommands,
			`command "emerge * --info": * goes only last, for any arguments after the others`,
		},
		{
			"a word with a star", `commands = ["qlist sys-*"]`, keyCommands,
			`command "qlist sys-*": * goes only last, for any arguments after the others`,
		},
		{
			"a shell character", `commands = ["qlist | sh"]`, keyCommands,
			`command "qlist | sh" has "|": no shell runs it, so it takes no shell syntax`,
		},
		{"a quote", `commands = ["qlist 'a b'"]`, keyCommands, `command "qlist 'a b'" has "'"`},
		{
			"a relative program", `commands = ["./check *"]`, keyCommands,
			`command "./check *": the program is a relative path`,
		},
		{
			"an elevated command", `commands = ["sudo emerge --info"]`, keyCommands,
			`command "sudo emerge --info" runs as root: an investigation never does`,
		},
		{
			"an elevated command by its path", `commands = ["/usr/bin/doas qlist *"]`, keyCommands,
			`command "/usr/bin/doas qlist *" runs as root`,
		},
		{"a denied command with a shell character", `denied-commands = ["ps;"]`, keyDenied, `command "ps;" has ";"`},
		{"a denied star", `denied-commands = ["*"]`, keyDenied, `command "*" has no program`},
		{"a negative budget", "budget = -1", keyBudget, noBudget},
		{"an infinite budget", "budget = inf", keyBudget, noBudget},
		{"no number for the budget", "budget = nan", keyBudget, noBudget},
		{"a budget as text", `budget = "1"`, keyBudget, "expected a number, found a string"},
		{"negative tokens", "tokens = -1", keyTokens, noBudget},
		{"tokens as text", `tokens = "1"`, keyTokens, notAnInteger},
		{"a fraction of a token", "tokens = 1.5", keyTokens, "expected an integer, found a number"},
	}
}

func TestLoadRejectsWrongInvestigationValues(t *testing.T) {
	t.Parallel()

	for _, tt := range wrongInvestigations() {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := Load(t.Context(), fstest.MapFS{dropIn("10-broken.toml"): file("[ai.investigation]\n" + tt.value + "\n")})

			found := problems(t, err)
			require.Len(t, found, 1)
			assert.Equal(t, 2, found[0].Line)
			assert.Equal(t, tt.key, found[0].Key)
			require.ErrorContains(t, found[0], tt.want)
		})
	}
}

func TestARemovalNeedsNoValidValue(t *testing.T) {
	t.Parallel()

	cfg, err := Load(t.Context(), fstest.MapFS{
		MainFile: file("[ai.investigation]\ncommands = [\"-emerge --info\", \"-*\"]\ndirectories = [\"-/etc/portage\"]\n" +
			"denied-commands = [\"-ps\"]\n"),
	})
	require.NoError(t, err, "a removal names an entry, which it need not repeat a valid value of")
	assert.Empty(t, cfg.AI.Investigation.Commands)
	assert.NotContains(t, cfg.AI.Investigation.Directories, "/etc/portage")
	assert.NotContains(t, cfg.AI.Investigation.DeniedCommands, "ps")
}

func TestLoadReadsTheClaudeCodeBackend(t *testing.T) {
	t.Parallel()

	cfg, err := Load(t.Context(), fstest.MapFS{
		MainFile: file("[ai]\nbackend = \"claude-code\"\n\n" +
			"[ai.claude-code]\ncommand = [\"claude\", \"--model\", \"sonnet\"]\n"),
	})
	require.NoError(t, err)
	assert.Equal(t, BackendClaudeCode, cfg.AI.Backend)
	assert.Equal(t, []string{claude, "--model", "sonnet"}, cfg.AI.ClaudeCode.Command)
}

func TestTheAIDropInTurnsClaudeCodeOn(t *testing.T) {
	t.Parallel()

	cfg, origins, err := Inspect(t.Context(), fstest.MapFS{AIDropIn: file(AIDropInText)})
	require.NoError(t, err)
	assert.Equal(t, BackendClaudeCode, cfg.AI.Backend)
	assert.Equal(t, map[string]string{keyBackend: "/etc/emergup/config.d/50-ai.toml"}, origins.keys,
		"it sets the backend alone: Claude Code's command stays the default")
	assert.Contains(t, AIDropInText, "[ai.claude-code] command", "it says where the command is changed")
}

func TestLoadReadsTheCommandBackend(t *testing.T) {
	t.Parallel()

	cfg, err := Load(t.Context(), fstest.MapFS{
		MainFile:          file("[ai]\nbackend = \"command\"\n"),
		dropIn("50.toml"): file("[ai.command]\ncommand = [\"/usr/local/bin/ask\", \"--short\"]\n"),
	})
	require.NoError(t, err)
	assert.Equal(t, BackendCommand, cfg.AI.Backend)
	assert.Equal(t, []string{"/usr/local/bin/ask", "--short"}, cfg.AI.Command.Command,
		"the backend and its command can come from different files")
}

func TestLoadRejectsACommandBackendWithoutACommand(t *testing.T) {
	t.Parallel()

	_, err := Load(t.Context(), fstest.MapFS{dropIn("10-broken.toml"): file("[ai]\nbackend = \"command\"\n")})

	found := problems(t, err)
	require.Len(t, found, 1)
	assert.Equal(t, brokenFile, found[0].File, "against the file that chooses the backend")
	assert.Equal(t, keyBackend, found[0].Key)
	require.ErrorContains(t, found[0], noCommand)
}

func TestLoadAcceptsACommandWithoutTheCommandBackend(t *testing.T) {
	t.Parallel()

	cfg, err := Load(t.Context(), fstest.MapFS{
		MainFile:          file("[ai]\nbackend = \"command\"\n\n[ai.command]\ncommand = [\"/usr/local/bin/ask\"]\n"),
		dropIn("90.toml"): file("[ai]\nbackend = \"none\"\n\n[ai.command]\ncommand = []\n"),
	})
	require.NoError(t, err, "a drop-in turns the AI off and empties the command")
	assert.Equal(t, BackendNone, cfg.AI.Backend)
	assert.Empty(t, cfg.AI.Command.Command)
}

func TestLoadRejectsWrongAIValues(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		content string
		line    int
		key     string
		want    string
	}{
		{"an unknown backend", "[ai]\nbackend = \"claude\"\n", 2, keyBackend, `"claude", ` + backendNames},
		{"an integer for the backend", "[ai]\nbackend = 1\n", 2, keyBackend, backendNames + ", found an integer"},
		{"a list for the backend", "[ai]\nbackend = [\"none\"]\n", 2, keyBackend, backendNames + ", found a list"},
		{"an empty program", "[ai.command]\ncommand = [\"\"]\n", 2, keyAICommand, emptyProgram},
		{"no Claude Code command", "[ai.claude-code]\ncommand = []\n", 2, "ai.claude-code.command", emptyCommand},
		{"no model", "[ai.api]\nmodel = \"\"\n", 2, "ai.api.model", "empty model: name the model that answers"},
		{"a blank model", "[ai.api]\nmodel = \"  \"\n", 2, "ai.api.model", "empty model"},
		{"an unknown effort", "[ai.api]\neffort = \"huge\"\n", 2, keyEffort, `"huge", ` + effortChoice},
		{"an integer for the effort", "[ai.api]\neffort = 3\n", 2, keyEffort, effortChoice + ", found an integer"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := Load(t.Context(), fstest.MapFS{dropIn("10-broken.toml"): file(tt.content)})

			found := problems(t, err)
			require.Len(t, found, 1)
			assert.Equal(t, tt.line, found[0].Line)
			assert.Equal(t, tt.key, found[0].Key)
			require.ErrorContains(t, found[0], tt.want)
		})
	}
}
