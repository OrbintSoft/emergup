// SPDX-License-Identifier: GPL-3.0-or-later

package steps_test

import (
	"bytes"
	"context"
	"io/fs"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/OrbintSoft/emergup/internal/ai"
	"github.com/OrbintSoft/emergup/internal/config"
	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/runner/runnertest"
	"github.com/OrbintSoft/emergup/internal/steps"
	"github.com/OrbintSoft/emergup/internal/ui"
)

// The running kernel of the tests, built from sources, and what the tests
// look for.
const (
	runningRelease  = "6.12.5-gentoo"
	runningTree     = "/usr/src/linux-6.12.5-gentoo"
	runningPackage  = "sys-kernel/gentoo-sources-6.12.5"
	runningBuild    = "lib/modules/6.12.5-gentoo/build"
	runningInherits = "var/db/pkg/sys-kernel/gentoo-sources-6.12.5/INHERITED"
	// sbinGrubMkconfig is where Gentoo installs grub-mkconfig, which root
	// runs.
	sbinGrubMkconfig = "usr/sbin/grub-mkconfig"
	linuxHeaders     = "sys-kernel/linux-headers"
	sourcesName      = "sources"
	noPackageFound   = "no package owns " + runningTree
	alonePrefix      = "==> the package of the running kernel's sources is not known ("
	noDatabase       = "could not find the installed packages: portageq exited with status 1"
	installFailed    = "install exited with status 1"
	makeFailed       = "make exited with status 2"
)

// The queries that find the running kernel.
var (
	//nolint:gochecknoglobals // The query every kernel run makes.
	unameQuery = runner.Command{Args: []string{"uname", "-r"}, Mode: runner.Capture, Root: false}
	//nolint:gochecknoglobals // The query of the package of the tree.
	treeOwner = runner.Command{Args: ownersArgs(runningTree), Mode: runner.Query, Root: false}
	//nolint:gochecknoglobals // The query of the package database.
	databaseQuery = runner.Command{Args: []string{portageq, "vdb_path"}, Mode: runner.Capture, Root: false}
)

// printed is the answer of a command that succeeds printing output.
func printed(output string) runnertest.Answer {
	return runnertest.Answer{Result: runner.Result{ExitCode: 0, Output: []byte(output)}}
}

// exited is the answer of a command that exits with code.
func exited(code int) runnertest.Answer {
	return runnertest.Answer{Result: runner.Result{ExitCode: code}}
}

// kernelRun is a run of `emergup kernel`, in the run directory
// kernelRunDir, whose user's environment is environ.
type kernelRun struct {
	cfg     config.Config
	root    fstest.MapFS
	yes     bool
	keys    keys
	runner  runnertest.Fake
	out     bytes.Buffer
	environ map[string]string
	// writes is what a command, by its command line, writes into a file
	// of root once it has succeeded: the file, and what it writes; removes
	// is the file or directory of root, with what is under it, that a
	// command removes once it has run, even if it then fails, as an rm
	// that removed some of its files does.
	writes  map[string][2]string
	removes map[string]string
	// onPath are the programs on the invoking user's PATH.
	onPath []string
	// backend, when set, is the AI backend of the run's assistant, and
	// limits what its investigations may do.
	backend ai.Backend
	limits  ai.Limits
}

// kernelRunDir is the run directory of a kernelRun.
const kernelRunDir = "/home/tester/.local/state/emergup/runs/2026-11-24T10-12-00"

// writingRunner runs commands with a fake runner, and then writes into
// root what writes says each one that succeeds writes, and removes from it
// what removes says each one that ran removes, as the command would.
type writingRunner struct {
	fake    *runnertest.Fake
	root    fstest.MapFS
	writes  map[string][2]string
	removes map[string]string
}

// Run implements runner.Runner.
func (w writingRunner) Run(ctx context.Context, cmd runner.Command) (runner.Result, error) {
	result, err := w.fake.Run(ctx, cmd)
	if err != nil {
		return result, err //nolint:wrapcheck // the fake's own error
	}

	if removed, isRemoving := w.removes[strings.Join(cmd.Args, " ")]; isRemoving {
		for name := range w.root {
			if name == removed || strings.HasPrefix(name, removed+"/") {
				delete(w.root, name)
			}
		}
	}

	if written, isWriting := w.writes[strings.Join(cmd.Args, " ")]; isWriting && result.ExitCode == 0 {
		w.root[written[0]] = &fstest.MapFile{Data: []byte(written[1])}
	}

	return result, nil
}

