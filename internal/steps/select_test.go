// SPDX-License-Identifier: GPL-3.0-or-later

package steps_test

import (
	"fmt"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/OrbintSoft/emergup/internal/config"
	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/runner/runnertest"
	"github.com/OrbintSoft/emergup/internal/ui"
)

// The select step, the trees of selectRun and what the tests expect of
// it.
const (
	selectName     = "select"
	newestTree     = "linux-6.12.8-gentoo"
	secondTree     = "linux-6.12.7-gentoo"
	twoNewer       = "==> 2 installed trees are newer than the running kernel, 6.12.5-gentoo\n"
	selectQuestion = "==> Select the newest, linux-6.12.8-gentoo? [Y/o/l/a/?] "
	noneNewer      = "no installed tree is newer than the running kernel, 6.12.5-gentoo"
	aborted        = "you aborted the run"
)

// The versions that the tests of the order of the versions share.
const (
	candidateVersion = "6.13_rc3"
	runningVersion   = "6.12.5"
	fractionVersion  = "1.01"
	releaseVersion   = "6.13"
	candidateRelease = "6.13.0-rc3"
)

// makefile returns the start of a kernel tree's Makefile, with its
// version.
func makefile(version, patchlevel, sublevel int, extraversion string) *fstest.MapFile {
	return &fstest.MapFile{Data: fmt.Appendf(nil, "# SPDX-License-Identifier: GPL-2.0\n"+
		"VERSION = %d\nPATCHLEVEL = %d\nSUBLEVEL = %d\nEXTRAVERSION = %s\nNAME = Baby Opossum Posse\n",
		version, patchlevel, sublevel, extraversion)}
}

// treesOwned is what portageq says of the trees of selectRun: the newest
// first, as it does not order them.
const treesOwned = "sys-kernel/gentoo-sources-6.12.8: /usr/src/linux-6.12.8-gentoo\n" +
	"sys-kernel/gentoo-sources-6.12.5: /usr/src/linux-6.12.5-gentoo\n" +
	"sys-kernel/gentoo-sources-6.12.7: /usr/src/linux-6.12.7-gentoo\n"

// treesQuery is the query of the packages of the trees of selectRun.
//
//nolint:gochecknoglobals // The query of every select of selectRun.
var treesQuery = runner.Command{Args: ownersArgs(
	"/usr/src/linux-5.15-broken", "/usr/src/linux-6.11.2-old",
	"/usr/src/linux-6.12.5-gentoo", "/usr/src/linux-6.12.7-gentoo", "/usr/src/linux-6.12.8-gentoo",
), Mode: runner.Query, Root: false}

// selectRun returns a kernel run whose running kernel, 6.12.5-gentoo, has
// two newer trees of its package installed, and two trees of no package:
// an older one, and one without a Makefile. Its runner answers the query
// of the trees with treesOwned.
func selectRun(t *testing.T, keys ...rune) *kernelRun {
	t.Helper()

	return selectRunOwning(t, treesOwned, keys...)
}

// selectRunOwning returns a selectRun whose runner answers the query of the
// trees with owned.
func selectRunOwning(t *testing.T, owned string, keys ...rune) *kernelRun {
	t.Helper()

	run := newKernelRun(t, keys...)
	withTrees(run, owned)

	return run
}

// withTrees gives run the trees of a selectRun, and its runner the answer
// owned to the query of the trees.
func withTrees(run *kernelRun, owned string) {
	run.root["usr/src/linux"] = &fstest.MapFile{Data: []byte("linux-6.12.5-gentoo"), Mode: fs.ModeSymlink}
	run.root["usr/src/linux-5.15-broken/README"] = &fstest.MapFile{Data: []byte("Linux kernel\n")}
	run.root["usr/src/linux-6.11.2-old/Makefile"] = makefile(6, 11, 2, "")
	run.root["usr/src/linux-6.12.5-gentoo/Makefile"] = makefile(6, 12, 5, "-gentoo")
	run.root["usr/src/linux-6.12.7-gentoo/Makefile"] = makefile(6, 12, 7, "-gentoo")
	run.root["usr/src/linux-6.12.8-gentoo/Makefile"] = makefile(6, 12, 8, "-gentoo")
	run.root["usr/src/drivers-1.0/Makefile"] = &fstest.MapFile{Data: []byte("all:\n")}
	run.root["usr/src/linux-6.13.tar.xz"] = &fstest.MapFile{Data: []byte("an archive")}
	run.runner.Script(printed(owned))
}

