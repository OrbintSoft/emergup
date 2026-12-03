// SPDX-License-Identifier: GPL-3.0-or-later

package steps_test

import (
	"io/fs"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/runner/runnertest"
	"github.com/OrbintSoft/emergup/internal/ui"
)

// A graphical tool, the variable of a Wayland session, and the mode of a
// file only its owner reads, which several tests share.
const (
	meldProgram    = "meld"
	waylandDisplay = "WAYLAND_DISPLAY"
	rootOnlyMode   = "--mode=0600"
	installProgram = "install"
)

// The configure step, the tree it configures in configureRun, and the
// configurations of its tests: the running kernel's, and the new tree's
// once olddefconfig, or the configuration tool, has made it.
const (
	configureName = "configure"
	newTree       = "/usr/src/linux-6.12.8-gentoo"
	newConfig     = newTree + "/.config"
	newConfigFile = "usr/src/linux-6.12.8-gentoo/.config"
	runningCopy   = kernelRunDir + "/config-6.12.5-gentoo"
	configOfRun   = "# Automatically generated file; DO NOT EDIT.\nCONFIG_64BIT=y\n# CONFIG_EXPERT is not set\n" +
		"CONFIG_HZ=250\nCONFIG_OLD_DRIVER=m\n"
	configuredNew = "CONFIG_64BIT=y\n# CONFIG_EXPERT is not set\nCONFIG_HZ=300\nCONFIG_NEW_A=y\n" +
		"# CONFIG_NEW_B is not set\n"
	configuredTool = "CONFIG_64BIT=y\nCONFIG_EXPERT=y\nCONFIG_HZ=250\nCONFIG_OLD_DRIVER=m\nCONFIG_NEW_A=y\n"
	counted        = "==> 2 new options, 1 removed and 1 changed, against the running kernel's configuration\n"
	buildQuestion  = "==> Build with this configuration? [B/o/v/t/l/a/?] "
	keepQuestion   = "==> linux-6.12.8-gentoo already has a configuration, from an earlier attempt: keep it? [Y/r/a/?] "
	olddefconfig   = "make olddefconfig"
	menuconfig     = "make menuconfig"
	makeProgram    = "make"
)

// The commands of configure in configureRun.
//
//nolint:gochecknoglobals // The commands every configure of configureRun runs.
var (
	copyRunningConfig = elevated("install", "-D", "--mode=0644", "/dev/stdin", newConfig)
	makeOlddefconfig  = runner.Command{
		Args: []string{makeProgram, "olddefconfig"}, Mode: runner.Stream, Root: true, Dir: newTree,
	}
	openTool = runner.Command{
		Args: []string{makeProgram, "menuconfig"}, Mode: runner.Terminal, Root: true, Dir: newTree,
	}
	keepRunningCopy = write(false, runningCopy)
	viewDiff        = runner.Command{
		Args: []string{"diff", "--unified", "--color=auto", runningCopy, newConfig}, Mode: runner.Terminal, Root: false,
	}
)

// configureRun returns a run whose select selects the newest tree,
// linux-6.12.8-gentoo, its keyboard answering with keys after that, and
// whose running kernel's configuration is configOfRun: olddefconfig makes
// the new tree's configuredNew, and the configuration tool
// configuredTool.
func configureRun(t *testing.T, keys ...rune) *kernelRun {
	t.Helper()

	run := selectRun(t, append([]rune{ui.KeyEnter}, keys...)...)
	run.root["proc/config.gz"] = gzipped(t, configOfRun)
	run.root["usr/src/linux-6.12.8-gentoo/Makefile"] = makefile(6, 12, 8, "-gentoo")
	run.root["usr/src/linux-6.12.8-gentoo/arch/x86/Kconfig"] = &fstest.MapFile{Data: []byte("config X86\n")}
	run.writes = map[string][2]string{
		olddefconfig: {newConfigFile, configuredNew},
		menuconfig:   {newConfigFile, configuredTool},
	}

	return run
}

