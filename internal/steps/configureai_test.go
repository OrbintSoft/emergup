// SPDX-License-Identifier: GPL-3.0-or-later

package steps_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/OrbintSoft/emergup/internal/ai"
	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/runner/runnertest"
	"github.com/OrbintSoft/emergup/internal/ui"
)

// The question of configure with the AI on, its AI actions, and what the
// hardware queries of the tests write.
const (
	buildAIQuestion = "==> Build with this configuration? [B/o/v/t/l/a/e/d/?] "
	explainOptions  = "explain the options of " + newestTree
	pciDevices      = "00:02.0 VGA compatible controller: Intel Corporation UHD Graphics 620\n" +
		"\tKernel driver in use: i915\n"
	loadedModules = "Module                  Size  Used by\ni915                 4194304  3\n"
	sbinLsmod     = "usr/sbin/lsmod"
)

// A directory and a command that the configuration lets an investigation
// read and run.
const (
	investigatedDir = "/var/db/repos/gentoo"
	allowedCommand  = "lsblk"
)

// The commands configure runs to gather what its AI actions send: the
// copy of the running kernel's configuration and the help of the options.
//
//nolint:gochecknoglobals // The commands every gathering of configureAIRun runs.
var gathering = []runner.Command{keepRunningCopy, newOptionsHelp, removedOptionsHelp}

// configureAIRun returns an optionsRun whose AI backend is the command
// backend of the tests, and whose runner gives the help of the new and the
// removed options once olddefconfig has run, then answers.
func configureAIRun(t *testing.T, answers []runnertest.Answer, keys ...rune) *kernelRun {
	t.Helper()

	run := optionsRun(t, slices.Concat([]runnertest.Answer{
		exited(0), exited(0), exited(0),
		printed(fixture(t, "helpnewconfig_new.txt")), printed(fixture(t, "helpnewconfig_removed.txt")),
	}, answers), keys...)
	run.backend = ai.Command{Runner: &run.runner, Args: []string{askAI}}

	return run
}

// optionsMaterial returns the parts of a request about the options of the
// configuration made, whose options set are those of made, before the
// profile.
func optionsMaterial(t *testing.T, made string) []ai.Part {
	t.Helper()

	return []ai.Part{
		runningKernelPart(runningTree, runningPackage),
		{
			Title: "The new tree",
			Text:  "Tree:     /usr/src/" + newestTree + "\nVersion:  6.12.8\nPackage:  " + newestPackage + "\n",
		},
		{Title: "The options that are new, removed or changed, with their help", Text: fixture(t, "options_listing.txt")},
		{
			Title: "The options set in the running configuration, " + procConfigFile,
			Text:  "CONFIG_64BIT=y\nCONFIG_HZ=250\nCONFIG_OLD_DRIVER=m\n",
		},
		{Title: "The options set in the new configuration, " + newConfig, Text: made},
	}
}

// madeByOlddefconfig are the options set in configuredNew.
const madeByOlddefconfig = "CONFIG_64BIT=y\nCONFIG_HZ=300\nCONFIG_NEW_A=y\n"

func TestConfigureExplainsTheOptions(t *testing.T) {
	t.Parallel()

	run := configureAIRun(t, []runnertest.Answer{printed(explained)}, 'e', 'y', ui.KeyEnter)

	outcome, commands, _ := configured(t, run)
	assert.Equal(t, pipeline.Success(), outcome)
	require.GreaterOrEqual(t, len(commands), 5)
	assert.Equal(t, slices.Concat([]runner.Command{copyRunningConfig, makeOlddefconfig}, gathering),
		commands[:5], "the help gathered as o gathers it")

	out := run.out.String()
	assert.True(t, strings.HasPrefix(out, counted+buildAIQuestion+explainOptions+"\n==> To send to ask-ai:\n"), out)
	assert.True(t, strings.HasSuffix(out, "==> The answer of ask-ai:\n"+buildAIQuestion+"build with it\n"), out)

	assert.Equal(t, []string{
		ai.ExplainKernelOptions(append(optionsMaterial(t, madeByOlddefconfig), aProfile())...).Text(),
	}, askedAI(run))
}

