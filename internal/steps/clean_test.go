// SPDX-License-Identifier: GPL-3.0-or-later

package steps_test

import (
	"io/fs"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/OrbintSoft/emergup/internal/config"
	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/runner/runnertest"
)

// The clean step, the slots of the sources of cleanRun, and what clean
// says of them.
const (
	cleanName     = "clean"
	slotNew       = kernelSources + ":6.12.8"
	slotSecond    = kernelSources + ":6.12.7"
	slotRunning   = kernelSources + ":6.12.5"
	slotOlder     = kernelSources + ":6.12.3"
	slotOldest    = kernelSources + ":6.12.1"
	olderTree     = "/usr/src/linux-6.12.3-gentoo"
	secondTreeDir = "/usr/src/linux-6.12.7-gentoo"
	twoRemoved    = "Number to remove:     2\n"
	keptIntro     = "==> the trees kept in the world set: "
	takenOutIntro = "==> the trees older than the new kernel taken out of it: "
	keptThree     = keptIntro + slotNew + ", " + slotSecond + ", " + slotRunning + "\n"
	takenOutTwo   = takenOutIntro + slotOlder + ", " + slotOldest + "\n"
	removeAsked   = "==> Remove these kernel sources? [Y/s/a/?] "
	cleanerAsked  = "==> Run the cleaner? [Y/s/a/?] "
	leftIntro     = "==> what is left of the kernels not kept, for a cleaner set in [kernel.steps.clean] to " +
		"remove: emergup removes none of it\n"
	oldestLeft = "    6.12.1-gentoo: /lib/modules/6.12.1-gentoo, /boot/vmlinuz-6.12.1-gentoo.old\n"
	olderLeft  = "    6.12.3-gentoo: /lib/modules/6.12.3-gentoo, /boot/System.map-6.12.3-gentoo, " +
		"/boot/config-6.12.3-gentoo, /boot/initramfs-6.12.3-gentoo.img, /boot/vmlinuz-6.12.3-gentoo, " + olderTree + "\n"
	secondLeft      = "    6.12.7-gentoo: /lib/modules/6.12.7-gentoo, /boot/vmlinuz-6.12.7-gentoo, " + secondTreeDir + "\n"
	nothingLeftOver = "==> nothing is left of the kernels not kept\n"
	secondOwned     = kernelSources + "-6.12.7\n\t" + secondTreeDir + "\n"
	cleanerFailed   = "eclean-kernel exited with status 1"
)

// cleanRun returns an installRun whose keyboard then answers keys, with
// the older slots 6.12.3 and 6.12.1 of the sources installed beside the
// headers. /lib/modules and /boot hold, beside the running and the new
// kernel, those of the second newest tree, 6.12.7; of 6.12.3, whose tree
// is left with what was built in it; and of 6.12.1, whose tree is gone.
// /lib/modules also holds a file, and /boot the image of
// 6.12.3-gentoo-r1, which /lib/modules does not have.
func cleanRun(t *testing.T, keys ...rune) *kernelRun {
	t.Helper()

	run := installRun(t)
	run.keys.keys = append(run.keys.keys, keys...)

	for path, data := range map[string]string{
		"var/db/pkg/sys-kernel/gentoo-sources-6.12.3/SLOT": "6.12.3\n",
		"var/db/pkg/sys-kernel/gentoo-sources-6.12.1/SLOT": "6.12.1\n",
		"var/db/pkg/sys-kernel/linux-headers-6.12/SLOT":    "0\n",
		"lib/modules/6.12.1-gentoo/modules.dep":            "kernel/fs/old.ko:\n",
		"lib/modules/README":                               "the modules of each release\n",
		"usr/src/linux-6.12.3-gentoo/vmlinux":              "built\n",
	} {
		run.root[path] = &fstest.MapFile{Data: []byte(data)}
	}

	for _, name := range []string{
		"vmlinuz-6.12.5-gentoo", "vmlinuz-6.12.7-gentoo", "vmlinuz-6.12.3-gentoo", "vmlinuz-6.12.3-gentoo-r1",
		"System.map-6.12.3-gentoo", "config-6.12.3-gentoo", "initramfs-6.12.3-gentoo.img", "vmlinuz-6.12.1-gentoo.old",
	} {
		run.root["boot/"+name] = &fstest.MapFile{Data: []byte(name + "\n")}
	}

	for release, tree := range map[string]string{
		"6.12.8-gentoo": newTree, "6.12.7-gentoo": secondTreeDir, "6.12.3-gentoo": olderTree,
		"6.12.1-gentoo": "/usr/src/linux-6.12.1-gentoo",
	} {
		run.root["lib/modules/"+release+"/build"] = &fstest.MapFile{Data: []byte(tree), Mode: fs.ModeSymlink}
	}

	return run
}