// configured runs the select step of run, then its configure step, both
// of the same steps, and returns how configure ended, the commands it
// ran, without their input, and what each read; the output is configure's
// alone.
func configured(t *testing.T, run *kernelRun) (pipeline.Outcome, []runner.Command, []string) {
	t.Helper()

	all := run.steps(t)
	require.Equal(t, pipeline.Success(), stepNamed(t, all, selectName).Run(t.Context(), run.env()))

	before := len(run.runner.Commands())
	run.out.Reset()

	outcome := stepNamed(t, all, configureName).Run(t.Context(), run.env())

	return outcome, plain(run.runner.Commands()[before:]), run.runner.Inputs()[before:]
}

func TestConfigureTakesItsConfiguration(t *testing.T) {
	t.Parallel()

	run := configureRun(t)
	step := run.step(t, configureName)

	assert.True(t, step.Enabled())
	assert.Equal(t, "configure the new kernel", step.Title())

	confirms, isSelfConfirming := step.(pipeline.SelfConfirming)
	require.True(t, isSelfConfirming)
	assert.True(t, confirms.ConfirmsItself(), "the step asks once it has made the configuration")

	disabled := configureRun(t)
	disabled.cfg.Kernel.Steps.Configure.Enabled = false
	assert.False(t, disabled.step(t, configureName).Enabled())
}

func TestConfigureMakesTheConfigurationFromTheRunningKernels(t *testing.T) {
	t.Parallel()

	run := configureRun(t, ui.KeyEnter)

	outcome, commands, inputs := configured(t, run)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{copyRunningConfig, makeOlddefconfig}, commands,
		"the running configuration copied, then olddefconfig in the tree, both as root")
	assert.Equal(t, configOfRun, inputs[0], "uncompressed")
	assert.Equal(t, counted+buildQuestion+"build with it\n", run.out.String())
}

func TestConfigureCountsOneOptionOfEachKind(t *testing.T) {
	t.Parallel()

	run := configureRun(t, ui.KeyEnter)
	run.writes[olddefconfig] = [2]string{newConfigFile, "CONFIG_64BIT=y\n# CONFIG_EXPERT is not set\n" +
		"CONFIG_HZ=250\nCONFIG_OLD_DRIVER=y\nCONFIG_NEW_A=m\n"}

	outcome, _, _ := configured(t, run)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, "==> 1 new option, 0 removed and 1 changed, against the running kernel's configuration\n"+
		buildQuestion+"build with it\n", run.out.String())
}

func TestConfigureKeepsTheConfigurationOfAnEarlierAttempt(t *testing.T) {
	t.Parallel()

	run := configureRun(t, ui.KeyEnter, ui.KeyEnter)
	run.root[newConfigFile] = &fstest.MapFile{Data: []byte(configuredTool)}

	outcome, commands, _ := configured(t, run)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{makeOlddefconfig}, commands, "olddefconfig on the configuration kept")
	assert.Equal(t, keepQuestion+"keep it\n"+counted+buildQuestion+"build with it\n", run.out.String())
}

func TestConfigureStartsAgainFromTheRunningConfiguration(t *testing.T) {
	t.Parallel()

	run := configureRun(t, 'r', ui.KeyEnter)
	run.root[newConfigFile] = &fstest.MapFile{Data: []byte(configuredTool)}

	outcome, commands, inputs := configured(t, run)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{copyRunningConfig, makeOlddefconfig}, commands)
	assert.Equal(t, configOfRun, inputs[0])
	assert.Equal(t, keepQuestion+"start again from the running kernel's\n"+counted+buildQuestion+"build with it\n",
		run.out.String())
}

