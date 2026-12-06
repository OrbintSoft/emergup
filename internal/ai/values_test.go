// SPDX-License-Identifier: GPL-3.0-or-later

package ai_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/OrbintSoft/emergup/internal/ai"
	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/runner/runnertest"
	"github.com/OrbintSoft/emergup/internal/ui"
)

// The name of the d action that asks for values, the values the tests' AI
// proposes, and what the screen shows of them.
const (
	proposeValues = "propose values"
	valuesWaiting = "==> Waiting for the values of ask-ai.\n"
	someValues    = `{"values": [
  {"option": "CONFIG_DRM_AMDGPU", "value": "m", "why": "The graphics card needs it."},
  {"option": "CONFIG_DEBUG_INFO", "value": "n", "why": "Nothing here debugs the kernel.\nIt makes it smaller."},
  {"option": "CONFIG_HZ", "value": "300", "why": "As the running kernel has it."},
  {"option": "CONFIG_LOCALVERSION", "value": "\"-desk\"", "why": "Names the kernel."}
], "notes": "Install the firmware of the card too."}`
	theValues = "==> The values of ask-ai:\n" +
		"    1. CONFIG_DRM_AMDGPU=m\n" +
		"       The graphics card needs it.\n" +
		"    2. CONFIG_DEBUG_INFO is not set\n" +
		"       Nothing here debugs the kernel.\n" +
		"       It makes it smaller.\n" +
		"    3. CONFIG_HZ=300\n" +
		"       As the running kernel has it.\n" +
		"    4. CONFIG_LOCALVERSION=\"-desk\"\n" +
		"       Names the kernel.\n" +
		"==> The notes of ask-ai:\n" +
		"    Install the firmware of the card too.\n"
)

// valuesNotes are the notes of someValues; noOption and noValue are the
// reasons of an answer whose option is none, and whose value is none an
// option can have.
const (
	valuesNotes = "Install the firmware of the card too."
	noOption    = "is no option"
	noValue     = "is no value of an option"
)

// errApply is values that fail to apply.
var errApply = errors.New("install exited with status 1")

// proposedValues are the values of someValues.
func proposedValues() []ai.Value {
	return []ai.Value{
		{Option: "CONFIG_DRM_AMDGPU", Value: "m", Why: "The graphics card needs it."},
		{Option: "CONFIG_DEBUG_INFO", Value: "n", Why: "Nothing here debugs the kernel.\nIt makes it smaller."},
		{Option: "CONFIG_HZ", Value: "300", Why: "As the running kernel has it."},
		{Option: "CONFIG_LOCALVERSION", Value: `"-desk"`, Why: "Names the kernel."},
	}
}

// setting is a run of the d action that asks for values: the AI, the
// command backend ask-ai, answers on ai; applied holds what Apply got.
type setting struct {
	ai       runnertest.Fake
	menu     ui.Menu
	out      *bytes.Buffer
	applied  [][]ai.Value
	answered bool
	err      error
}

// newSetting returns a run whose AI answers answer and whose screen
// answers keys; Apply reports answered and err.
func newSetting(answer string, keys ...rune) *setting {
	menu, out := screen(keys...)
	run := &setting{menu: menu, out: out, answered: true}
	run.ai.Script(runnertest.Answer{Result: runner.Result{Output: []byte(answer)}})

	return run
}

// valuesRequest is the request for values of the tests, without the
// profile.
func valuesRequest(context.Context) ai.Request {
	return ai.Request{Instructions: "Propose the values.\n", Parts: failure().Parts[:1]}
}

// helps returns the AI actions of the run's question, d among them.
func (s *setting) helps() []ai.Help {
	helper := assistant(ai.Command{Runner: &s.ai, Args: []string{askAI}}, s.menu)

	return helper.Helps(subject, summary(new(int)), ai.Offers{
		Proposing: nil, Investigating: nil, Merging: nil,
		Setting: &ai.Setting{
			Name: proposeValues, Request: valuesRequest,
			Apply: func(_ context.Context, values []ai.Value) (bool, error) {
				s.applied = append(s.applied, values)

				return s.answered, s.err
			},
		},
	})
}

// set does the d action of the run.
func (s *setting) set(t *testing.T) error {
	t.Helper()

	helps := s.helps()
	require.Len(t, helps, 2)

	return helps[1].Do(t.Context()) //nolint:wrapcheck // The action's own error, which the tests check.
}

func TestTheAssistantProposesValuesWhereTheQuestionAsksForThem(t *testing.T) {
	t.Parallel()

	run := newSetting("")
	assert.Equal(t, []ui.Action{{Key: 'e', Name: explainIt}, {Key: 'd', Name: proposeValues}}, actionsOf(run.helps()))
}