// newKernelRun returns a run on a system whose running kernel was built
// from the sources of gentoo-sources and that boots with GRUB, whose
// grub-mkconfig is not on the invoking user's PATH, while qfile is, with the default
// configuration and a keyboard that answers with keys. Its runner answers
// the queries that find the running kernel.
func newKernelRun(t *testing.T, keys ...rune) *kernelRun {
	t.Helper()

	run := &kernelRun{cfg: config.Default(), root: fstest.MapFS{
		runningBuild:         {Data: []byte(runningTree), Mode: fs.ModeSymlink},
		runningInherits:      {Data: []byte("kernel-2 toolchain-funcs\n")},
		sbinGrubMkconfig:     {Data: []byte("#!/bin/sh\n"), Mode: 0o755},
		"boot/grub/grub.cfg": {Data: []byte("menuentry\n")},
	}}
	run.keys.t = t
	run.keys.keys = keys
	run.onPath = []string{qfile}
	run.runner.Script(found()...)

	return run
}

// qfile is the program of portage-utils that finds the packages that own
// files, which the runs of the tests have, unless a test takes it away.
const qfile = "qfile"

// onlyQfile finds qfile alone on the invoking user's PATH.
func onlyQfile(file string) (string, error) {
	if file == qfile {
		return "/usr/bin/" + qfile, nil
	}

	return "", exec.ErrNotFound
}

// ownersArgs returns the command line that asks qfile which installed
// packages own files.
func ownersArgs(files ...string) []string {
	return append([]string{qfile, "--verbose", "--nocolor", "--root=/", "--"}, files...)
}

// found answers the queries that find the running kernel of newKernelRun.
func found() []runnertest.Answer {
	return []runnertest.Answer{
		printed(runningRelease + "\n"), printed(runningPackage + ": " + runningTree + "\n"), printed("/var/db/pkg\n"),
	}
}

func (r *kernelRun) env() pipeline.Env {
	printer := ui.Printer{Out: &r.out, Colors: config.Default().Colors, Color: false, Log: nil}

	return pipeline.Env{
		Runner:  writingRunner{fake: &r.runner, root: r.root, writes: r.writes, removes: r.removes},
		Printer: printer,
		Menu:    ui.Menu{Printer: printer, Keyboard: &r.keys, Yes: r.yes},
		Now:     func() time.Time { return now },
		Root:    r.root,
		LookPath: func(file string) (string, error) {
			if slices.Contains(r.onPath, file) {
				return "/usr/bin/" + file, nil
			}

			return "", exec.ErrNotFound
		},
		LookupEnv: func(name string) (string, bool) {
			value, isSet := r.environ[name]

			return value, isSet
		},
	}
}

// steps returns the steps of the run, once it has found the running
// kernel.
func (r *kernelRun) steps(t *testing.T) []pipeline.Step {
	t.Helper()

	return r.plan(t).Steps
}

// plan returns the plan of the run, once it has found the running kernel.
func (r *kernelRun) plan(t *testing.T) steps.Plan {
	t.Helper()

	plan, err := steps.Kernel(t.Context(), r.env(), r.cfg, steps.Options{
		RunDir: kernelRunDir, Assistant: r.assistant(), Limits: r.limits,
	})
	require.NoError(t, err)

	return plan
}

// assistant returns the assistant of the run, which asks on its menu with
// aProfile as the profile: nil without a backend.
func (r *kernelRun) assistant() *ai.Assistant {
	if r.backend == nil {
		return nil
	}

	return &ai.Assistant{
		Backend: r.backend, Menu: r.env().Menu, Extras: ai.Extras{},
		Profile: func(context.Context) (ai.Part, error) { return aProfile(), nil },
	}
}

// step returns the step of the run called name.
//
//nolint:ireturn // The step as the pipeline sees it.
func (r *kernelRun) step(t *testing.T, name string) pipeline.Step {
	t.Helper()

	for _, step := range r.steps(t) {
		if step.Name() == name {
			return step
		}
	}

	t.Fatal("no step " + name)

	return nil
}

// sourcesUpdate returns the command that updates packages, with --pretend
// or not.
func sourcesUpdate(pretend bool, packages ...string) runner.Command {
	args := []string{emerge, verboseFlag, updateFlag, oneshotFlag}
	command := runner.Command{Args: nil, Mode: runner.Stream, Root: true}

	if pretend {
		args = append(args, pretendFlag)
		command.Mode, command.Root = runner.StreamCapture, false
	}

	command.Args = append(append(args, "--color=n"), packages...)

	return command
}