func TestConfigureListsTheNewOptionsUnderYes(t *testing.T) {
	t.Parallel()

	run := configureRun(t)
	run.yes = true
	run.keys.silent = true

	outcome, commands, _ := configured(t, run)
	assert.Equal(t, pipeline.Outcome{
		Status: pipeline.Succeeded, Reason: "", Last: false,
		Notes: []pipeline.Note{{
			Text: "2 new options of linux-6.12.8-gentoo took the kernel's defaults:",
			Rows: []string{"CONFIG_NEW_A=y", "CONFIG_NEW_B is not set"},
		}},
	}, outcome)
	assert.Equal(t, []runner.Command{copyRunningConfig, makeOlddefconfig}, commands)
	assert.Equal(t, counted+"==> Build with this configuration? [B/o/v/t/l/a/?] build with it (--yes)\n", run.out.String())
}

func TestConfigureKeepsTheConfigurationUnderYes(t *testing.T) {
	t.Parallel()

	run := configureRun(t)
	run.yes = true
	run.keys.silent = true
	run.root[newConfigFile] = &fstest.MapFile{Data: []byte(configuredTool)}

	outcome, commands, _ := configured(t, run)
	assert.Equal(t, pipeline.Succeeded, outcome.Status)
	assert.Equal(t, []runner.Command{makeOlddefconfig}, commands)
	assert.Contains(t, run.out.String(), "keep it? [Y/r/a/?] keep it (--yes)\n")
}

func TestConfigureAnswers(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		keys     []rune
		existing bool
		commands []runner.Command
	}{
		{caseAbort, []rune{'a'}, false, []runner.Command{copyRunningConfig, makeOlddefconfig}},
		{caseCtrlC, []rune{ui.KeyInterrupt}, false, []runner.Command{copyRunningConfig, makeOlddefconfig}},
		{caseEndOfInput, nil, false, []runner.Command{copyRunningConfig, makeOlddefconfig}},
		{"abort at the configuration kept", []rune{'a'}, true, []runner.Command{}},
		{"the end of the input at the configuration kept", nil, true, []runner.Command{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := configureRun(t, tt.keys...)
			if tt.existing {
				run.root[newConfigFile] = &fstest.MapFile{Data: []byte(configuredTool)}
			}

			outcome, commands, _ := configured(t, run)
			assert.Equal(t, pipeline.Abort(aborted), outcome)
			assert.Equal(t, tt.commands, commands)
		})
	}
}

func TestConfigureShowsTheDifferences(t *testing.T) {
	t.Parallel()

	run := configureRun(t, 'v', 'v', ui.KeyEnter)
	run.runner.Script(exited(0), exited(0), exited(0), exited(0), exited(1), exited(2))

	outcome, commands, inputs := configured(t, run)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{copyRunningConfig, makeOlddefconfig, keepRunningCopy, viewDiff, viewDiff},
		commands, "the running configuration copied for the user once, the diff as the user")
	assert.Equal(t, configOfRun, inputs[2])
	assert.Equal(t, counted+buildQuestion+"view the differences\n"+buildQuestion+"view the differences\n"+
		"==> diff exited with status 2\n"+buildQuestion+"build with it\n", run.out.String(),
		"diff's status 1, differences found, is no failure")
}

func TestConfigureSaysWhenTheDifferencesCannotBeShown(t *testing.T) {
	t.Parallel()

	run := configureRun(t, 'v', ui.KeyEnter)
	run.runner.Script(exited(0), exited(0), exited(0), exited(1))

	outcome, commands, _ := configured(t, run)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{copyRunningConfig, makeOlddefconfig, keepRunningCopy}, commands,
		"no diff without the copy")
	assert.Equal(t, counted+buildQuestion+"view the differences\n==> "+installFailed+"\n"+buildQuestion+
		"build with it\n", run.out.String())
}