// eselectRun returns a selectRun whose select builds the tree of eselect
// kernel, the link /usr/src/linux to target, without asking.
func eselectRun(t *testing.T, target string) *kernelRun {
	t.Helper()

	run := selectRun(t)
	run.cfg.Kernel.Steps.Select.Tree = config.SelectEselect
	run.root["usr/src/linux"] = &fstest.MapFile{Data: []byte(target), Mode: fs.ModeSymlink}

	return run
}

// eselectSet returns the command that makes tree the one of eselect kernel.
func eselectSet(tree string) runner.Command {
	return runner.Command{Args: []string{"eselect", "kernel", "set", tree}, Mode: runner.Stream, Root: true}
}

// selected runs the select step of run and returns its outcome and the
// commands it ran.
func selected(t *testing.T, run *kernelRun) (pipeline.Outcome, []runner.Command) {
	t.Helper()

	step := run.step(t, selectName)
	outcome := step.Run(t.Context(), run.env())

	return outcome, run.runner.Commands()[len(queries()):]
}

func TestSelectTakesItsConfiguration(t *testing.T) {
	t.Parallel()

	run := selectRun(t)
	step := run.step(t, selectName)

	assert.True(t, step.Enabled())
	assert.Equal(t, "choose the tree to build", step.Title())

	confirms, isSelfConfirming := step.(pipeline.SelfConfirming)
	require.True(t, isSelfConfirming)
	assert.True(t, confirms.ConfirmsItself(), "the step asks which tree")

	eselected := eselectRun(t, newestTree)
	assert.True(t, eselected.step(t, selectName).Enabled(), "the step cannot be turned off")
}

func TestSelectOffersTheNewestTree(t *testing.T) {
	t.Parallel()

	run := selectRun(t, ui.KeyEnter)

	outcome, commands := selected(t, run)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{treesQuery, eselectSet(newestTree)}, commands,
		"the query unprivileged, eselect elevated")
	assert.Equal(t, twoNewer+selectQuestion+"select it\n", run.out.String())
}

func TestSelectTakesTheNewestTreeWithYes(t *testing.T) {
	t.Parallel()

	run := selectRun(t)
	run.yes = true
	run.keys.silent = true

	outcome, commands := selected(t, run)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{treesQuery, eselectSet(newestTree)}, commands)
	assert.Equal(t, twoNewer+selectQuestion+"select it (--yes)\n", run.out.String())
}

func TestSelectOffersTheOtherNewerTrees(t *testing.T) {
	t.Parallel()

	run := selectRun(t, 'o', '2')

	outcome, commands := selected(t, run)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{treesQuery, eselectSet(secondTree)}, commands)
	assert.Equal(t, twoNewer+selectQuestion+"choose another newer tree\n"+
		"    1  linux-6.12.8-gentoo  6.12.8  sys-kernel/gentoo-sources-6.12.8\n"+
		"    2  linux-6.12.7-gentoo  6.12.7  sys-kernel/gentoo-sources-6.12.7\n"+
		"==> Which newer tree to select? [1/2/b/?] linux-6.12.7-gentoo\n", run.out.String())
}

func TestSelectGoesBackToItsQuestion(t *testing.T) {
	t.Parallel()

	run := selectRun(t, 'o', 'b', ui.KeyEnter)

	outcome, commands := selected(t, run)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{treesQuery, eselectSet(newestTree)}, commands)
	assert.Contains(t, run.out.String(), "[1/2/b/?] back to the question\n"+selectQuestion+"select it\n")
}