func TestValuesAreShownThenHandedToApply(t *testing.T) {
	t.Parallel()

	run := newSetting(someValues, 'y')

	err := run.set(t)
	require.ErrorIs(t, err, ai.ErrAnswered, "applied, the question is answered")
	assert.Equal(t, [][]ai.Value{proposedValues()}, run.applied)
	assert.True(t, strings.HasSuffix(run.out.String(), valuesWaiting+theValues), run.out.String())

	sent := valuesRequest(t.Context())
	sent.Parts = append(sent.Parts, failure().Parts[1])
	assert.Equal(t, []string{sent.Text()}, run.ai.Inputs(), "the request for values, then the profile")
}

func TestValuesNotAppliedLeaveTheQuestion(t *testing.T) {
	t.Parallel()

	run := newSetting(`{"values": [{"option": "CONFIG_HZ", "value": "300", "why": "x"}]}`, 'y')
	run.answered = false

	require.NoError(t, run.set(t))
	assert.Equal(t, [][]ai.Value{{{Option: "CONFIG_HZ", Value: "300", Why: "x"}}}, run.applied)
	assert.True(t, strings.HasSuffix(run.out.String(), "       x\n"), "no notes to show")
}

func TestValuesThatFailToApplyAreTheActionsError(t *testing.T) {
	t.Parallel()

	run := newSetting(someValues, 'y')
	run.err = errApply

	require.ErrorIs(t, run.set(t), errApply)
}

func TestNoValueProposedIsSaidAndAppliesNothing(t *testing.T) {
	t.Parallel()

	run := newSetting(`{"values": [], "notes": "The defaults suit this system."}`, 'y')

	require.NoError(t, run.set(t))
	assert.Empty(t, run.applied)
	assert.True(t, strings.HasSuffix(run.out.String(), valuesWaiting+"==> ask-ai proposes no value.\n"+
		"==> The notes of ask-ai:\n    The defaults suit this system.\n"), run.out.String())
}

func TestAnAnswerThatIsNoValuesIsShownAsItCame(t *testing.T) {
	t.Parallel()

	run := newSetting("Enable CONFIG_DRM_AMDGPU.\n", 'y')

	require.ErrorIs(t, run.set(t), ai.ErrNotValues)
	assert.True(t, strings.HasSuffix(run.out.String(), valuesWaiting+
		"==> The answer of ask-ai:\n    Enable CONFIG_DRM_AMDGPU.\n"), run.out.String())
	assert.Empty(t, run.applied)
}

func TestNoValueIsProposedUnlessSentAndAnswered(t *testing.T) {
	t.Parallel()

	refused := newSetting(someValues, 'n')
	require.NoError(t, refused.set(t))
	assert.Empty(t, refused.ai.Commands(), "nothing sent")
	assert.Empty(t, refused.applied)
	assert.NotContains(t, refused.out.String(), "proposes no value", "nothing answered, nothing to show")

	menu, out := screen('y')
	silent := &setting{menu: menu, out: out, answered: true}
	silent.ai.Script(runnertest.Answer{Result: runner.Result{ExitCode: 3}})
	require.EqualError(t, silent.set(t), "no answer from ask-ai: it exited with status 3")
	assert.Empty(t, silent.applied)
}

// valueCases are answers that hold values, and the values.
func valueCases() []struct {
	name   string
	answer string
	want   ai.Values
} {
	one := func(value string) ai.Values {
		return ai.Values{Values: []ai.Value{{Option: "CONFIG_X", Value: value, Why: "w"}}, Notes: ""}
	}
	answer := func(value string) string {
		return `{"values": [{"option": "CONFIG_X", "value": "` + value + `", "why": "w"}]}`
	}

	return []struct {
		name   string
		answer string
		want   ai.Values
	}{
		{"by itself", someValues, ai.Values{Values: proposedValues(), Notes: valuesNotes}},
		{"fenced", "```json\n" + someValues + "\n```", ai.Values{Values: proposedValues(), Notes: valuesNotes}},
		{"none", `{"values": [], "notes": "n"}`, ai.Values{Values: []ai.Value{}, Notes: "n"}},
		{"built in", answer("y"), one("y")},
		{"a module", answer("m"), one("m")},
		{"unset", answer("n"), one("n")},
		{"a number", answer("1000"), one("1000")},
		{"a negative number", answer("-1"), one("-1")},
		{"a hexadecimal number", answer("0x1000Af"), one("0x1000Af")},
		{"a string", answer(`\"root=/dev/sda2 quiet\"`), one(`"root=/dev/sda2 quiet"`)},
		{"an empty string", answer(`\"\"`), one(`""`)},
		{
			"lower case in the name", `{"values": [{"option": "CONFIG_X86_64_x", "value": "y", "why": "w"}]}`,
			ai.Values{Values: []ai.Value{{Option: "CONFIG_X86_64_x", Value: "y", Why: "w"}}, Notes: ""},
		},
	}
}

