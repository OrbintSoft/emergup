// SPDX-License-Identifier: GPL-3.0-or-later

package steps_test

import (
	"errors"
	"os"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/runner/runnertest"
	"github.com/OrbintSoft/emergup/internal/ui"
)

// The file the options of configureRun's tree are listed in, the makefile
// of the running kernel's tree, which selectRun installs, the answer to the
// options action, and the target of make that writes the help.
const (
	helpTarget      = "helpnewconfig"
	llvmOption      = "LLVM=1"
	optionsFile     = kernelRunDir + "/options-linux-6.12.8-gentoo"
	runningMakefile = "usr/src/linux-6.12.5-gentoo/Makefile"
	optionsShown    = "show the options with their help\n==> the options are in " + optionsFile + "\n"
)

// The commands that show the options of configureRun's tree.
//
//nolint:gochecknoglobals // The commands of every options action of configureRun.
var (
	newOptionsHelp     = helpOf(newTree, runningCopy)
	removedOptionsHelp = helpOf(runningTree, newConfig)
	saveOptions        = write(false, optionsFile)
	pageOptions        = runner.Command{Args: []string{"less", optionsFile}, Mode: runner.Terminal, Root: false}
)

// errNoMake is the error of a help command that could not run.
var errNoMake = errors.New("make: no such program")

// helpOf returns the command that writes the help of the options that
// file has no value for, as root in tree.
func helpOf(tree, file string) runner.Command {
	return runner.Command{
		Args: []string{makeProgram, helpTarget, "KCONFIG_CONFIG=" + file}, Mode: runner.Capture, Root: true, Dir: tree,
	}
}

// fixture returns the content of the file name of testdata.
func fixture(t *testing.T, name string) string {
	t.Helper()

	data, err := os.ReadFile("testdata/" + name) //nolint:gosec // A fixture of the tests.
	require.NoError(t, err)

	return string(data)
}

// optionsRun returns a configureRun whose keyboard answers with keys, and
// whose runner answers with answers after select.
func optionsRun(t *testing.T, answers []runnertest.Answer, keys ...rune) *kernelRun {
	t.Helper()

	run := configureRun(t, keys...)
	run.runner.Script(append([]runnertest.Answer{exited(0)}, answers...)...)

	return run
}

func TestConfigureShowsTheOptionsWithTheirHelp(t *testing.T) {
	t.Parallel()

	run := optionsRun(t, []runnertest.Answer{
		exited(0), exited(0), exited(0),
		printed(fixture(t, "helpnewconfig_new.txt")), printed(fixture(t, "helpnewconfig_removed.txt")),
	}, 'o', ui.KeyEnter)

	outcome, commands, inputs := configured(t, run)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{
		copyRunningConfig, makeOlddefconfig, keepRunningCopy, newOptionsHelp, removedOptionsHelp, saveOptions, pageOptions,
	}, commands, "the help as root, in each tree, on the other configuration; the listing as the user")
	assert.Equal(t, configOfRun, inputs[2], "the running kernel's configuration, for the help of the new options")
	assert.Equal(t, fixture(t, "options_listing.txt"), inputs[5])
	assert.Equal(t, counted+buildQuestion+optionsShown+buildQuestion+"build with it\n", run.out.String())
}

func TestConfigureShowsTheOptionsWithTheHelpCommand(t *testing.T) {
	t.Parallel()

	run := optionsRun(t, nil, 'v', 'o', ui.KeyEnter)
	llvm := []string{makeProgram, llvmOption, helpTarget}
	run.cfg.Kernel.Steps.Configure.HelpCommand = llvm

	outcome, commands, _ := configured(t, run)
	assert.Equal(t, pipeline.Success(), outcome)
	require.Len(t, commands, 8)
	assert.Equal(t, []runner.Command{keepRunningCopy, viewDiff}, commands[2:4], "the copy made once")
	assert.Equal(t, append(slices.Clone(llvm), "KCONFIG_CONFIG="+runningCopy), commands[4].Args)
	assert.Equal(t, append(slices.Clone(llvm), "KCONFIG_CONFIG="+newConfig), commands[5].Args)
}