// cleaned runs the select step of run, which selects the newest tree, then
// its clean step, both of the same steps and on root, nil for run's own,
// the clean's commands answered with answers. It returns how the clean
// ended and the commands it ran; the output is the clean's alone.
func cleaned(t *testing.T, run *kernelRun, root fs.FS, answers ...runnertest.Answer) (
	pipeline.Outcome, []runner.Command,
) {
	t.Helper()

	all := run.steps(t)
	require.Equal(t, pipeline.Success(), stepNamed(t, all, selectName).Run(t.Context(), run.env()))

	before := len(run.runner.Commands())
	run.runner.Script(answers...)
	run.out.Reset()

	env := run.env()
	if root != nil {
		env.Root = root
	}

	outcome := stepNamed(t, all, cleanName).Run(t.Context(), env)

	return outcome, plain(run.runner.Commands()[before:])
}

// keepInWorld keeps the slots of atoms in the world set, as root.
func keepInWorld(atoms ...string) runner.Command {
	return elevated(append([]string{emerge, "--noreplace"}, atoms...)...)
}

// takeOutOfWorld takes the slots of atoms out of the world set, as root.
func takeOutOfWorld(atoms ...string) runner.Command {
	return elevated(append([]string{emerge, "--deselect"}, atoms...)...)
}

// depcleanSlots is the depclean of the slots of atoms alone, which keeps
// what the world set holds: with --pretend, unprivileged, or as root.
func depcleanSlots(pretend bool, atoms ...string) runner.Command {
	args := []string{emerge, depcleanFlag, "--deselect=n"}
	if !pretend {
		return elevated(append(append(args, "--color=n"), atoms...)...)
	}

	return runner.Command{
		Args: append(append(args, pretendFlag, "--color=n"), atoms...), Mode: runner.StreamCapture, Root: false,
	}
}

// treesOwners is the query of the packages of trees.
func treesOwners(trees ...string) runner.Command {
	return runner.Command{Args: append([]string{portageq, ownersQuery, "/"}, trees...), Mode: runner.Query, Root: false}
}

// cleanedFine are the answers of a clean of cleanRun that keeps 3 kernels
// and removes the older sources, after which the tree of 6.12.7 alone has
// a package.
func cleanedFine() []runnertest.Answer {
	return []runnertest.Answer{
		printed(vdbPath), exited(0), exited(0), printed(twoRemoved), exited(0), printed(secondOwned),
	}
}

// cleanedSources are the commands of a clean of cleanRun that keeps 3
// kernels and removes the older sources.
func cleanedSources() []runner.Command {
	return []runner.Command{
		databaseQuery,
		keepInWorld(slotNew, slotSecond, slotRunning),
		takeOutOfWorld(slotOlder, slotOldest),
		depcleanSlots(true, slotOlder, slotOldest),
		depcleanSlots(false, slotOlder, slotOldest),
	}
}

func TestCleanTakesItsConfiguration(t *testing.T) {
	t.Parallel()

	step := cleanRun(t).step(t, cleanName)
	assert.Equal(t, "clean up the older kernels", step.Title())
	assert.True(t, step.Enabled())

	_, isSelfConfirming := step.(pipeline.SelfConfirming)
	assert.False(t, isSelfConfirming, "asked about, as it changes the world set before its own questions")

	disabled := cleanRun(t)
	disabled.cfg.Kernel.Steps.Clean.Enabled = false
	assert.False(t, disabled.step(t, cleanName).Enabled())
}

func TestCleanKeepsTheNewestKernelsAndRemovesTheOlderSources(t *testing.T) {
	t.Parallel()

	run := cleanRun(t, 'y')

	outcome, commands := cleaned(t, run, nil, cleanedFine()...)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, append(cleanedSources(), treesOwners(olderTree, secondTreeDir)), commands,
		"the trees of the releases not kept asked about once the depclean is done")
	assert.Equal(t, keptThree+takenOutTwo+removeAsked+"remove them\n"+leftIntro+oldestLeft+olderLeft, run.out.String(),
		"6.12.7 kept, by its tree's package; another release's image not listed")
}