func TestConfigureShowsTheDifferencesInTheGraphicalTool(t *testing.T) {
	t.Parallel()

	run := configureRun(t, 'w', ui.KeyEnter)
	run.cfg.Kernel.Steps.Configure.VisualDiffCommand = []string{meldProgram, "--newtab"}
	run.environ = map[string]string{waylandDisplay: "wayland-0"}

	outcome, commands, _ := configured(t, run)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, runner.Command{
		Args: []string{meldProgram, "--newtab", runningCopy, newConfig}, Mode: runner.Terminal, Root: false,
	}, commands[3])
	assert.Contains(t, run.out.String(), "[B/o/v/w/t/l/a/?] view them in the graphical tool\n")
}

func TestConfigureOffersTheGraphicalToolOnlyInAGraphicalSession(t *testing.T) {
	t.Parallel()

	withoutTool := configureRun(t, ui.KeyEnter)
	withoutTool.environ = map[string]string{"DISPLAY": ":0"}

	outcome, _, _ := configured(t, withoutTool)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Contains(t, withoutTool.out.String(), buildQuestion, "no graphical tool set up")

	withoutSession := configureRun(t, ui.KeyEnter)
	withoutSession.cfg.Kernel.Steps.Configure.VisualDiffCommand = []string{meldProgram}
	withoutSession.environ = map[string]string{"DISPLAY": ""}

	outcome, _, _ = configured(t, withoutSession)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Contains(t, withoutSession.out.String(), buildQuestion, "no graphical session")
}

func TestConfigureOpensTheConfigurationTool(t *testing.T) {
	t.Parallel()

	run := configureRun(t, 't', ui.KeyEnter)

	outcome, commands, _ := configured(t, run)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{copyRunningConfig, makeOlddefconfig, openTool}, commands,
		"the tool in the tree, as root, on the terminal")
	assert.Equal(t, counted+buildQuestion+"open the configuration tool\n"+
		"==> 1 new option, 0 removed and 1 changed, against the running kernel's configuration\n"+
		buildQuestion+"build with it\n", run.out.String(), "counted again after the tool")
}

func TestConfigureSaysWhenTheToolFails(t *testing.T) {
	t.Parallel()

	run := configureRun(t, 't', ui.KeyEnter)
	run.runner.Script(exited(0), exited(0), exited(0), exited(2))

	outcome, _, _ := configured(t, run)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Contains(t, run.out.String(), "open the configuration tool\n==> make exited with status 2\n"+counted+
		buildQuestion+"build with it\n")
}

func TestConfigureListsTheFilesOfTheTree(t *testing.T) {
	t.Parallel()

	run := configureRun(t, 'l', ui.KeyEnter)

	outcome, _, _ := configured(t, run)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, counted+buildQuestion+"list the files of the tree\n"+
		"    .config  Makefile  arch/\n"+buildQuestion+"build with it\n", run.out.String())
}

func TestConfigureListsTheFilesOfTheTreeInRows(t *testing.T) {
	t.Parallel()

	run := configureRun(t, 'l', ui.KeyEnter)

	for _, dir := range []string{
		"Documentation", "block", "certs", "crypto", "drivers", "fs", "include", "init", "ipc", "kernel", "lib", "mm",
		"net", "scripts", "security", "sound", "tools", "usr", "virt",
	} {
		run.root["usr/src/linux-6.12.8-gentoo/"+dir+"/Makefile"] = &fstest.MapFile{Data: []byte("obj-y :=\n")}
	}

	outcome, _, _ := configured(t, run)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Contains(t, run.out.String(), "list the files of the tree\n"+
		"    .config  Documentation/  Makefile  arch/  block/  certs/  crypto/  drivers/\n"+
		"    fs/  include/  init/  ipc/  kernel/  lib/  mm/  net/  scripts/  security/\n"+
		"    sound/  tools/  usr/  virt/\n", "rows of no more than 76 characters")
}

// statFailing is a file system on which the file name cannot be looked
// at.
type statFailing struct {
	fstest.MapFS

	name string
}

// Stat implements fs.StatFS.
func (f statFailing) Stat(name string) (fs.FileInfo, error) {
	if name == f.name {
		return nil, &fs.PathError{Op: "stat", Path: name, Err: fs.ErrPermission}
	}

	return f.MapFS.Stat(name) //nolint:wrapcheck // the file system's own error
}