// queries are the commands that find the running kernel of newKernelRun.
func queries() []runner.Command {
	return []runner.Command{unameQuery, treeOwner, databaseQuery}
}

func TestKernelHasItsStepsInOrder(t *testing.T) {
	t.Parallel()

	run := newKernelRun(t)

	assert.Equal(t, config.KernelStepNames(), names(run.steps(t)), "a step for each of [kernel.steps], in order")
	assert.Equal(t, queries(), run.runner.Commands(), "the queries change nothing: they run unprivileged")
}

func TestKernelStepsTakeTheirConfiguration(t *testing.T) {
	t.Parallel()

	run := newKernelRun(t)
	step := run.step(t, sourcesName)

	assert.True(t, step.Enabled())
	assert.Equal(t, "update the kernel sources", step.Title())

	confirms, isSelfConfirming := step.(pipeline.SelfConfirming)
	require.True(t, isSelfConfirming)
	assert.True(t, confirms.ConfirmsItself(), "the pipeline does not ask before the pretend")

	disabled := newKernelRun(t)
	disabled.cfg.Kernel.Steps.Sources.Enabled = false
	assert.False(t, disabled.step(t, sourcesName).Enabled())
}

func TestSourcesUpdatesTheRunningKernelsPackageAndTheHeaders(t *testing.T) {
	t.Parallel()

	run := newKernelRun(t, ui.KeyEnter)
	step := run.step(t, sourcesName)
	run.runner.Script(printed("Total: 1 package (1 in new slot)\n"))

	outcome := step.Run(t.Context(), run.env())
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, append(queries(),
		sourcesUpdate(true, kernelSources, linuxHeaders), sourcesUpdate(false, kernelSources, linuxHeaders),
	), run.runner.Commands(), "the pretend unprivileged, shown and read; the update elevated")
	assert.Equal(t, updateQuestion+"update them\n", run.out.String())
}

func TestSourcesTakesTheUsualAnswerWithYes(t *testing.T) {
	t.Parallel()

	run := newKernelRun(t)
	run.yes = true
	run.keys.silent = true
	step := run.step(t, sourcesName)
	run.runner.Script(printed("Total: 1 package (1 in new slot)\n"))

	assert.Equal(t, pipeline.Success(), step.Run(t.Context(), run.env()))
	assert.Equal(t, updateQuestion+"update them (--yes)\n", run.out.String())
}

func TestSourcesSkips(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		keys    []rune
		pretend string
		outcome pipeline.Outcome
		ran     int
	}{
		{"with nothing to update", nil, "Total: 0 packages\n", pipeline.Skip("nothing to update"), 1},
		{"at the question", []rune{'s'}, "Total: 1 package\n", pipeline.Skip("you chose not to update"), 1},
		{caseAbort, []rune{'a'}, "Total: 1 package\n", pipeline.Abort("you aborted the run"), 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := newKernelRun(t, tt.keys...)
			step := run.step(t, sourcesName)
			run.runner.Script(printed(tt.pretend))

			assert.Equal(t, tt.outcome, step.Run(t.Context(), run.env()))
			assert.Len(t, run.runner.Commands(), len(queries())+tt.ran)
		})
	}
}

func TestSourcesNamesEachPackageOnce(t *testing.T) {
	t.Parallel()

	run := newKernelRun(t)
	run.cfg.Kernel.Steps.Sources.Packages = config.Entries{linuxHeaders, kernelSources}
	run.keys.silent = true
	run.runner.Script(printed("Total: 0 packages\n"))

	run.step(t, sourcesName).Run(t.Context(), run.env())
	assert.Equal(t, append(queries(), sourcesUpdate(true, kernelSources, linuxHeaders)), run.runner.Commands())
}

func TestSourcesUpdatesThePackageWhateverItsVersion(t *testing.T) {
	t.Parallel()

	for _, version := range []string{"6.12.5-r1", candidateVersion, "6.12.5_p1-r2", "9999", "6.12.5a"} {
		t.Run(version, func(t *testing.T) {
			t.Parallel()

			pkg := "sys-kernel/gentoo-sources-" + version
			run := newKernelRun(t)
			run.runner = runnertest.Fake{}
			run.runner.Script(printed(runningRelease+"\n"), printed(pkg+": "+runningTree+"\n"),
				printed("/var/db/pkg\n"), printed("Total: 0 packages\n"))
			run.keys.silent = true

			run.step(t, sourcesName).Run(t.Context(), run.env())
			assert.Equal(t, sourcesUpdate(true, kernelSources, linuxHeaders), run.runner.Commands()[3])
		})
	}
}