func TestCleanKeepsAsManyKernelsAsItIsSetTo(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		keep     int
		kept     []string
		takenOut []string
	}{
		{2, []string{slotNew, slotRunning}, []string{slotSecond, slotOlder, slotOldest}},
		{4, []string{slotNew, slotSecond, slotRunning, slotOlder}, []string{slotOldest}},
	} {
		t.Run(strings.Repeat("kept ", tt.keep), func(t *testing.T) {
			t.Parallel()

			run := cleanRun(t, 'y')
			run.cfg.Kernel.Steps.Clean.Keep = tt.keep

			_, commands := cleaned(t, run, nil, printed(vdbPath), exited(0), exited(0), printed(twoRemoved))
			require.GreaterOrEqual(t, len(commands), 4)
			assert.Equal(t, []runner.Command{
				databaseQuery, keepInWorld(tt.kept...), takeOutOfWorld(tt.takenOut...), depcleanSlots(true, tt.takenOut...),
			}, commands[:4])
			assert.True(t, strings.HasPrefix(run.out.String(), keptIntro+strings.Join(tt.kept, ", ")+"\n"+
				takenOutIntro+strings.Join(tt.takenOut, ", ")+"\n"), run.out.String())
		})
	}
}

func TestCleanTakesNothingOutWhenItKeepsEveryOlderTree(t *testing.T) {
	t.Parallel()

	run := cleanRun(t)
	run.cfg.Kernel.Steps.Clean.Keep = 6

	outcome, commands := cleaned(t, run, nil, printed(vdbPath), exited(0),
		printed(secondOwned+kernelSources+"-6.12.3\n\t"+olderTree+"\n"))
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{
		databaseQuery, keepInWorld(slotNew, slotSecond, slotRunning, slotOlder, slotOldest),
		treesOwners(olderTree, secondTreeDir),
	}, commands, "no depclean")
	assert.Equal(t, keptIntro+strings.Join([]string{slotNew, slotSecond, slotRunning, slotOlder, slotOldest}, ", ")+"\n"+
		"==> no other tree is older than the new kernel: nothing to take out of the world set\n"+
		leftIntro+oldestLeft, run.out.String(), "6.12.1 has no tree to tell its package by")
}

func TestCleanLeavesTheTreesNewerThanTheNewKernelAsTheyAre(t *testing.T) {
	t.Parallel()

	const newerTree = "/usr/src/linux-6.13.1-gentoo"

	run := cleanRun(t, 'y')
	run.root["var/db/pkg/sys-kernel/gentoo-sources-6.13.1/SLOT"] = &fstest.MapFile{Data: []byte("6.13.1\n")}
	run.root["usr/src/linux-6.13.1-gentoo/vmlinux"] = &fstest.MapFile{Data: []byte("built\n")}
	run.root["lib/modules/6.13.1-gentoo/build"] = &fstest.MapFile{Data: []byte(newerTree), Mode: fs.ModeSymlink}

	newerOwned := printed(secondOwned + kernelSources + "-6.13.1\n\t" + newerTree + "\n")
	answers := slices.Concat(cleanedFine()[:5], []runnertest.Answer{newerOwned})

	_, commands := cleaned(t, run, nil, answers...)
	assert.Equal(t, append(cleanedSources(), treesOwners(olderTree, secondTreeDir, newerTree)), commands,
		"neither kept nor taken out")
	assert.Equal(t, keptThree+takenOutTwo+"==> left as they are, not older than the new kernel: "+kernelSources+
		":6.13.1\n"+removeAsked+"remove them\n"+leftIntro+oldestLeft+olderLeft, run.out.String(),
		"its kernel not listed")
}

func TestCleanReadsTheSlotsPortageRecorded(t *testing.T) {
	t.Parallel()

	run := cleanRun(t, 'y')
	run.root["var/db/pkg/sys-kernel/gentoo-sources-6.12.3/SLOT"] = &fstest.MapFile{Data: []byte("6.12/3\n")}

	_, commands := cleaned(t, run, nil, cleanedFine()...)
	require.GreaterOrEqual(t, len(commands), 3)
	assert.Equal(t, takeOutOfWorld(kernelSources+":6.12", slotOldest), commands[2], "its slot without the subslot")
}