func TestConfigureGathersWhatTheAISendsOnceForEachConfiguration(t *testing.T) {
	t.Parallel()

	run := configureAIRun(t, []runnertest.Answer{
		printed(explained), printed(explained), exited(0),
		printed(fixture(t, "helpnewconfig_new.txt")), printed(fixture(t, "helpnewconfig_removed.txt")),
		printed(explained),
	}, 'e', 'y', 'e', 'y', 't', 'e', 'y', ui.KeyEnter)

	outcome, commands, _ := configured(t, run)
	assert.Equal(t, pipeline.Success(), outcome)

	asked := askedAI(run)
	require.Len(t, asked, 3)
	assert.Equal(t, asked[0], asked[1], "asked again about the same configuration")
	assert.NotEqual(t, asked[0], asked[2])
	assert.Contains(t, asked[2], "\n## The options set in the new configuration, "+newConfig+"\n\n"+
		"CONFIG_64BIT=y\nCONFIG_EXPERT=y\nCONFIG_HZ=250\nCONFIG_OLD_DRIVER=m\nCONFIG_NEW_A=y\n", "the tool changed it")

	assert.Equal(t, 2, countOf(commands, newOptionsHelp), "the help read once for each configuration")
	assert.Equal(t, 1, countOf(commands, keepRunningCopy), "the running kernel's copied once")
}

// countOf returns how many of commands are command.
func countOf(commands []runner.Command, command runner.Command) int {
	count := 0

	for _, each := range commands {
		if slices.Equal(each.Args, command.Args) && each.Dir == command.Dir {
			count++
		}
	}

	return count
}

// hardwareCase is a system whose hardware configure adds when asked: change
// makes it from that of TestConfigureAddsTheHardwareWhenAsked, its queries
// answer answers and are commands, the part of the hardware is part, and
// said is what the user is told.
type hardwareCase struct {
	name     string
	change   func(*kernelRun)
	answers  []runnertest.Answer
	commands []runner.Command
	part     string
	said     string
}

// hardwareCases are the systems of TestConfigureAddsTheHardwareWhenAsked.
func hardwareCases() []hardwareCase {
	return []hardwareCase{
		{
			"lspci on the PATH and lsmod in /usr/sbin", nil,
			[]runnertest.Answer{printed(pciDevices), printed(loadedModules)},
			[]runner.Command{hardwareQuery("lspci", "-k"), hardwareQuery("/usr/sbin/lsmod")},
			"$ lspci -k\n" + pciDevices + "\n$ lsmod\n" + loadedModules, "",
		},
		{
			"with an output whose last line does not end", nil,
			[]runnertest.Answer{printed(strings.TrimSuffix(pciDevices, "\n")), printed(loadedModules)},
			[]runner.Command{hardwareQuery("lspci", "-k"), hardwareQuery("/usr/sbin/lsmod")},
			"$ lspci -k\n" + pciDevices + "\n$ lsmod\n" + loadedModules, "",
		},
		{
			"without lspci", func(run *kernelRun) {
				run.onPath = slices.DeleteFunc(run.onPath, func(program string) bool { return program == "lspci" })
			},
			[]runnertest.Answer{printed(loadedModules)},
			[]runner.Command{hardwareQuery("/usr/sbin/lsmod")},
			"$ lsmod\n" + loadedModules,
			"==> the hardware is added without lspci -k: lspci, of sys-apps/pciutils, is not installed\n",
		},
		{
			"with an lspci that fails", nil,
			[]runnertest.Answer{exited(1), printed(loadedModules)},
			[]runner.Command{hardwareQuery("lspci", "-k"), hardwareQuery("/usr/sbin/lsmod")},
			"$ lsmod\n" + loadedModules,
			"==> the hardware is added without lspci -k: lspci exited with status 1\n",
		},
	}
}

func TestConfigureAddsTheHardwareWhenAsked(t *testing.T) {
	t.Parallel()

	for _, tt := range hardwareCases() {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := configureAIRun(t, append(tt.answers, printed(explained)), 'e', 'h', 'y', ui.KeyEnter)
			run.onPath = append(run.onPath, "lspci")
			run.root[sbinLsmod] = &fstest.MapFile{Data: []byte("#!/bin/sh\n"), Mode: 0o755}

			if tt.change != nil {
				tt.change(run)
			}

			outcome, commands, _ := configured(t, run)
			assert.Equal(t, pipeline.Success(), outcome)
			require.GreaterOrEqual(t, len(commands), 5+len(tt.commands))
			assert.Equal(t, tt.commands, commands[5:5+len(tt.commands)], "as the invoking user")

			asked := askedAI(run)
			require.Len(t, asked, 1)
			assert.True(t, strings.HasSuffix(asked[0], "\n## The hardware\n\n"+tt.part), asked[0])

			out := run.out.String()
			assert.Contains(t, out, "==> Send them to ask-ai? [Y/v/h/n/?] add the hardware\n"+tt.said+
				"==> To send to ask-ai:\n")
		})
	}
}