func TestSourcesFollowsARelativeLinkToTheTree(t *testing.T) {
	t.Parallel()

	run := newKernelRun(t)
	run.root[runningBuild] = &fstest.MapFile{Data: []byte("../../../usr/src/linux-6.12.5-gentoo"), Mode: fs.ModeSymlink}

	run.steps(t)
	assert.Equal(t, queries(), run.runner.Commands())
}

func TestSourcesUpdatesThePackagesAloneWithoutTheRunningKernelsPackage(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		answers []runnertest.Answer
		build   *fstest.MapFile
		queries []runner.Command
		why     string
	}{
		{
			"when the running kernel has no tree",
			[]runnertest.Answer{printed(runningRelease + "\n")},
			nil,
			[]runner.Command{unameQuery},
			"there is no /lib/modules/6.12.5-gentoo/build",
		},
		{
			"when the tree is not a link",
			[]runnertest.Answer{printed(runningRelease + "\n")},
			&fstest.MapFile{Data: nil, Mode: fs.ModeDir},
			[]runner.Command{unameQuery},
			"/lib/modules/6.12.5-gentoo/build is not a link to the tree",
		},
		{
			"when no package owns the tree",
			[]runnertest.Answer{printed(runningRelease + "\n"), exited(1)},
			&fstest.MapFile{Data: []byte(runningTree), Mode: fs.ModeSymlink},
			[]runner.Command{unameQuery, treeOwner},
			noPackageFound,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := newKernelRun(t, ui.KeyEnter)
			run.runner = runnertest.Fake{}
			run.runner.Script(tt.answers...)
			delete(run.root, runningBuild)

			if tt.build != nil {
				run.root[runningBuild] = tt.build
			}

			step := run.step(t, sourcesName)
			assert.Equal(t, tt.queries, run.runner.Commands())

			run.runner.Script(printed("Total: 1 package (1 upgrade)\n"))

			assert.Equal(t, pipeline.Success(), step.Run(t.Context(), run.env()))
			assert.Equal(t, append(tt.queries, sourcesUpdate(true, linuxHeaders), sourcesUpdate(false, linuxHeaders)),
				run.runner.Commands())
			assert.Equal(t, alonePrefix+tt.why+"): only the packages listed in packages are updated\n"+
				updateQuestion+"update them\n", run.out.String())
		})
	}
}

func TestSourcesHasNothingToUpdateWithoutAnyPackage(t *testing.T) {
	t.Parallel()

	run := newKernelRun(t)
	run.cfg.Kernel.Steps.Sources.Packages = config.Entries{}
	run.runner = runnertest.Fake{}
	run.runner.Script(printed(runningRelease+"\n"), exited(1))
	run.keys.silent = true

	step := run.step(t, sourcesName)

	gated, mayBeUnavailable := step.(pipeline.MayBeUnavailable)
	require.True(t, mayBeUnavailable)
	assert.Equal(t, "nothing to update: "+noPackageFound+", and packages lists none", gated.Unavailable(run.env()))

	lines, err := step.Pretend(t.Context(), run.env())
	require.NoError(t, err)
	assert.Equal(t, []string{
		"nothing to update: " + noPackageFound + ", and packages lists none, so the step would be skipped",
	}, lines)
	assert.Len(t, run.runner.Commands(), 2, "only the queries")
}

func TestSourcesIsAvailableWithAPackage(t *testing.T) {
	t.Parallel()

	run := newKernelRun(t)
	run.cfg.Kernel.Steps.Sources.Packages = config.Entries{}

	gated, mayBeUnavailable := run.step(t, sourcesName).(pipeline.MayBeUnavailable)
	require.True(t, mayBeUnavailable)
	assert.Empty(t, gated.Unavailable(run.env()), "the running kernel's package is one")
}

func TestSourcesPretendShowsBothCommands(t *testing.T) {
	t.Parallel()

	run := newKernelRun(t)
	run.keys.silent = true

	lines, err := run.step(t, sourcesName).Pretend(t.Context(), run.env())
	require.NoError(t, err)
	assert.Equal(t, []string{
		"emerge --verbose --update --oneshot --pretend --color=n sys-kernel/gentoo-sources sys-kernel/linux-headers",
		"then, once confirmed: emerge --verbose --update --oneshot --color=n " +
			"sys-kernel/gentoo-sources sys-kernel/linux-headers",
	}, lines)
	assert.Equal(t, queries(), run.runner.Commands(), "emerge does not run")
}