func TestCleanHasNothingToKeepWithASingleTreeInstalled(t *testing.T) {
	t.Parallel()

	run := cleanRun(t)

	for _, version := range []string{"6.12.1", "6.12.3", "6.12.5", "6.12.7"} {
		delete(run.root, "var/db/pkg/sys-kernel/gentoo-sources-"+version+"/SLOT")
	}

	delete(run.root, runningInherits)

	outcome, commands := cleaned(t, run, nil, printed(vdbPath), exited(1))
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{databaseQuery, treesOwners(olderTree, secondTreeDir)}, commands)
	assert.Equal(t, "==> "+kernelSources+" has a single tree installed: nothing to keep in the world set\n"+
		leftIntro+oldestLeft+olderLeft+secondLeft, run.out.String())
}

func TestCleanHasNothingToKeepWithoutAPackage(t *testing.T) {
	t.Parallel()

	run := cleanRun(t)
	run.runner = runnertest.Fake{}
	run.runner.Script(printed(runningRelease+"\n"), exited(1), exited(1))

	outcome, commands := cleaned(t, run, nil, exited(1))
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{treesOwners(olderTree, secondTreeDir)}, commands, "no package database to read")
	assert.Equal(t, "==> no package owns the new kernel's tree, nor the running one's: nothing to keep in the world set\n"+
		leftIntro+oldestLeft+olderLeft+secondLeft, run.out.String())
}

func TestCleanKeepsTheRunningKernelsSlotsWhenTheNewTreeHasNoPackage(t *testing.T) {
	t.Parallel()

	run := cleanRun(t, 'y')
	run.runner = runnertest.Fake{}
	run.runner.Script(found()...)
	run.runner.Script(printed(secondOwned + kernelSources + "-6.12.5\n\t" + runningTree + "\n"))
	delete(run.root, "var/db/pkg/sys-kernel/gentoo-sources-6.12.8/SLOT")

	_, commands := cleaned(t, run, nil, cleanedFine()...)
	require.GreaterOrEqual(t, len(commands), 3)
	assert.Equal(t, []runner.Command{
		databaseQuery, keepInWorld(slotSecond, slotRunning), takeOutOfWorld(slotOlder, slotOldest),
	}, commands[:3], "the newest older tree kept by the version of the new one")
}

func TestCleanGoesOnWhenTheDepcleanRemovesNothing(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name    string
		keys    []rune
		answers []runnertest.Answer
		said    string
	}{
		{
			"when the sources are kept",
			[]rune{'s'},
			[]runnertest.Answer{printed(twoRemoved)},
			removeAsked + "keep them\n==> the trees taken out of the world set stay installed: you chose to keep " +
				"them, and the next depclean removes them\n",
		},
		{
			"when nothing would be removed", nil,
			[]runnertest.Answer{printed("Number to remove:     0\n")},
			"==> the depclean would remove none of the trees taken out of the world set\n",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := cleanRun(t, tt.keys...)

			answers := append([]runnertest.Answer{printed(vdbPath), exited(0), exited(0)}, tt.answers...)
			outcome, commands := cleaned(t, run, nil, append(answers, printed(secondOwned))...)
			assert.Equal(t, pipeline.Success(), outcome)
			assert.Equal(t, append(cleanedSources()[:4], treesOwners(olderTree, secondTreeDir)), commands)
			assert.Equal(t, keptThree+takenOutTwo+tt.said+leftIntro+oldestLeft+olderLeft, run.out.String())
		})
	}
}

func TestCleanStopsWhenTheDepcleanIsAborted(t *testing.T) {
	t.Parallel()

	run := cleanRun(t, 'a')

	outcome, commands := cleaned(t, run, nil, printed(vdbPath), exited(0), exited(0), printed(twoRemoved))
	assert.Equal(t, pipeline.Abort(aborted), outcome)
	assert.Equal(t, cleanedSources()[:4], commands)
}

