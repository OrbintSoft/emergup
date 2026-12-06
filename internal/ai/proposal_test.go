// SPDX-License-Identifier: GPL-3.0-or-later

package ai_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/OrbintSoft/emergup/internal/ai"
)

// noCommandsListed is why an object without commands is no proposal.
const noCommandsListed = "it lists no commands"

// Why an answer is no proposal, merge or values: a field none has, and
// something after the object.
const (
	unknownField = "unknown field"
	followed     = "something follows the object"
)

// aProposal is the answer of an AI that proposes two commands, and notes.
const aProposal = `{"commands": [
  {"command": ["eselect", "profile", "set", "default/linux/amd64/23.0"], "root": true,
   "why": "Switches to the profile the news item asks for."},
  {"command": ["/usr/bin/true"], "root": false, "why": "Changes nothing."}
], "notes": "Edit /etc/portage/make.conf by hand."}`

// proposed is the proposal of aProposal.
func proposed() ai.Proposal {
	return ai.Proposal{
		Commands: []ai.Proposed{
			{
				Args: []string{"eselect", "profile", "set", "default/linux/amd64/23.0"}, Root: true,
				Why: "Switches to the profile the news item asks for.",
			},
			{Args: []string{"/usr/bin/true"}, Root: false, Why: "Changes nothing."},
		},
		Notes: "Edit /etc/portage/make.conf by hand.",
	}
}

func TestAProposalIsAJSONObjectAloneOrInAFence(t *testing.T) {
	t.Parallel()

	for name, answer := range map[string]string{
		"alone":                  aProposal,
		"with spaces around it":  "\n  " + aProposal + "\n\n",
		"in a fence of JSON":     "```json\n" + aProposal + "\n```\n",
		"in a fence of no kind":  "```\n" + aProposal + "\n```",
		"in a fence with spaces": "\n```json\n" + aProposal + "\n```  \n",
	} {
		got, err := ai.ParseProposal(answer)
		require.NoError(t, err, name)
		assert.Equal(t, proposed(), got, name)
	}
}

func TestAProposalCanHaveNoCommand(t *testing.T) {
	t.Parallel()

	got, err := ai.ParseProposal(`{"commands": [], "notes": "Nothing to do before the update."}`)
	require.NoError(t, err)
	assert.Empty(t, got.Commands)
	assert.Equal(t, "Nothing to do before the update.", got.Notes)

	got, err = ai.ParseProposal(`{"commands": [{"command": ["true"], "root": false, "why": "No notes."}]}`)
	require.NoError(t, err)
	assert.Empty(t, got.Notes, "the notes are optional")
}

// oneCommand returns the answer of a proposal of one command, whose fields
// are fields.
func oneCommand(fields string) string {
	return `{"commands": [{"command": ["true"], "root": false, "why": "Fine."}, {` + fields + `}]}`
}

func TestAnAnswerThatIsNoProposalSaysWhy(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name, answer, want string
	}{
		{"prose", "Run emerge -uDN @world.", "invalid character 'R' looking for beginning of value"},
		{"prose before the object", "Here they are: " + aProposal, "invalid character 'H'"},
		{"an unclosed fence", "```json\n" + aProposal, "invalid character '`'"},
		{"a fence of another kind", "```bash\n" + aProposal + "\n```", "invalid character '`'"},
		{"two objects", aProposal + aProposal, followed},
		{"a list", "[" + aProposal + "]", "cannot unmarshal array"},
		{"an unknown field", `{"commands": [], "run": true}`, `unknown field "run"`},
		{"a diagnosis", `{"diagnosis": "It dies.", "commands": []}`, `unknown field "diagnosis"`},
		{"no commands", `{"notes": "Read them."}`, noCommandsListed},
		{"nothing", "null", noCommandsListed},
		{"notes that are not text", `{"commands": [], "notes": 3}`, "cannot unmarshal number"},
		{"a command without one", oneCommand(`"root": true, "why": "Fix it."`), "command 2: it has no program"},
		{"an empty program", oneCommand(`"command": [""], "root": true, "why": "Fix it."`), "command 2: it has no program"},
		{
			"a program with its arguments",
			oneCommand(`"command": ["emerge -1 foo"], "root": true, "why": "Fix it."`),
			`command 2: the program "emerge -1 foo" has a space in it: its arguments go apart`,
		},
		{
			"a relative path",
			oneCommand(`"command": ["./fix"], "root": false, "why": "Fix it."`),
			`command 2: the program "./fix" is a relative path`,
		},
		{"no root", oneCommand(`"command": ["true"], "why": "Fix it."`), "command 2: it does not say whether it needs root"},
		{"no why", oneCommand(`"command": ["true"], "root": false`), "command 2: it does not say what it is for"},
		{"an empty why", oneCommand(`"command": ["true"], "root": false, "why": " "`), "command 2: it does not say what"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := ai.ParseProposal(tt.answer)
			require.ErrorIs(t, err, ai.ErrNotAProposal)
			assert.Contains(t, err.Error(), "the answer is not a list of commands: ")
			assert.Contains(t, err.Error(), tt.want)
		})
	}
}

func TestAFindingIsADiagnosisAndAProposal(t *testing.T) {
	t.Parallel()

	answer := `{"diagnosis": "The compile phase dies.\nThe sources need a newer compiler.", ` + aProposal[1:]

	got, err := ai.ParseFinding("```json\n" + answer + "\n```")
	require.NoError(t, err)
	assert.Equal(t, ai.Finding{
		Diagnosis: "The compile phase dies.\nThe sources need a newer compiler.",
		Proposal:  proposed(),
	}, got)
}

func TestAnAnswerThatIsNoFindingSaysWhy(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name, answer, want string
	}{
		{"no diagnosis", aProposal, "it gives no diagnosis"},
		{"a blank diagnosis", `{"diagnosis": "  ", "commands": []}`, "it gives no diagnosis"},
		{"a diagnosis that is not text", `{"diagnosis": 1, "commands": []}`, "cannot unmarshal number"},
		{"no commands", `{"diagnosis": "It dies."}`, noCommandsListed},
		{"an invalid command", `{"diagnosis": "It dies.", "commands": [{"command": ["./fix"], "root": false, ` +
			`"why": "Fix it."}]}`, `command 1: the program "./fix" is a relative path`},
		{"prose", "It dies.", "invalid character 'I'"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := ai.ParseFinding(tt.answer)
			require.ErrorIs(t, err, ai.ErrNotAFinding)
			assert.Contains(t, err.Error(), "the answer is not a diagnosis with a list of commands: ")
			assert.Contains(t, err.Error(), tt.want)
		})
	}
}