func TestSourcesPretendSaysWhenItUpdatesThePackagesAlone(t *testing.T) {
	t.Parallel()

	run := newKernelRun(t)
	run.runner = runnertest.Fake{}
	run.runner.Script(printed(runningRelease+"\n"), exited(1))
	run.keys.silent = true

	lines, err := run.step(t, sourcesName).Pretend(t.Context(), run.env())
	require.NoError(t, err)
	assert.Equal(t, []string{
		"the package of the running kernel's sources is not known (" + noPackageFound +
			"): only the packages listed in packages are updated",
		"emerge --verbose --update --oneshot --pretend --color=n sys-kernel/linux-headers",
		"then, once confirmed: emerge --verbose --update --oneshot --color=n sys-kernel/linux-headers",
	}, lines)
}

func TestKernelRefusesADistributionKernel(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		pkg      string
		inherits string
	}{
		{"built by its package", "sys-kernel/gentoo-kernel-6.12.5", "kernel-build kernel-install toolchain-funcs\n"},
		{"installed from a binary", "sys-kernel/gentoo-kernel-bin-6.12.5", "kernel-install unpacker\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := newKernelRun(t)
			run.runner = runnertest.Fake{}
			run.runner.Script(printed("6.12.5-gentoo-dist\n"), printed(tt.pkg+": /usr/src/linux-6.12.5-gentoo-dist\n"),
				printed("/var/db/pkg\n"))
			run.root = fstest.MapFS{
				"lib/modules/6.12.5-gentoo-dist/build": {
					Data: []byte("/usr/src/linux-6.12.5-gentoo-dist"), Mode: fs.ModeSymlink,
				},
				"var/db/pkg/" + tt.pkg + "/INHERITED": {Data: []byte(tt.inherits)},
			}

			plan, err := steps.Kernel(t.Context(), run.env(), run.cfg, steps.Options{})
			require.ErrorIs(t, err, steps.ErrDistributionKernel)
			require.EqualError(t, err, "the running kernel, 6.12.5-gentoo-dist, comes from "+tt.pkg+
				", a distribution kernel, which emergup run updates with the other packages: "+
				"emergup kernel upgrades a kernel built from sources")
			assert.Empty(t, plan)
		})
	}
}

func TestKernelTakesAPackageWithoutEclassesForSources(t *testing.T) {
	t.Parallel()

	run := newKernelRun(t)
	delete(run.root, runningInherits)

	assert.Equal(t, config.KernelStepNames(), names(run.steps(t)))
}

func TestKernelFailsWhenItCannotFindTheRunningKernel(t *testing.T) {
	t.Parallel()

	release := printed(runningRelease + "\n")
	owner := printed(runningPackage + ": " + runningTree + "\n")

	tests := []struct {
		name    string
		answers []runnertest.Answer
		want    string
	}{
		{
			"when uname does not start",
			[]runnertest.Answer{{Err: errCannotStart}},
			"could not find the running kernel's release: " + errCannotStart.Error(),
		},
		{
			"when uname fails",
			[]runnertest.Answer{exited(1)},
			"could not find the running kernel's release: uname exited with status 1",
		},
		{
			"when uname prints nothing",
			[]runnertest.Answer{printed("\n")},
			"could not find the running kernel's release: uname -r printed nothing",
		},
		{
			whenPortageqDoesNotStart,
			[]runnertest.Answer{release, {Err: errCannotStart}},
			"could not find the package of " + runningTree + ": " + errCannotStart.Error(),
		},
		{
			"when qfile fails",
			[]runnertest.Answer{release, exited(2)},
			"could not find the package of " + runningTree + ": qfile exited with status 2",
		},
		{
			"when the package database is not found",
			[]runnertest.Answer{release, owner, exited(1)},
			noDatabase,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := newKernelRun(t)
			run.runner = runnertest.Fake{}
			run.runner.Script(tt.answers...)

			plan, err := steps.Kernel(t.Context(), run.env(), run.cfg, steps.Options{})
			require.EqualError(t, err, tt.want)
			assert.Empty(t, plan)
		})
	}
}

func TestKernelFailsWhenItCannotReadThePackagesEclasses(t *testing.T) {
	t.Parallel()

	run := newKernelRun(t)
	run.root[runningInherits] = &fstest.MapFile{Data: nil, Mode: fs.ModeDir}

	plan, err := steps.Kernel(t.Context(), run.env(), run.cfg, steps.Options{})
	require.ErrorContains(t, err, "could not read the eclasses of "+runningPackage+": ")
	assert.Empty(t, plan)
}