func TestCleanFails(t *testing.T) {
	t.Parallel()

	removed := []runnertest.Answer{printed(vdbPath), exited(0), exited(0), printed(twoRemoved)}

	for _, tt := range []struct {
		name     string
		answers  []runnertest.Answer
		reason   string
		commands int
	}{
		{"when it cannot find the package database", []runnertest.Answer{exited(1)}, noDatabase, 1},
		{
			"when the world set does not keep the trees",
			[]runnertest.Answer{printed(vdbPath), exited(1)},
			emergeFailed, 2,
		},
		{
			"when the older trees stay in the world set",
			[]runnertest.Answer{printed(vdbPath), exited(0), exited(1)},
			emergeFailed, 3,
		},
		{
			"when the depclean's pretend fails",
			[]runnertest.Answer{printed(vdbPath), exited(0), exited(0), exited(1)},
			pretendFailed, 4,
		},
		{"when the depclean fails", append(removed, exited(1)), emergeFailed, 5},
		{
			"when it cannot find the packages of the trees", append(removed, exited(0), exited(2)),
			"could not find the packages of the kernels' trees: portageq exited with status 2", 6,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := cleanRun(t, 'y')

			outcome, commands := cleaned(t, run, nil, tt.answers...)
			assert.Equal(t, pipeline.Fail(tt.reason), outcome)
			assert.Equal(t, append(cleanedSources(), treesOwners(olderTree, secondTreeDir))[:tt.commands], commands)
		})
	}
}

func TestCleanFailsWhenItCannotReadASlot(t *testing.T) {
	t.Parallel()

	run := cleanRun(t)
	delete(run.root, "var/db/pkg/sys-kernel/gentoo-sources-6.12.3/SLOT")
	run.root["var/db/pkg/sys-kernel/gentoo-sources-6.12.3/CONTENTS"] = &fstest.MapFile{Data: []byte("dir /usr/src\n")}

	outcome, commands := cleaned(t, run, nil, printed(vdbPath))
	assert.Equal(t, pipeline.Failed, outcome.Status)
	assert.Contains(t, outcome.Reason, "could not read the slot of "+kernelSources+"-6.12.3: ")
	assert.Equal(t, []runner.Command{databaseQuery}, commands)
}

func TestCleanFailsWithoutTheNewKernel(t *testing.T) {
	t.Parallel()

	run := cleanRun(t)
	assert.Equal(t, pipeline.Fail("no tree was chosen to build"), run.step(t, cleanName).Run(t.Context(), run.env()))

	unbuilt := cleanRun(t)
	delete(unbuilt.root, newReleaseFile)

	outcome, commands := cleaned(t, unbuilt, nil)
	assert.Contains(t, outcome.Reason, "could not read the release built in linux-6.12.8-gentoo: ")
	assert.Empty(t, commands)
}

func TestCleanRunsTheCleanerOnceAsked(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name    string
		keys    []rune
		yes     bool
		answers []runnertest.Answer
		outcome pipeline.Outcome
		ran     bool
		said    string
	}{
		{"when told to", []rune{'y', 'y'}, false, nil, pipeline.Success(), true, cleanerAsked + "run it\n"},
		{"under --yes", nil, true, nil, pipeline.Success(), true, ""},
		{
			"when it fails",
			[]rune{'y', 'y'},
			false,
			[]runnertest.Answer{exited(1)},
			pipeline.Fail(cleanerFailed), true,
			cleanerAsked + "run it\n",
		},
		{
			"not when skipped",
			[]rune{'y', 's'},
			false, nil, pipeline.Success(), false,
			cleanerAsked + "skip it\n==> the cleaner did not run: you chose to skip it\n",
		},
		{"not when aborted", []rune{'y', 'a'}, false, nil, pipeline.Abort(aborted), false, cleanerAsked + "abort the run\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := cleanRun(t, tt.keys...)
			run.yes = tt.yes
			run.cfg.Kernel.Steps.Clean.Cleaner = []string{"eclean-kernel", "--num", config.PlaceholderKeep}

			answers := slices.Concat(cleanedFine()[:5], tt.answers)
			outcome, commands := cleaned(t, run, nil, answers...)
			assert.Equal(t, tt.outcome, outcome)

			want := cleanedSources()
			if tt.ran {
				want = append(want, elevated("eclean-kernel", "--num", "3"))
			}

			assert.Equal(t, want, commands, "no listing: the cleaner removes what is left")
			assert.Contains(t, run.out.String(), "==> the cleaner removes, as root, what Portage does not own of the "+
				"kernels not kept: eclean-kernel --num 3\n"+tt.said)
			assert.NotContains(t, run.out.String(), leftIntro)
		})
	}
}