func TestSelectListsTheInstalledTrees(t *testing.T) {
	t.Parallel()

	run := selectRun(t, 'l', ui.KeyEnter)

	outcome, commands := selected(t, run)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{treesQuery, eselectSet(newestTree)}, commands)
	assert.Equal(t, twoNewer+selectQuestion+"list the installed trees\n"+
		"    linux-5.15-broken    unknown  no package\n"+
		"    linux-6.11.2-old     6.11.2   no package\n"+
		"    linux-6.12.5-gentoo  6.12.5   sys-kernel/gentoo-sources-6.12.5, running\n"+
		"    linux-6.12.7-gentoo  6.12.7   sys-kernel/gentoo-sources-6.12.7, newer\n"+
		"    linux-6.12.8-gentoo  6.12.8   sys-kernel/gentoo-sources-6.12.8, newer\n"+
		selectQuestion+"select it\n", run.out.String())
}

func TestSelectOffersNoOtherTreeWithOneNewer(t *testing.T) {
	t.Parallel()

	run := selectRun(t, 'o', ui.KeyEnter)
	delete(run.root, "usr/src/linux-6.12.7-gentoo/Makefile")

	outcome, commands := selected(t, run)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, eselectSet(newestTree), commands[1])
	assert.Equal(t, "==> 1 installed tree is newer than the running kernel, 6.12.5-gentoo\n"+
		"==> Select the newest, linux-6.12.8-gentoo? [Y/l/a/?] \n"+
		"==> Not an answer: press one of the keys in brackets, or ? for the list.\n"+
		"==> Select the newest, linux-6.12.8-gentoo? [Y/l/a/?] select it\n", run.out.String())
}

func TestSelectEndsTheRunWithoutANewerTree(t *testing.T) {
	t.Parallel()

	run := selectRun(t)
	run.keys.silent = true
	delete(run.root, "usr/src/linux-6.12.7-gentoo/Makefile")
	delete(run.root, "usr/src/linux-6.12.8-gentoo/Makefile")

	outcome, commands := selected(t, run)
	assert.Equal(t, pipeline.NothingLeft(noneNewer), outcome)
	assert.Equal(t, []runner.Command{{Args: ownersArgs(
		"/usr/src/linux-5.15-broken", "/usr/src/linux-6.11.2-old", "/usr/src/linux-6.12.5-gentoo",
	), Mode: runner.Query, Root: false}}, commands, "nothing selected")
	assert.Empty(t, run.out.String())
}

func TestSelectEndsTheRunWithoutAnyTree(t *testing.T) {
	t.Parallel()

	run := newKernelRun(t)
	run.keys.silent = true

	outcome, commands := selected(t, run)
	assert.Equal(t, pipeline.NothingLeft(noneNewer), outcome)
	assert.Empty(t, commands, "no tree to ask about")
}

func TestSelectAnswers(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		keys []rune
	}{
		{caseAbort, []rune{'a'}},
		{caseCtrlC, []rune{ui.KeyInterrupt}},
		{caseEndOfInput, nil},
		{"the end of the input at the other trees", []rune{'o'}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := selectRun(t, tt.keys...)

			outcome, commands := selected(t, run)
			assert.Equal(t, pipeline.Abort(aborted), outcome)
			assert.Equal(t, []runner.Command{treesQuery}, commands, "nothing selected")
			assert.Equal(t, 1, strings.Count(run.out.String(), selectQuestion), "the question is not asked again")
		})
	}
}