func TestConfigureShowsTheRemovedOptionsWithoutTheRunningKernelsTree(t *testing.T) {
	t.Parallel()

	installed := configureRun(t, 'o', ui.KeyEnter)
	delete(installed.root, runningMakefile)

	unknown := configureRun(t, 'o', ui.KeyEnter)
	delete(unknown.root, runningBuild)
	unknown.runner = runnertest.Fake{}
	unknown.runner.Script(printed(runningRelease+"\n"), printed(treesOwned))

	tests := []struct {
		name string
		run  *kernelRun
		why  string
	}{
		{"not installed", installed, "the running kernel's tree, /usr/src/linux-6.12.5-gentoo, is not installed"},
		{"not known", unknown, "the running kernel's tree is not known"},
	}
	for _, tt := range tests {
		outcome, commands, inputs := configured(t, tt.run)
		assert.Equal(t, pipeline.Success(), outcome, tt.name)
		assert.Equal(t, []runner.Command{
			copyRunningConfig, makeOlddefconfig, keepRunningCopy, newOptionsHelp, saveOptions, pageOptions,
		}, commands, "%s: no help of the removed options", tt.name)
		assert.Contains(t, inputs[4], "1 removed option:\nNo help: "+tt.why+".\n\nCONFIG_OLD_DRIVER=m\n\n", tt.name)
	}
}

func TestConfigureShowsTheRemovedOptionsWhenTheRunningKernelsTreeCannotBeRead(t *testing.T) {
	t.Parallel()

	run := configureRun(t, 'o', ui.KeyEnter)
	all := run.steps(t)
	require.Equal(t, pipeline.Success(), stepNamed(t, all, selectName).Run(t.Context(), run.env()))

	env := run.env()
	env.Root = statFailing{MapFS: run.root, name: runningMakefile}
	before := len(run.runner.Commands())

	assert.Equal(t, pipeline.Success(), stepNamed(t, all, configureName).Run(t.Context(), env))
	assert.NotContains(t, plain(run.runner.Commands()[before:]), removedOptionsHelp)
	assert.Contains(t, run.runner.Inputs()[before+4], "1 removed option:\nNo help: could not read "+
		runningTree+"/Makefile: stat "+runningMakefile+": permission denied.\n\n")
}

func TestConfigureShowsTheOptionsWhoseHelpFails(t *testing.T) {
	t.Parallel()

	run := optionsRun(t, []runnertest.Answer{
		exited(0), exited(0), exited(0), exited(2),
		{Result: runner.Result{ExitCode: 0, Output: []byte(fixture(t, "helpnewconfig_removed.txt"))}, Err: errNoMake},
	}, 'o', ui.KeyEnter)

	outcome, commands, inputs := configured(t, run)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, pageOptions, commands[len(commands)-1], "the options shown all the same")
	assert.Equal(t, "The options of linux-6.12.8-gentoo against the running kernel's configuration (6.12.5-gentoo).\n\n"+
		"2 new options:\nNo help: make exited with status 2.\n\nCONFIG_NEW_A=y\n\nCONFIG_NEW_B is not set\n\n"+
		"1 removed option:\nNo help: "+errNoMake.Error()+".\n\nCONFIG_OLD_DRIVER=m\n\n"+
		"1 changed option:\n\nCONFIG_HZ=300, was 250\n", inputs[5])
	assert.Equal(t, counted+buildQuestion+"show the options with their help\n"+
		"==> could not read the help of the new options: make exited with status 2\n"+
		"==> could not read the help of the removed options: "+errNoMake.Error()+"\n"+
		"==> the options are in "+optionsFile+"\n"+buildQuestion+"build with it\n", run.out.String())
}

