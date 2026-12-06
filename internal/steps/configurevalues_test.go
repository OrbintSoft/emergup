// SPDX-License-Identifier: GPL-3.0-or-later

package steps_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/OrbintSoft/emergup/internal/ai"
	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/runner/runnertest"
	"github.com/OrbintSoft/emergup/internal/ui"
)

// The values the tests' AI proposes for the configuration made by
// configureRun, the copy they are set on, the copy once olddefconfig has
// run on it, where CONFIG_NEW_B=m did not hold, and what the screen shows.
const (
	proposedCopy = kernelRunDir + "/config-" + newestTree + "-proposed"
	someValues   = `{"values": [
  {"option": "CONFIG_NEW_B", "value": "m", "why": "The disk needs it."},
  {"option": "CONFIG_NEW_A", "value": "n", "why": "Nothing here uses it."},
  {"option": "CONFIG_HZ", "value": "250", "why": "As the running kernel has it."},
  {"option": "CONFIG_LOCALVERSION", "value": "\"-desk\"", "why": "Names the kernel."},
  {"option": "CONFIG_EXPERT", "value": "y", "why": "It shows every option."},
  {"option": "CONFIG_OLD_DRIVER", "value": "n", "why": "The new tree has none."}
], "notes": ""}`
	withTheValues = "CONFIG_64BIT=y\nCONFIG_EXPERT=y\nCONFIG_HZ=250\nCONFIG_LOCALVERSION=\"-desk\"\n" +
		"# CONFIG_NEW_A is not set\n# CONFIG_NEW_B is not set\n"
	valuesQuestion = buildAIQuestion + "propose values\n"
	applyQuestion  = "==> Apply these values to " + newConfig + "? [Y/n/?] "
	notHeld        = "==> The values that would not hold:\n    CONFIG_NEW_B=m: it would not be set\n"
	recounted      = "==> 3 new options, 1 removed and 1 changed, against the running kernel's configuration\n"
)

// The commands that set the values of someValues on the copy and run
// olddefconfig on it, that show what they change, and that apply them.
//
//nolint:gochecknoglobals // The commands of every d of valuesRun.
var (
	saveCopy     = write(false, proposedCopy)
	setTheValues = runner.Command{Args: []string{
		newTree + "/scripts/config", "--file", proposedCopy, "--module", "CONFIG_NEW_B", "--disable", "CONFIG_NEW_A",
		"--set-val", "CONFIG_HZ", "250", "--set-str", "CONFIG_LOCALVERSION", "-desk", "--enable", "CONFIG_EXPERT",
		"--disable", "CONFIG_OLD_DRIVER",
	}, Mode: runner.Stream}
	olddefconfigOnCopy = runner.Command{
		Args: []string{makeProgram, "olddefconfig", "KCONFIG_CONFIG=" + proposedCopy, "KCONFIG_OVERWRITECONFIG=1"},
		Mode: runner.Stream, Root: true, Dir: newTree,
	}
	diffTheValues = runner.Command{
		Args: append(slices.Clone(viewDiff.Args[:3]), newConfig, proposedCopy), Mode: runner.Terminal,
	}
	installTheValues = elevated(installProgram, "-D", "--mode=0644", "/dev/stdin", newConfig)
)

// valuesRun returns a configureAIRun whose AI proposes answer, where the
// commands that set the values answer answers and olddefconfig makes the
// copy withTheValues, and where the copy installed becomes the new tree's
// configuration; d and y at the question send the request, then keys.
func valuesRun(t *testing.T, answer string, answers []runnertest.Answer, keys ...rune) *kernelRun {
	t.Helper()

	run := configureAIRun(t, append([]runnertest.Answer{printed(answer)}, answers...),
		append([]rune{'d', 'y'}, keys...)...)
	run.writes[strings.Join(olddefconfigOnCopy.Args, " ")] = [2]string{relativeTo(proposedCopy), withTheValues}
	run.writes[strings.Join(installTheValues.Args, " ")] = [2]string{newConfigFile, withTheValues}

	return run
}

// afterTheRequest returns the commands of a run that come after the
// request for values.
func afterTheRequest(t *testing.T, run *kernelRun, commands []runner.Command) []runner.Command {
	t.Helper()

	index := slices.IndexFunc(commands, func(command runner.Command) bool { return command.Args[0] == askAI })
	require.GreaterOrEqual(t, index, 0, "the values asked for")
	require.Len(t, askedAI(run), 1)

	return commands[index+1:]
}

func TestConfigureAppliesTheValuesTheAIProposes(t *testing.T) {
	t.Parallel()

	run := valuesRun(t, someValues, []runnertest.Answer{exited(0), exited(0), exited(0), exited(1), exited(0)},
		'y', ui.KeyEnter)

	outcome, commands, inputs := configured(t, run)
	assert.Equal(t, pipeline.Success(), outcome)

	after := afterTheRequest(t, run, commands)
	assert.Equal(t, []runner.Command{saveCopy, setTheValues, olddefconfigOnCopy, diffTheValues, installTheValues},
		after, "set on a copy as the user, olddefconfig on it as root, the differences, then the copy installed")
	assert.Equal(t, configuredNew, inputs[len(inputs)-5], "the copy is the configuration made")
	assert.Equal(t, withTheValues, inputs[len(inputs)-1], "the copy installed")

	assert.Equal(t, []string{
		ai.ProposeKernelOptions(append(optionsMaterial(t, madeByOlddefconfig), aProfile())...).Text(),
	}, askedAI(run))

	out := run.out.String()
	assert.Contains(t, out, valuesQuestion)
	assert.Contains(t, out, "==> The values of ask-ai:\n    1. CONFIG_NEW_B=m\n       The disk needs it.\n"+
		"    2. CONFIG_NEW_A is not set\n       Nothing here uses it.\n")
	assert.True(t, strings.HasSuffix(out, notHeld+applyQuestion+"apply them\n"+recounted+buildAIQuestion+
		"build with it\n"), out)
}