// hardwareQuery returns the command that writes the hardware with args,
// as the invoking user.
func hardwareQuery(args ...string) runner.Command {
	return runner.Command{Args: args, Mode: runner.Capture, Root: false}
}

func TestConfigureSaysWhenNoHardwareCanBeAdded(t *testing.T) {
	t.Parallel()

	run := configureAIRun(t, []runnertest.Answer{exited(2), printed(explained)}, 'e', 'h', 'y', ui.KeyEnter)
	run.root[sbinLsmod] = &fstest.MapFile{Data: []byte("#!/bin/sh\n"), Mode: 0o755}

	outcome, _, _ := configured(t, run)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Contains(t, run.out.String(), "==> Send them to ask-ai? [Y/v/h/n/?] add the hardware\n"+
		"==> could not add the hardware: lspci, of sys-apps/pciutils, is not installed; lsmod exited with status 2\n"+
		"==> Send them to ask-ai? [Y/v/n/?] send them\n")

	asked := askedAI(run)
	require.Len(t, asked, 1)
	assert.NotContains(t, asked[0], "## The hardware")
}

// investigating is an AI backend that investigates: it keeps what it is
// asked, and the limits of each investigation, and finds that the values
// are right; with firmware, that a firmware package is to be installed.
type investigating struct {
	requests []ai.Request
	limits   []ai.Limits
	firmware bool
}

// Name implements ai.Backend.
func (*investigating) Name() string { return "agent" }

// Explain implements ai.Backend.
func (b *investigating) Explain(_ context.Context, conversation *ai.Conversation, request ai.Request) error {
	b.requests = append(b.requests, request)
	conversation.Started = true

	return nil
}

// Answer implements ai.Backend.
func (b *investigating) Answer(ctx context.Context, conversation *ai.Conversation, request ai.Request) (string, error) {
	return "", b.Explain(ctx, conversation, request)
}

// Investigate implements ai.Investigator.
func (b *investigating) Investigate(ctx context.Context, conversation *ai.Conversation, request ai.Request,
	limits ai.Limits,
) (string, error) {
	b.limits = append(b.limits, limits)

	commands := "[]"
	if b.firmware {
		commands = `[{"command": ["emerge", "sys-kernel/linux-firmware"], "root": true, "why": "The GPU needs it."}]`
	}

	return `{"diagnosis": "CONFIG_NEW_A=y is right for this system.", "commands": ` + commands + `, "notes": ""}`,
		b.Explain(ctx, conversation, request)
}

// Spending implements ai.Investigator.
func (*investigating) Spending(ai.Limits) string { return "spend at most $1" }

func TestConfigureInvestigatesTheOptionsReadingBothTrees(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		change func(*kernelRun)
		trees  []string
	}{
		{"with the running kernel's tree", nil, []string{newTree, runningTree}},
		{
			"without it", func(run *kernelRun) {
				for name := range run.root {
					if strings.HasPrefix(name, "usr/src/linux-6.12.5-gentoo/") {
						delete(run.root, name)
					}
				}
			},
			[]string{newTree},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			backend := &investigating{requests: nil, limits: nil, firmware: false}

			run := configureAIRun(t, nil, 'i', 'y', ui.KeyEnter)
			run.backend = backend
			run.limits = ai.Limits{Directories: []string{investigatedDir}, Commands: []string{allowedCommand}}

			if tt.change != nil {
				tt.change(run)
			}

			outcome, _, _ := configured(t, run)
			assert.Equal(t, pipeline.Success(), outcome)

			require.Len(t, backend.limits, 1)
			assert.Equal(t, append([]string{investigatedDir}, tt.trees...), backend.limits[0].Directories)
			assert.Equal(t, []string{allowedCommand}, backend.limits[0].Commands)
			assert.Equal(t, []string{investigatedDir}, run.limits.Directories, "the configuration's left as it is")

			require.Len(t, backend.requests, 1)
			assert.Equal(t, ai.InvestigateKernelOptions().Instructions, backend.requests[0].Instructions)

			out := run.out.String()
			assert.Contains(t, out, "==> Build with this configuration? [B/o/v/t/l/a/e/i/d/?] investigate the options of ")
			assert.Contains(t, out, "    read the run directories and their failure reports, and the files of "+
				strings.Join(append([]string{investigatedDir}, tt.trees...), ", ")+"\n")
			assert.Contains(t, out, "==> The diagnosis of agent:\n    CONFIG_NEW_A=y is right for this system.\n")
		})
	}
}