// refusedDir is a root file system on which reading the directory dir
// fails with err.
type refusedDir struct {
	fstest.MapFS

	dir string
	err error
}

// ReadDir implements fs.ReadDirFS.
func (f refusedDir) ReadDir(name string) ([]fs.DirEntry, error) {
	if name == f.dir {
		return nil, &fs.PathError{Op: "open", Path: name, Err: f.err}
	}

	return f.MapFS.ReadDir(name) //nolint:wrapcheck // the file system's own error
}

func TestCleanListsWhatItCanOfTheKernelsNotKept(t *testing.T) {
	t.Parallel()

	run := cleanRun(t, 'y')
	run.cfg.Kernel.Steps.Install.ListedDirs = config.Entries{bootDir, efiDir}

	_, commands := cleaned(t, run, refusedDir{MapFS: run.root, dir: relativeTo(bootDir), err: fs.ErrPermission},
		cleanedFine()...)
	assert.Len(t, commands, 6)
	assert.True(t, strings.HasSuffix(run.out.String(), leftIntro+
		"    6.12.1-gentoo: /lib/modules/6.12.1-gentoo\n"+
		"    6.12.3-gentoo: /lib/modules/6.12.3-gentoo, "+olderTree+"\n"+
		"==> could not look in /boot for the kernels not kept: open boot: permission denied\n"),
		"/efi, which is not there, has nothing:\n%s", run.out.String())
}

func TestCleanSaysWhenNothingIsLeftOfTheKernelsNotKept(t *testing.T) {
	t.Parallel()

	run := cleanRun(t, 'y')

	for _, path := range []string{
		"lib/modules/6.12.1-gentoo/modules.dep", "lib/modules/6.12.1-gentoo/build", "lib/modules/6.12.3-gentoo/build",
		"lib/modules/6.12.7-gentoo/build",
	} {
		delete(run.root, path)
	}

	_, commands := cleaned(t, run, nil, cleanedFine()[:5]...)
	assert.Equal(t, cleanedSources(), commands, "no tree to ask about")
	assert.True(t, strings.HasSuffix(run.out.String(), removeAsked+"remove them\n"+nothingLeftOver), run.out.String())
}

func TestCleanIsRuledOutOnceAStepFromInstallOnFailed(t *testing.T) {
	t.Parallel()

	step := cleanRun(t).step(t, cleanName)

	ruling, mayBeRuledOut := step.(pipeline.MayBeRuledOut)
	require.True(t, mayBeRuledOut)

	for _, failed := range []string{installName, initramfsName, bootloaderName} {
		assert.Equal(t, failed+" failed: the older kernels stay, as the new one may not boot",
			ruling.RuledOut(stepsEnded(pipeline.RunFailed, map[string]pipeline.Status{failed: pipeline.Failed})))
	}

	for name, report := range map[string]pipeline.Report{
		"a run that went well": stepsEnded(pipeline.RunFinished, nil),
		"a step before install failed": stepsEnded(pipeline.RunFailed,
			map[string]pipeline.Status{buildName: pipeline.Failed}),
		"a step from install on skipped": stepsEnded(pipeline.RunFinished,
			map[string]pipeline.Status{bootloaderName: pipeline.Skipped}),
	} {
		assert.Empty(t, ruling.RuledOut(report), name)
	}
}