func TestSelectFails(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		answers []runnertest.Answer
		want    string
	}{
		{
			"when qfile does not start",
			[]runnertest.Answer{{Err: errCannotStart}},
			"could not find the packages of the kernel trees: " + errCannotStart.Error(),
		},
		{
			"when qfile fails",
			[]runnertest.Answer{exited(2)},
			"could not find the packages of the kernel trees: qfile exited with status 2",
		},
		{"when eselect fails", []runnertest.Answer{printed(treesOwned), exited(1)}, "eselect exited with status 1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := selectRun(t, ui.KeyEnter)
			step := run.step(t, selectName)
			run.runner = runnertest.Fake{}
			run.runner.Script(tt.answers...)

			assert.Equal(t, pipeline.Fail(tt.want), step.Run(t.Context(), run.env()))
		})
	}
}

func TestSelectTellsTheRunningVersion(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		release string
		build   *fstest.MapFile
		owner   runnertest.Answer
	}{
		{
			"from the Makefile of a tree no package owns", runningRelease,
			&fstest.MapFile{Data: []byte(runningTree), Mode: fs.ModeSymlink}, exited(1),
		},
		{"from the release without a tree", runningRelease, nil, printed("")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := selectRun(t)
			run.yes = true
			run.runner = runnertest.Fake{}
			delete(run.root, runningBuild)

			run.runner.Script(printed(tt.release + "\n"))

			if tt.build != nil {
				run.root[runningBuild] = tt.build
				run.runner.Script(tt.owner)
			}

			step := run.step(t, selectName)
			run.runner.Script(printed(treesOwned))

			assert.Equal(t, pipeline.Success(), step.Run(t.Context(), run.env()))
			assert.Contains(t, run.out.String(), twoNewer)
		})
	}
}

func TestSelectFailsWithoutTheRunningVersion(t *testing.T) {
	t.Parallel()

	run := selectRun(t)
	run.runner = runnertest.Fake{}
	run.runner.Script(printed("custom\n"))
	delete(run.root, runningBuild)

	step := run.step(t, selectName)
	run.runner.Script(printed(treesOwned))

	assert.Equal(t, pipeline.Fail("could not tell the version of the running kernel, custom"),
		step.Run(t.Context(), run.env()))
}

func TestSelectReadsTheVersionOfATreeOfNoPackage(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		makefile *fstest.MapFile
		newer    bool
	}{
		{"a newer release", makefile(6, 12, 9, "-custom"), true},
		{"a release candidate", makefile(6, 13, 0, "-rc3"), true},
		{"a new major release", makefile(7, 0, 0, ""), true},
		{"the same release", makefile(6, 12, 5, ""), false},
		{"an older release", makefile(6, 12, 4, ""), false},
		{"a Makefile without a version", &fstest.MapFile{Data: []byte("all:\n")}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := newKernelRun(t)
			run.yes = true
			run.root["usr/src/linux-6.12.5-gentoo/Makefile"] = makefile(6, 12, 5, "-gentoo")
			run.root["usr/src/linux-custom/Makefile"] = tt.makefile
			run.runner.Script(printed("sys-kernel/gentoo-sources-6.12.5: /usr/src/linux-6.12.5-gentoo\n"))

			outcome, commands := selected(t, run)
			if tt.newer {
				assert.Equal(t, pipeline.Success(), outcome)
				assert.Equal(t, eselectSet("linux-custom"), commands[len(commands)-1])
			} else {
				assert.Equal(t, pipeline.NothingLeft(noneNewer), outcome)
			}
		})
	}
}

// versionRun returns a run under --yes whose running kernel was built
// from the tree of gentoo-sources at version running, with the tree of
// gentoo-sources at version other installed too.
func versionRun(t *testing.T, running, other string) *kernelRun {
	t.Helper()

	run := newKernelRun(t)
	run.yes = true
	run.runner = runnertest.Fake{}
	run.runner.Script(printed(runningRelease+"\n"),
		printed("sys-kernel/gentoo-sources-"+running+": "+runningTree+"\n"), printed("/var/db/pkg\n"),
		printed("sys-kernel/gentoo-sources-"+other+": /usr/src/linux-other\n"+
			"sys-kernel/gentoo-sources-"+running+": "+runningTree+"\n"))
	run.root["usr/src/linux-6.12.5-gentoo/Makefile"] = makefile(6, 12, 5, "-gentoo")
	run.root["usr/src/linux-other/Makefile"] = makefile(6, 12, 5, "-gentoo")

	return run
}

