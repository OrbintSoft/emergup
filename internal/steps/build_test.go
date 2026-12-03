// SPDX-License-Identifier: GPL-3.0-or-later

package steps_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/OrbintSoft/emergup/internal/config"
	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/runner/runnertest"
)

// The build step, the release that buildRun builds, the file in which the
// build writes it, and the build's command with Portage's MAKEOPTS.
const (
	buildName          = "build"
	newRelease         = "6.12.8-gentoo"
	newReleaseFile     = "usr/src/linux-6.12.8-gentoo/include/config/kernel.release"
	buildWithMakeopts  = "make -j6 -l6"
	portageMakeopts    = "-j6 -l6\n"
	makeoptsNotFoundAt = "could not find Portage's MAKEOPTS: "
)

// The commands of the build of buildRun.
//
//nolint:gochecknoglobals // The commands every build of buildRun runs.
var (
	makeoptsQuery = runner.Command{Args: []string{portageq, "envvar", "MAKEOPTS"}, Mode: runner.Capture, Root: false}
	buildKernel   = runner.Command{
		Args: []string{makeProgram, "-j6", "-l6"}, Mode: runner.Stream, Root: true, Dir: newTree,
	}
)

// buildRun returns a kernelBackupRun whose build, make with Portage's
// MAKEOPTS -j6 -l6, builds the release 6.12.8-gentoo in the tree select
// selects, linux-6.12.8-gentoo.
func buildRun(t *testing.T) *kernelRun {
	t.Helper()

	run := kernelBackupRun(t)
	run.writes = map[string][2]string{buildWithMakeopts: {newReleaseFile, newRelease + "\n"}}

	return run
}

// built runs the select step of run, which selects the newest tree, then,
// with backup, its backup step, then its build step, all of the same
// steps, the build's commands answered with answers. It returns how the
// build ended, the commands it ran, without their input, and what each
// read; the output is the build's alone.
func built(t *testing.T, run *kernelRun, backup bool, answers ...runnertest.Answer) (
	pipeline.Outcome, []runner.Command, []string,
) {
	t.Helper()

	all := run.steps(t)
	require.Equal(t, pipeline.Success(), stepNamed(t, all, selectName).Run(t.Context(), run.env()))

	if backup {
		run.runner.Script(printed(vdbPath))
		require.Equal(t, pipeline.Success(), stepNamed(t, all, backupName).Run(t.Context(), run.env()))
	}

	before := len(run.runner.Commands())
	run.runner.Script(answers...)
	run.out.Reset()

	outcome := stepNamed(t, all, buildName).Run(t.Context(), run.env())

	return outcome, plain(run.runner.Commands()[before:]), run.runner.Inputs()[before:]
}

func TestBuildTakesItsConfiguration(t *testing.T) {
	t.Parallel()

	run := buildRun(t)
	step := run.step(t, buildName)

	assert.True(t, step.Enabled())
	assert.Equal(t, "build the new kernel", step.Title())

	_, isSelfConfirming := step.(pipeline.SelfConfirming)
	assert.False(t, isSelfConfirming, "the run asks whether to run it")

	disabled := buildRun(t)
	disabled.cfg.Kernel.Steps.Build.Enabled = false
	assert.False(t, disabled.step(t, buildName).Enabled())
}

func TestBuildBuildsInTheTreeWithPortagesMakeopts(t *testing.T) {
	t.Parallel()

	run := buildRun(t)

	outcome, commands, _ := built(t, run, false, printed(portageMakeopts))
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{makeoptsQuery, buildKernel}, commands,
		"the query unprivileged, the build in the tree as root")
	assert.Equal(t, "==> the release built is "+newRelease+"\n", run.out.String())
}

func TestBuildAddsTheReleaseToTheRecordOfTheUpgrade(t *testing.T) {
	t.Parallel()

	run := buildRun(t)

	outcome, commands, inputs := built(t, run, true, printed(portageMakeopts))
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{makeoptsQuery, buildKernel, saveRecord}, commands)
	assert.Equal(t, recordOf(newRelease), record(t, inputs[2]))
}

func TestBuildTakesTheJobsOfItsCommand(t *testing.T) {
	t.Parallel()

	run := buildRun(t)
	run.cfg.Kernel.Steps.Build = config.KernelBuild{
		Step: config.Step{Enabled: true, Command: []string{makeProgram, llvmOption, "-j2"}}, PortageMakeopts: false,
	}
	run.writes = map[string][2]string{"make " + llvmOption + " -j2": {newReleaseFile, newRelease + "\n"}}

	outcome, commands, _ := built(t, run, false)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{{
		Args: []string{makeProgram, llvmOption, "-j2"}, Mode: runner.Stream, Root: true, Dir: newTree,
	}}, commands, "no MAKEOPTS asked for")
}