func TestCleanPretendSaysWhatItWouldKeepAndTakeOut(t *testing.T) {
	t.Parallel()

	const (
		inWorld = "would keep their trees in the world set, as root: emerge --noreplace <package>:<slot>..., and " +
			"take out those of the other trees older than the new kernel: emerge --deselect <package>:<slot>..."
		depclean = "then would show what emerge --depclean --deselect=n --pretend --color=n <package>:<slot>... " +
			"would remove, and ask; once confirmed, as root: emerge --depclean --deselect=n --color=n " +
			"<package>:<slot>..."
		listed = "then would list what is left of the kernels not kept, in /lib/modules, /boot and their trees, " +
			"and remove none of it"
		ruledOut = "would not run once install or a later step failed"
	)

	for _, tt := range []struct {
		name    string
		keep    int
		cleaner []string
		lines   []string
	}{
		{
			"by default", 3,
			[]string{},
			[]string{
				"would keep 3 kernels: the new one, the running one, 6.12.5-gentoo, and the newest older one",
				inWorld, depclean, listed, ruledOut,
			},
		},
		{
			"keeping two", 2,
			[]string{},
			[]string{
				"would keep 2 kernels: the new one and the running one, 6.12.5-gentoo",
				inWorld, depclean, listed, ruledOut,
			},
		},
		{
			"with a cleaner", 4,
			[]string{"eclean-kernel", "--num", config.PlaceholderKeep},
			[]string{
				"would keep 4 kernels: the new one, the running one, 6.12.5-gentoo, and the 2 newest older ones",
				inWorld, depclean, "then would ask whether to run, as root: eclean-kernel --num 4", ruledOut,
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := cleanRun(t)
			run.cfg.Kernel.Steps.Clean.Keep = tt.keep
			run.cfg.Kernel.Steps.Clean.Cleaner = tt.cleaner

			lines, err := run.step(t, cleanName).Pretend(t.Context(), run.env())
			require.NoError(t, err)
			assert.Equal(t, tt.lines, lines)
			assert.Equal(t, queries(), run.runner.Commands(), "nothing run")
		})
	}
}

func TestCleanLeavesATreeOfTheNewKernelsVersionAsItIs(t *testing.T) {
	t.Parallel()

	const vanillaSources = "sys-kernel/vanilla-sources"

	run := cleanRun(t, 'y')
	run.runner = runnertest.Fake{}
	run.runner.Script(found()...)
	run.runner.Script(printed(strings.Replace(treesOwned, kernelSources+"-6.12.8", vanillaSources+"-6.12.8", 1)))
	run.root["var/db/pkg/sys-kernel/vanilla-sources-6.12.8/SLOT"] = &fstest.MapFile{Data: []byte("6.12.8\n")}

	_, commands := cleaned(t, run, nil, cleanedFine()...)
	require.GreaterOrEqual(t, len(commands), 3)
	assert.Equal(t, []runner.Command{
		databaseQuery, keepInWorld(vanillaSources+":6.12.8", slotSecond, slotRunning),
		takeOutOfWorld(slotOlder, slotOldest),
	}, commands[:3], "the new kernel's tree of another package")
	assert.Contains(t, run.out.String(), "==> left as they are, not older than the new kernel: "+slotNew+"\n")
}

func TestCleanRunsACleanerWithoutArguments(t *testing.T) {
	t.Parallel()

	cleaner := []string{"/usr/local/sbin/clean-kernels"}

	pretended := cleanRun(t)
	pretended.cfg.Kernel.Steps.Clean.Cleaner = cleaner

	lines, err := pretended.step(t, cleanName).Pretend(t.Context(), pretended.env())
	require.NoError(t, err)
	assert.Contains(t, lines, "then would ask whether to run, as root: /usr/local/sbin/clean-kernels")

	run := cleanRun(t, 'y', 'y')
	run.cfg.Kernel.Steps.Clean.Cleaner = cleaner

	outcome, commands := cleaned(t, run, nil, append(cleanedFine()[:5], exited(1))...)
	assert.Equal(t, pipeline.Fail("clean-kernels exited with status 1"), outcome, "named by its program")
	assert.Equal(t, append(cleanedSources(), elevated(cleaner...)), commands)
}

func TestCleanListsWhatIsLeftOnlyWithModules(t *testing.T) {
	t.Parallel()

	run := cleanRun(t, 'y')
	noModules := fstest.MapFS{}

	for path, file := range run.root {
		if !strings.HasPrefix(path, "lib/modules/") {
			noModules[path] = file
		}
	}

	outcome, commands := cleaned(t, run, noModules, cleanedFine()[:5]...)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, cleanedSources(), commands)
	assert.True(t, strings.HasSuffix(run.out.String(), nothingLeftOver), run.out.String())

	refused := cleanRun(t, 'y')

	outcome, commands = cleaned(t, refused,
		refusedDir{MapFS: refused.root, dir: "lib/modules", err: fs.ErrPermission}, cleanedFine()[:5]...)
	assert.Equal(t, pipeline.Fail("could not list the kernels' modules: open lib/modules: permission denied"), outcome)
	assert.Equal(t, cleanedSources(), commands)
}