func TestConfigureFailsWhenItCannotTellWhetherTheTreeHasAConfiguration(t *testing.T) {
	t.Parallel()

	run := configureRun(t)
	all := run.steps(t)
	require.Equal(t, pipeline.Success(), stepNamed(t, all, selectName).Run(t.Context(), run.env()))

	env := run.env()
	env.Root = statFailing{MapFS: run.root, name: newConfigFile}
	before := len(run.runner.Commands())

	assert.Equal(t, pipeline.Fail("could not read the configuration of linux-6.12.8-gentoo: stat "+newConfigFile+
		": permission denied"), stepNamed(t, all, configureName).Run(t.Context(), env))
	assert.Empty(t, run.runner.Commands()[before:], "nothing copied over it")
}

func TestConfigureFails(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		change   func(fstest.MapFS)
		answers  []runnertest.Answer
		want     string
		commands []runner.Command
	}{
		{
			"without the running configuration", func(root fstest.MapFS) { delete(root, "proc/config.gz") }, nil,
			"the running kernel's configuration is in neither /proc/config.gz nor " + bootConfig,
			[]runner.Command{},
		},
		{
			"when the running configuration is not copied", nil,
			[]runnertest.Answer{exited(1)},
			installFailed,
			[]runner.Command{copyRunningConfig},
		},
		{
			"when olddefconfig fails", nil,
			[]runnertest.Answer{exited(0), exited(2)},
			"make exited with status 2",
			[]runner.Command{copyRunningConfig, makeOlddefconfig},
		},
		{
			"when the configuration made cannot be read", nil,
			[]runnertest.Answer{exited(0), exited(0)},
			"could not read the configuration of linux-6.12.8-gentoo: open " + newConfigFile + ": file does not exist",
			[]runner.Command{copyRunningConfig, makeOlddefconfig},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := configureRun(t)
			if tt.change != nil {
				tt.change(run.root)
			}

			if tt.name == "when the configuration made cannot be read" {
				delete(run.writes, olddefconfig)
			}

			all := run.steps(t)
			require.Equal(t, pipeline.Success(), stepNamed(t, all, selectName).Run(t.Context(), run.env()))

			before := len(run.runner.Commands())
			run.runner.Script(tt.answers...)

			assert.Equal(t, pipeline.Fail(tt.want), stepNamed(t, all, configureName).Run(t.Context(), run.env()))
			assert.Equal(t, tt.commands, plain(run.runner.Commands()[before:]))
		})
	}
}

func TestConfigureFailsWithoutATreeToBuild(t *testing.T) {
	t.Parallel()

	run := configureRun(t)
	step := run.step(t, configureName)
	before := len(run.runner.Commands())

	assert.Equal(t, pipeline.Fail("no tree was chosen to build"), step.Run(t.Context(), run.env()))
	assert.Empty(t, run.runner.Commands()[before:])
}

func TestConfigurePretend(t *testing.T) {
	t.Parallel()

	run := configureRun(t)
	run.keys.silent = true
	step := run.step(t, configureName)
	before := len(run.runner.Commands())

	lines, err := step.Pretend(t.Context(), run.env())
	require.NoError(t, err)
	assert.Equal(t, []string{
		"would copy the running kernel's configuration, from /proc/config.gz, into the chosen tree, " +
			"unless the tree has one, then run in the tree, as root: make olddefconfig",
		"then would ask whether to build with it",
	}, lines)
	assert.Empty(t, run.runner.Commands()[before:], "nothing run")

	delete(run.root, "proc/config.gz")

	lines, err = step.Pretend(t.Context(), run.env())
	require.NoError(t, err)
	assert.Equal(t, []string{
		"the running kernel's configuration is in neither /proc/config.gz nor " + bootConfig + ": the step would fail",
	}, lines)
}