func TestSelectOrdersTheVersionsAsPortageDoes(t *testing.T) {
	t.Parallel()

	tests := []struct{ older, newer string }{
		{"6.12.9", "6.12.10"},
		{"99", "100"},
		{"9", "12345678901234567890"},
		{runningVersion, "6.12.5.1"},
		{runningVersion, "6.12.5a"},
		{fractionVersion, "1.1"},
		{"1.001", fractionVersion},
		{"6.12.8", candidateVersion},
		{candidateVersion, "6.13_rc10"},
		{"6.13_alpha", "6.13_beta"},
		{"6.13_beta", "6.13_pre"},
		{"6.13_pre", "6.13_rc1"},
		{candidateVersion, releaseVersion},
		{releaseVersion, "6.13_p1"},
		{candidateVersion, "6.13_rc3_p1"},
		{"6.13_rc3_beta", candidateVersion},
		{runningVersion, "6.12.5-r1"},
		{"6.12.5-r9", "6.12.5-r10"},
	}
	for _, tt := range tests {
		t.Run(tt.older+" < "+tt.newer, func(t *testing.T) {
			t.Parallel()

			upgrade := versionRun(t, tt.older, tt.newer)
			outcome, commands := selected(t, upgrade)
			assert.Equal(t, pipeline.Success(), outcome)
			assert.Equal(t, eselectSet("linux-other"), commands[len(commands)-1])

			downgrade := versionRun(t, tt.newer, tt.older)
			outcome, _ = selected(t, downgrade)
			assert.Equal(t, pipeline.NothingLeft(noneNewer), outcome)
		})
	}
}

func TestSelectTakesTheSameVersionForNoneNewer(t *testing.T) {
	t.Parallel()

	pairs := [][2]string{
		{runningVersion, "6.12.5-r0"}, {"1.0", "1.00"}, {"1.010", fractionVersion}, {"6.13_rc", "6.13_rc0"},
	}
	for _, pair := range pairs {
		t.Run(pair[0]+" = "+pair[1], func(t *testing.T) {
			t.Parallel()

			for _, run := range []*kernelRun{versionRun(t, pair[0], pair[1]), versionRun(t, pair[1], pair[0])} {
				outcome, _ := selected(t, run)
				assert.Equal(t, pipeline.NothingLeft(noneNewer), outcome)
			}
		})
	}
}

func TestSelectPretend(t *testing.T) {
	t.Parallel()

	run := selectRun(t)
	run.keys.silent = true

	lines, err := run.step(t, selectName).Pretend(t.Context(), run.env())
	require.NoError(t, err)
	assert.Equal(t, []string{
		"2 installed trees are newer than the running kernel, 6.12.5-gentoo: would offer the newest, " + newestTree,
		"then, once chosen: eselect kernel set " + newestTree,
	}, lines)
	assert.Equal(t, append(queries(), treesQuery), run.runner.Commands(), "nothing as root")
}

func TestSelectPretendWithoutANewerTree(t *testing.T) {
	t.Parallel()

	run := newKernelRun(t)
	run.keys.silent = true

	lines, err := run.step(t, selectName).Pretend(t.Context(), run.env())
	require.NoError(t, err)
	assert.Equal(t, []string{noneNewer + ": the run would end here"}, lines)
}

func TestSelectPretendFailsWhenItCannotFindTheTrees(t *testing.T) {
	t.Parallel()

	run := selectRun(t)
	step := run.step(t, selectName)
	run.runner = runnertest.Fake{}
	run.runner.Script(exited(2))

	_, err := step.Pretend(t.Context(), run.env())
	require.EqualError(t, err, "could not find the packages of the kernel trees: qfile exited with status 2")
}