func TestConfigureRunsWhatTheInvestigationProposesWhenAsked(t *testing.T) {
	t.Parallel()

	run := configureAIRun(t, []runnertest.Answer{exited(0)}, 'i', 'y', 'r', ui.KeyEnter)
	run.backend = &investigating{requests: nil, limits: nil, firmware: true}

	outcome, commands, _ := configured(t, run)
	assert.Equal(t, pipeline.Success(), outcome)
	require.NotEmpty(t, commands)
	assert.Equal(t, elevated("emerge", "sys-kernel/linux-firmware"), commands[len(commands)-1],
		"run as root, as the investigation says")
}

func TestConfigureSendsThatNoOptionChanged(t *testing.T) {
	t.Parallel()

	run := configureAIRun(t, nil, 'e', 'y', ui.KeyEnter)
	run.writes[olddefconfig] = [2]string{newConfigFile, configOfRun}
	run.runner.Script(exited(0), exited(0), printed(explained))

	outcome, commands, _ := configured(t, run)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, 0, countOf(commands, newOptionsHelp), "no help to read")

	asked := askedAI(run)
	require.Len(t, asked, 1)
	assert.Contains(t, asked[0], "\n## "+"The options that are new, removed or changed, with their help\n\n"+
		"No option is new, removed or changed.\n")
}

func TestConfigureSendsTheOptionsWithoutTheListingWhenItCannotBeMade(t *testing.T) {
	t.Parallel()

	run := optionsRun(t, []runnertest.Answer{exited(0), exited(0), exited(1), printed(explained)}, 'e', 'y', ui.KeyEnter)
	run.backend = ai.Command{Runner: &run.runner, Args: []string{askAI}}

	outcome, _, _ := configured(t, run)
	assert.Equal(t, pipeline.Success(), outcome)

	asked := askedAI(run)
	require.Len(t, asked, 1)
	assert.NotContains(t, asked[0], "## The options that are new, removed or changed", "left out")
	assert.Contains(t, asked[0], "\n## The options set in the new configuration, "+newConfig+"\n")
	assert.Contains(t, run.out.String(), "==> install exited with status 1\n==> To send to ask-ai:\n",
		"said, as o says it")
}

func TestConfiguresAIActionsGoOnInTheConversationOfTheUpgrade(t *testing.T) {
	t.Parallel()

	backend := &talking{conversations: nil}

	// e and y at select's question, then Enter; c and y at configure's.
	run := configureRun(t, 'c', 'y', ui.KeyEnter)
	run.keys.keys = append([]rune{'e', 'y'}, run.keys.keys...)
	run.backend = backend
	run.runner.Script(printed("/var/db/pkg\n"), exited(0), exited(0), exited(0), exited(0))

	outcome, _, _ := configured(t, run)
	assert.Equal(t, pipeline.Success(), outcome)

	require.Len(t, backend.conversations, 3, "select's explanation, configure's material, then the chat")
	assert.Equal(t, backend.conversations[0], backend.conversations[1])
	assert.Equal(t, backend.conversations[0], backend.conversations[2])
	assert.Contains(t, run.out.String(), "==> Build with this configuration? [B/o/v/t/l/a/e/c/d/?] chat about the "+
		"options of "+newestTree+"\n==> To send to talking:\n", "configure's material sent first")
}

func TestConfigureOffersNoAIActionUnderYes(t *testing.T) {
	t.Parallel()

	run := configureAIRun(t, nil)
	run.yes = true

	outcome, commands, _ := configured(t, run)
	assert.Equal(t, pipeline.Succeeded, outcome.Status, outcome.Reason)
	assert.Equal(t, []runner.Command{copyRunningConfig, makeOlddefconfig}, commands, "nothing gathered")
}