func TestConfigureShowsOnlyTheRemovedOptions(t *testing.T) {
	t.Parallel()

	run := optionsRun(t, nil, 'o', ui.KeyEnter)
	run.writes[olddefconfig] = [2]string{newConfigFile, "CONFIG_64BIT=y\n# CONFIG_EXPERT is not set\nCONFIG_HZ=250\n"}

	outcome, commands, inputs := configured(t, run)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{copyRunningConfig, makeOlddefconfig, removedOptionsHelp, saveOptions, pageOptions},
		commands, "no help of the new options, without any")
	assert.Equal(t, "The options of linux-6.12.8-gentoo against the running kernel's configuration (6.12.5-gentoo).\n\n"+
		"1 removed option:\n\nCONFIG_OLD_DRIVER=m\n", inputs[3])
}

func TestConfigureListsTheChangedOptionsWithTheirValues(t *testing.T) {
	t.Parallel()

	run := optionsRun(t, nil, 'o', ui.KeyEnter)
	run.writes[olddefconfig] = [2]string{newConfigFile, "# CONFIG_64BIT is not set\nCONFIG_EXPERT=y\nCONFIG_HZ=\"\"\n" +
		"CONFIG_OLD_DRIVER=m\n"}

	outcome, commands, inputs := configured(t, run)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{copyRunningConfig, makeOlddefconfig, saveOptions, pageOptions}, commands)
	assert.Equal(t, "The options of linux-6.12.8-gentoo against the running kernel's configuration (6.12.5-gentoo).\n\n"+
		"3 changed options:\n\nCONFIG_64BIT is not set, was y\n\nCONFIG_EXPERT=y, was not set\n\n"+
		"CONFIG_HZ=\"\", was 250\n", inputs[2])
}

func TestConfigureHasNoOptionsToShow(t *testing.T) {
	t.Parallel()

	run := optionsRun(t, nil, 'o', ui.KeyEnter)
	run.writes[olddefconfig] = [2]string{newConfigFile, configOfRun}

	outcome, commands, _ := configured(t, run)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{copyRunningConfig, makeOlddefconfig}, commands)
	assert.Equal(t, "==> 0 new options, 0 removed and 0 changed, against the running kernel's configuration\n"+
		buildQuestion+"show the options with their help\n==> no option is new, removed or changed\n"+
		buildQuestion+"build with it\n", run.out.String())
}

func TestConfigureShowsTheOptionsInTheUsersPager(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		pager string
		args  []string
	}{
		{"a pager with its options", " most  -s ", []string{"most", "-s", optionsFile}},
		{"an empty pager", " ", []string{"less", optionsFile}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := optionsRun(t, nil, 'o', ui.KeyEnter)
			run.environ = map[string]string{"PAGER": tt.pager}

			outcome, commands, _ := configured(t, run)
			assert.Equal(t, pipeline.Success(), outcome)
			assert.Equal(t, runner.Command{Args: tt.args, Mode: runner.Terminal, Root: false}, commands[len(commands)-1])
		})
	}
}

func TestConfigureSaysWhenTheOptionsCannotBeShown(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		answers  []runnertest.Answer
		commands []runner.Command
		said     string
	}{
		{
			"the copy of the running configuration",
			[]runnertest.Answer{exited(0), exited(0), exited(1)},
			[]runner.Command{copyRunningConfig, makeOlddefconfig, keepRunningCopy},
			installFailed,
		},
		{
			"the listing",
			[]runnertest.Answer{exited(0), exited(0), exited(0), exited(0), exited(0), exited(1)},
			[]runner.Command{
				copyRunningConfig, makeOlddefconfig, keepRunningCopy, newOptionsHelp, removedOptionsHelp, saveOptions,
			},
			installFailed,
		},
		{
			"the pager",
			[]runnertest.Answer{exited(0), exited(0), exited(0), exited(0), exited(0), exited(0), exited(2)},
			[]runner.Command{
				copyRunningConfig, makeOlddefconfig, keepRunningCopy, newOptionsHelp, removedOptionsHelp, saveOptions,
				pageOptions,
			},
			"less exited with status 2",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := optionsRun(t, tt.answers, 'o', ui.KeyEnter)

			outcome, commands, _ := configured(t, run)
			assert.Equal(t, pipeline.Success(), outcome, "the question again")
			assert.Equal(t, tt.commands, commands)
			assert.Contains(t, run.out.String(), "==> "+tt.said+"\n"+buildQuestion+"build with it\n")
		})
	}
}