func TestBuildWithoutMakeoptsInPortage(t *testing.T) {
	t.Parallel()

	run := buildRun(t)
	run.writes = map[string][2]string{makeProgram: {newReleaseFile, newRelease + "\n"}}

	unset := runnertest.Answer{Result: runner.Result{ExitCode: 1, Output: []byte("\n")}}

	outcome, commands, _ := built(t, run, false, unset)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{
		makeoptsQuery, {Args: []string{makeProgram}, Mode: runner.Stream, Root: true, Dir: newTree},
	}, commands, "portageq envvar says that a variable is not set with its status 1")
}

// buildFailure is a build that fails: with or without a backup, the
// release its make writes (nil: the usual one, "": none), the answers of
// its commands, its reason, and the commands it ran.
type buildFailure struct {
	name     string
	backup   bool
	release  *string
	answers  []runnertest.Answer
	want     string
	commands []runner.Command
}

// buildFailures are the ways a build fails.
func buildFailures() []buildFailure {
	return []buildFailure{
		{
			"when MAKEOPTS cannot be found", false, nil,
			[]runnertest.Answer{exited(2)},
			makeoptsNotFoundAt + "portageq exited with status 2",
			[]runner.Command{makeoptsQuery},
		},
		{
			"when portageq does not run", false, nil,
			[]runnertest.Answer{{Err: errNoPortageq}},
			makeoptsNotFoundAt + errNoPortageq.Error(),
			[]runner.Command{makeoptsQuery},
		},
		{
			"when make fails", false, nil,
			[]runnertest.Answer{printed(portageMakeopts), exited(2)},
			"make exited with status 2",
			[]runner.Command{makeoptsQuery, buildKernel},
		},
		{
			"without the release built", false, new(""),
			[]runnertest.Answer{printed(portageMakeopts)},
			"could not read the release built in linux-6.12.8-gentoo: open " + newReleaseFile + ": file does not exist",
			[]runner.Command{makeoptsQuery, buildKernel},
		},
		{
			"with an empty release", false, new(" \n"),
			[]runnertest.Answer{printed(portageMakeopts)},
			"the release built in linux-6.12.8-gentoo is empty: /" + newReleaseFile,
			[]runner.Command{makeoptsQuery, buildKernel},
		},
		{
			"when the record is not saved", true, nil,
			[]runnertest.Answer{printed(portageMakeopts), exited(0), exited(1)},
			installFailed,
			[]runner.Command{makeoptsQuery, buildKernel, saveRecord},
		},
	}
}

func TestBuildFails(t *testing.T) {
	t.Parallel()

	for _, tt := range buildFailures() {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := buildRun(t)

			switch {
			case tt.release == nil:
			case *tt.release == "":
				run.writes = nil
			default:
				run.writes = map[string][2]string{buildWithMakeopts: {newReleaseFile, *tt.release}}
			}

			outcome, commands, _ := built(t, run, tt.backup, tt.answers...)
			assert.Equal(t, pipeline.Fail(tt.want), outcome)
			assert.Equal(t, tt.commands, commands)
		})
	}
}

// errNoPortageq is the error of a portageq that could not run.
var errNoPortageq = errors.New("portageq: no such program")

func TestBuildFailsWithoutATreeToBuild(t *testing.T) {
	t.Parallel()

	run := buildRun(t)
	step := run.step(t, buildName)
	before := len(run.runner.Commands())

	assert.Equal(t, pipeline.Fail("no tree was chosen to build"), step.Run(t.Context(), run.env()))
	assert.Empty(t, run.runner.Commands()[before:])
}

func TestBuildPretend(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		makeopts bool
		answers  []runnertest.Answer
		lines    []string
		commands []runner.Command
		err      string
	}{
		{
			"with Portage's MAKEOPTS", true,
			[]runnertest.Answer{printed(portageMakeopts)},
			[]string{"would run in the chosen tree, as root: make -j6 -l6"},
			[]runner.Command{makeoptsQuery},
			"",
		},
		{
			"without them", false, nil,
			[]string{"would run in the chosen tree, as root: make"},
			nil, "",
		},
		{
			"when MAKEOPTS cannot be found", true,
			[]runnertest.Answer{exited(2)},
			nil,
			[]runner.Command{makeoptsQuery},
			makeoptsNotFoundAt + "portageq exited with status 2",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := buildRun(t)
			run.cfg.Kernel.Steps.Build.PortageMakeopts = tt.makeopts
			step := run.step(t, buildName)
			run.runner = runnertest.Fake{}
			run.runner.Script(tt.answers...)

			lines, err := step.Pretend(t.Context(), run.env())
			if tt.err != "" {
				require.EqualError(t, err, tt.err)
			} else {
				require.NoError(t, err)
			}

			assert.Equal(t, tt.lines, lines)
			assert.Equal(t, tt.commands, run.runner.Commands(), "nothing run but the query")
		})
	}
}