func TestSelectBuildsTheTreeOfEselectWithoutAsking(t *testing.T) {
	t.Parallel()

	targets := []string{secondTree, "/usr/src/" + secondTree, "/usr//src/./" + secondTree, "../src/" + secondTree}
	for _, target := range targets {
		t.Run(target, func(t *testing.T) {
			t.Parallel()

			run := eselectRun(t, target)

			outcome, commands := selected(t, run)
			assert.Equal(t, pipeline.Success(), outcome)
			assert.Equal(t, []runner.Command{treesQuery}, commands, "eselect kernel left as it is")
			assert.Equal(t, "==> the tree of eselect kernel, linux-6.12.7-gentoo, is newer than the running kernel, "+
				"6.12.5-gentoo\n", run.out.String())
		})
	}
}

func TestSelectEndsTheRunWhenTheTreeOfEselectIsNotNewer(t *testing.T) {
	t.Parallel()

	for _, target := range []string{"linux-6.12.5-gentoo", "linux-6.11.2-old"} {
		t.Run(target, func(t *testing.T) {
			t.Parallel()

			run := eselectRun(t, target)

			outcome, commands := selected(t, run)
			assert.Equal(t, pipeline.NothingLeft("the tree of eselect kernel, "+target+
				", is not newer than the running kernel, 6.12.5-gentoo"), outcome)
			assert.Equal(t, []runner.Command{treesQuery}, commands)
			assert.Empty(t, run.out.String())
		})
	}
}

func TestSelectFailsWithoutATreeOfEselect(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		link *fstest.MapFile
		want string
	}{
		{"without the link", nil, "eselect kernel names no tree: there is no /usr/src/linux"},
		{
			"when it is not a link", &fstest.MapFile{Data: nil, Mode: fs.ModeDir},
			"eselect kernel names no tree: /usr/src/linux is not a link to a tree",
		},
		{
			"when it names no installed tree", &fstest.MapFile{Data: []byte("linux-6.14-gone"), Mode: fs.ModeSymlink},
			"eselect kernel names /usr/src/linux-6.14-gone, which is not a tree installed in /usr/src",
		},
		{
			"when it names a tree elsewhere", &fstest.MapFile{Data: []byte("/home/linux-6.12.8"), Mode: fs.ModeSymlink},
			"eselect kernel names /home/linux-6.12.8, which is not a tree installed in /usr/src",
		},
		{
			"when the version of its tree is not known",
			&fstest.MapFile{Data: []byte("linux-5.15-broken"), Mode: fs.ModeSymlink},
			"the version of the tree of eselect kernel, linux-5.15-broken, is not known",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := eselectRun(t, newestTree)
			delete(run.root, "usr/src/linux")

			if tt.link != nil {
				run.root["usr/src/linux"] = tt.link
			}

			outcome, commands := selected(t, run)
			assert.Equal(t, pipeline.Fail(tt.want), outcome)
			assert.Equal(t, []runner.Command{treesQuery}, commands)
		})
	}
}

func TestSelectPretendsToBuildTheTreeOfEselect(t *testing.T) {
	t.Parallel()

	run := eselectRun(t, newestTree)

	lines, err := run.step(t, selectName).Pretend(t.Context(), run.env())
	require.NoError(t, err)
	assert.Equal(t, []string{
		"the tree of eselect kernel, linux-6.12.8-gentoo, is newer than the running kernel, 6.12.5-gentoo: " +
			"would build it, without asking",
	}, lines)

	older := eselectRun(t, "linux-6.11.2-old")

	lines, err = older.step(t, selectName).Pretend(t.Context(), older.env())
	require.NoError(t, err)
	assert.Equal(t, []string{
		"the tree of eselect kernel, linux-6.11.2-old, is not newer than the running kernel, 6.12.5-gentoo: " +
			"the run would end here",
	}, lines)

	missing := eselectRun(t, "linux-6.14-gone")

	_, err = missing.step(t, selectName).Pretend(t.Context(), missing.env())
	require.EqualError(t, err, "eselect kernel names /usr/src/linux-6.14-gone, which is not a tree installed in /usr/src")
}