// notValueCases are answers that hold no values, and why not.
func notValueCases() map[string]struct{ answer, err string } {
	answer := func(value string) string {
		return `{"values": [{"option": "CONFIG_X", "value": "` + value + `", "why": "w"}]}`
	}

	return map[string]struct{ answer, err string }{
		"without values":     {`{"notes": "x"}`, "it lists no values"},
		"a field of its own": {`{"values": [], "commands": []}`, unknownField},
		"a field of a value": {
			`{"values": [{"option": "CONFIG_X", "value": "y", "why": "w", "root": true}]}`, unknownField,
		},
		"another object after it": {someValues + someValues, followed},
		"words":                   {"Enable it.", "invalid character"},
		"no option":               {`{"values": [{"value": "y", "why": "w"}]}`, `value 1: it names no option`},
		"no CONFIG_":              {`{"values": [{"option": "X", "value": "y", "why": "w"}]}`, `value 1: "X" is no option`},
		"a space":                 {`{"values": [{"option": "CONFIG_X Y", "value": "y", "why": "w"}]}`, noOption},
		"a value in the name":     {`{"values": [{"option": "CONFIG_X=y", "value": "y", "why": "w"}]}`, noOption},
		"CONFIG_ alone":           {`{"values": [{"option": "CONFIG_", "value": "y", "why": "w"}]}`, noOption},
		"no value": {
			`{"values": [{"option": "CONFIG_X", "why": "w"}]}`, "value 1: it gives CONFIG_X no value",
		},
		"an empty value":     {answer(""), `value 1: "" is no value of an option`},
		"yes":                {answer("yes"), `value 1: "yes" is no value of an option`},
		"a capital Y":        {answer("Y"), noValue},
		"a fraction":         {answer("1.5"), noValue},
		"a sign alone":       {answer("-"), noValue},
		"0x alone":           {answer("0x"), noValue},
		"not hexadecimal":    {answer("0xg"), noValue},
		"an unquoted word":   {answer("quiet"), noValue},
		"an open string":     {answer(`\"quiet`), noValue},
		"a quote alone":      {answer(`\"`), noValue},
		"a quote at the end": {answer(`quiet\"`), noValue},
		"a quote inside":     {answer(`\"a\"b\"`), "value 1: the string of CONFIG_X has a double quote"},
		"a backslash":        {answer(`\"a\\\\b\"`), "value 1: the string of CONFIG_X has a backslash"},
		"an ampersand":       {answer(`\"a&b\"`), "value 1: the string of CONFIG_X has an ampersand"},
		"a control":          {answer(`\"a\tb\"`), "value 1: the string of CONFIG_X has a control character"},
		"no why": {
			`{"values": [{"option": "CONFIG_X", "value": "y", "why": " "}]}`, "value 1: it does not say why",
		},
		"an option twice": {
			`{"values": [{"option": "CONFIG_X", "value": "y", "why": "w"},` +
				`{"option": "CONFIG_X", "value": "m", "why": "w"}]}`,
			"value 2: CONFIG_X has a value already",
		},
	}
}

func TestParseValues(t *testing.T) {
	t.Parallel()

	for _, tt := range valueCases() {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := ai.ParseValues(tt.answer)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}

	for name, tt := range notValueCases() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			_, err := ai.ParseValues(tt.answer)
			require.ErrorIs(t, err, ai.ErrNotValues)
			assert.ErrorContains(t, err, tt.err)
		})
	}
}

func TestAChatAfterValuesGoesOnFromThem(t *testing.T) {
	t.Parallel()

	var fake runnertest.Fake

	fake.Script(answered(events(aSession, `{\"values\": [], \"notes\": \"\"}`)), runnertest.Answer{})

	menu, _ := screen('y')
	backend, _ := claude(&fake)
	helps := assistant(backend, menu).Helps(subject, summary(new(int)), ai.Offers{
		Setting: &ai.Setting{
			Name: proposeValues, Request: valuesRequest,
			Apply: func(context.Context, []ai.Value) (bool, error) { return false, nil },
		},
	})

	require.NoError(t, helps[2].Do(t.Context()))
	require.NoError(t, helps[1].Do(t.Context()))

	commands := fake.Commands()
	require.Len(t, commands, 2, "the request for the values, then the chat")
	assert.Equal(t, []string{program, safeMode, resume, sessionArgs(t, commands[0].Args)[1]}, commands[1].Args,
		"the chat goes on from the values, sending nothing")
}