func TestConfigureAppliesNoValueTheUserDoesNotConfirm(t *testing.T) {
	t.Parallel()

	run := valuesRun(t, someValues, []runnertest.Answer{exited(0), exited(0), exited(0), exited(1)}, 'n', ui.KeyEnter)

	outcome, commands, _ := configured(t, run)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{saveCopy, setTheValues, olddefconfigOnCopy, diffTheValues},
		afterTheRequest(t, run, commands), "nothing installed")
	assert.True(t, strings.HasSuffix(run.out.String(), applyQuestion+"go back to the configuration\n"+
		buildAIQuestion+"build with it\n"), "the question again, the configuration as it was")
}

func TestConfigureEndsTheRunWhenTheInputEndsAtTheQuestionOfTheValues(t *testing.T) {
	t.Parallel()

	run := valuesRun(t, someValues, []runnertest.Answer{exited(0), exited(0), exited(0), exited(1)})

	outcome, commands, _ := configured(t, run)
	assert.Equal(t, pipeline.Abort(abortedRun), outcome)
	assert.Len(t, afterTheRequest(t, run, commands), 4, "nothing installed")
}

func TestConfigureSaysWhenTheValuesChangeNothing(t *testing.T) {
	t.Parallel()

	run := valuesRun(t, `{"values": [{"option": "CONFIG_HZ", "value": "300", "why": "It is right."}]}`,
		[]runnertest.Answer{exited(0), exited(0), exited(0)}, ui.KeyEnter)
	run.writes[strings.Join(olddefconfigOnCopy.Args, " ")] = [2]string{relativeTo(proposedCopy), configuredNew}

	outcome, commands, _ := configured(t, run)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Len(t, afterTheRequest(t, run, commands), 3, "no differences to show, nothing to apply")
	assert.NotContains(t, run.out.String(), "would not hold", "the value holds")
	assert.True(t, strings.HasSuffix(run.out.String(), "==> The values change nothing in "+newConfig+".\n"+
		buildAIQuestion+"build with it\n"), run.out.String())
}

func TestConfigureSaysWhyTheValuesCouldNotBeSet(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		answers []runnertest.Answer
		change  func(*kernelRun)
		ran     int
		said    string
	}{
		{"the copy not saved", []runnertest.Answer{exited(1)}, nil, 1, "install exited with status 1"},
		{"scripts/config failing", []runnertest.Answer{exited(0), exited(1)}, nil, 2, "config exited with status 1"},
		{
			"olddefconfig failing",
			[]runnertest.Answer{exited(0), exited(0), exited(2)},
			nil, 3,
			"make exited with status 2",
		},
		{
			"the copy unread",
			[]runnertest.Answer{exited(0), exited(0), exited(0)},
			func(run *kernelRun) { delete(run.writes, strings.Join(olddefconfigOnCopy.Args, " ")) }, 3,
			"could not read " + proposedCopy,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := valuesRun(t, someValues, tt.answers, ui.KeyEnter)
			if tt.change != nil {
				tt.change(run)
			}

			outcome, commands, _ := configured(t, run)
			assert.Equal(t, pipeline.Success(), outcome)
			assert.Len(t, afterTheRequest(t, run, commands), tt.ran)
			assert.Contains(t, run.out.String(), "==> "+tt.said)
			assert.True(t, strings.HasSuffix(run.out.String(), buildAIQuestion+"build with it\n"),
				"the question again")
		})
	}
}

func TestConfigureCountsAgainWhenTheValuesFailToInstall(t *testing.T) {
	t.Parallel()

	run := valuesRun(t, someValues, []runnertest.Answer{exited(0), exited(0), exited(0), exited(1), exited(1)},
		'y', ui.KeyEnter)

	outcome, _, _ := configured(t, run)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.True(t, strings.HasSuffix(run.out.String(), applyQuestion+"apply them\n==> install exited with status 1\n"+
		counted+buildAIQuestion+"build with it\n"), run.out.String())
}

func TestConfigureSetsNothingWhenTheAIProposesNoValue(t *testing.T) {
	t.Parallel()

	run := valuesRun(t, `{"values": [], "notes": "The defaults suit it."}`, nil, ui.KeyEnter)

	outcome, commands, _ := configured(t, run)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Empty(t, afterTheRequest(t, run, commands))
	assert.True(t, strings.HasSuffix(run.out.String(), "==> ask-ai proposes no value.\n==> The notes of ask-ai:\n"+
		"    The defaults suit it.\n"+buildAIQuestion+"build with it\n"), run.out.String())
}