func TestSelectOffersTheNineNewestOfMore(t *testing.T) {
	t.Parallel()

	run := newKernelRun(t, 'o', '9')
	run.root["usr/src/linux-6.12.5-gentoo/Makefile"] = makefile(6, 12, 5, "-gentoo")

	for sublevel := 6; sublevel <= 15; sublevel++ {
		run.root[fmt.Sprintf("usr/src/linux-6.12.%d-custom/Makefile", sublevel)] = makefile(6, 12, sublevel, "")
	}

	run.runner.Script(printed("sys-kernel/gentoo-sources-6.12.5: /usr/src/linux-6.12.5-gentoo\n"))

	outcome, commands := selected(t, run)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, eselectSet("linux-6.12.7-custom"), commands[len(commands)-1], "the ninth newest")
	assert.Contains(t, run.out.String(), "    9  linux-6.12.7-custom   6.12.7   no package\n"+
		"==> only the 9 newest are offered: l lists them all\n"+
		"==> Which newer tree to select? [1/2/3/4/5/6/7/8/9/b/?] linux-6.12.7-custom\n")
	assert.NotContains(t, run.out.String(), "    10", "no tenth key")
}

func TestSelectComparesTheVersionOfAKernelWithThatOfAPackage(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		release string
		tree    bool
		other   string
		newer   bool
	}{
		{"its Makefile, the same candidate", candidateRelease, true, candidateVersion, false},
		{"its Makefile, a later candidate", candidateRelease, true, "6.13_rc4", true},
		{"its Makefile, the release", candidateRelease, true, releaseVersion, true},
		{"its release, the same candidate", candidateRelease, false, candidateVersion, false},
		{"its release, a later candidate", candidateRelease, false, "6.13_rc4", true},
		{"its release, the same release", "6.13.0-gentoo", false, releaseVersion, false},
		{"its release, a later release", "6.13.0-gentoo", false, "6.13.1", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := newKernelRun(t)
			run.yes = true
			run.runner = runnertest.Fake{}
			run.cfg.Kernel.Steps.Bootloader.Enabled = false // a root without GRUB
			run.root = fstest.MapFS{
				"usr/src/linux-6.13-rc3/Makefile": makefile(6, 13, 0, "-rc3"),
				"usr/src/linux-other/Makefile":    makefile(6, 13, 0, ""),
			}
			run.runner.Script(printed(tt.release + "\n"))

			if tt.tree {
				run.root["lib/modules/"+tt.release+"/build"] = &fstest.MapFile{
					Data: []byte("/usr/src/linux-6.13-rc3"), Mode: fs.ModeSymlink,
				}
				run.runner.Script(exited(1))
			}

			step := run.step(t, selectName)
			run.runner.Script(printed("sys-kernel/git-sources-" + tt.other + ": /usr/src/linux-other\n"))

			outcome := step.Run(t.Context(), run.env())
			if tt.newer {
				assert.Equal(t, pipeline.Success(), outcome)
			} else {
				assert.Equal(t, pipeline.NothingLeft("no installed tree is newer than the running kernel, "+tt.release),
					outcome)
			}
		})
	}
}

func TestSelectIgnoresAFileNamedBeforeAnyPackage(t *testing.T) {
	t.Parallel()

	run := selectRun(t, ui.KeyEnter)
	run.runner = runnertest.Fake{}
	run.runner.Script(found()...)
	run.runner.Script(printed("\t/usr/src/linux-6.12.8-gentoo\n" +
		"sys-kernel/gentoo-sources-6.12.5: /usr/src/linux-6.12.5-gentoo\n" +
		"sys-kernel/gentoo-sources-6.12.7: /usr/src/linux-6.12.7-gentoo\n"))

	outcome, commands := selected(t, run)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, eselectSet(newestTree), commands[len(commands)-1],
		"the tree is that of no package, and its Makefile says it is the newest")
}
