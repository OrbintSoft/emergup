// SPDX-License-Identifier: GPL-3.0-or-later

package steps_test

import (
	"errors"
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
)

// The initramfs step, the images of the running and the new kernel, and
// what the step says of them.
const (
	initramfsName = "initramfs"
	runningImage  = "/boot/initramfs-6.12.5-gentoo.img"
	newImage      = "/boot/initramfs-6.12.8-gentoo.img"
	newImageNamed = "==> the new kernel's initramfs is " + newImage + "\n"
	noneNeeded    = "==> the running kernel, 6.12.5-gentoo, has no initramfs, " + runningImage +
		": the new kernel needs none\n"
	newImageMissing   = "the new kernel has no initramfs, " + newImage
	newImageEmpty     = "the new kernel's initramfs, " + newImage + ", is empty"
	dracutProgram     = "dracut"
	runningUnknownAt  = "could not tell whether the running kernel has an initramfs, " + runningImage + ": "
	newUnknownAt      = "could not tell whether the new kernel has its initramfs, " + newImage + ": "
	findDidNotSucceed = "find exited with status 1"
	// sbinDracut is where Gentoo installs dracut, which root runs.
	sbinDracut   = "usr/sbin/dracut"
	dracutMakes  = "==> the install has not made the new kernel's initramfs, " + newImage + ": dracut makes it\n"
	dracutAbsent = newImageMissing + ", and dracut, which would make it, is not installed"
	// runningHasNone names the cases whose running kernel has no initramfs.
	runningHasNone = "when the running kernel has none"
)

// errIO is a file system's failure that is not a refusal.
var errIO = errors.New("input/output error")

// The commands of the initramfs step of initramfsRun.
//
//nolint:gochecknoglobals // The commands every initramfs of initramfsRun runs.
var (
	makeImage = runner.Command{
		Args: dracutArgs(newRelease), Mode: runner.Stream, Root: true,
	}
	dracutImage = runner.Command{
		Args: dracutArgs(newRelease, newImage), Mode: runner.Stream, Root: true,
	}
	findRunningImage = findImage("initramfs-6.12.5-gentoo.img")
	findNewImage     = findImage("initramfs-6.12.8-gentoo.img")
)

// dracutArgs returns the command line with which dracut makes the
// initramfs of the kernel of release, then image, when there is one.
func dracutArgs(release string, image ...string) []string {
	return append([]string{dracutProgram, "--force", "--kver", release}, image...)
}

// findImage is the query, as root, of the size of the image called pattern
// in /boot.
func findImage(pattern string) runner.Command {
	return runner.Command{
		Args: []string{
			findProgram, "-L", bootDir, maxdepthFlag, "1", nameFlag, pattern, "-type", "f", printfFlag, `%s\n`,
		},
		Mode: runner.Capture, Root: true,
	}
}

// initramfsRun returns an installRun whose running kernel has an
// initramfs, and so does the new one once installed, with dracut in
// /usr/sbin.
func initramfsRun(t *testing.T) *kernelRun {
	t.Helper()

	run := installRun(t)
	run.root[relativeTo(runningImage)] = &fstest.MapFile{Data: []byte("running image")}
	run.root[relativeTo(newImage)] = &fstest.MapFile{Data: []byte("new image")}
	run.root[sbinDracut] = &fstest.MapFile{Data: []byte("#!/bin/sh\n"), Mode: 0o755}

	return run
}

// withoutNewImage takes away the new kernel's image of run, as an install
// that makes none, which dracut, as emergup runs it, then makes, content,
// when it succeeds.
func withoutNewImage(run *kernelRun, content string) {
	delete(run.root, relativeTo(newImage))
	run.writes = map[string][2]string{
		"dracut --force --kver " + newRelease + " " + newImage: {relativeTo(newImage), content},
	}
}

// relativeTo returns name, an absolute path, as the root file system of a
// kernelRun names it.
func relativeTo(name string) string {
	return strings.TrimPrefix(name, "/")
}

// withDracut sets the initramfs's command of run to dracut, which makes
// the new kernel's image, content, when it succeeds.
func withDracut(run *kernelRun, content string) {
	run.cfg.Kernel.Steps.Initramfs.Command = dracutArgs(config.PlaceholderRelease)
	run.writes = map[string][2]string{
		"dracut --force --kver " + newRelease: {relativeTo(newImage), content},
	}
}

// rootOnly is a file system on which only root can look under dir.
type rootOnly struct {
	fstest.MapFS

	dir string
	err error
}

// Stat implements fs.StatFS.
func (f rootOnly) Stat(name string) (fs.FileInfo, error) {
	if strings.HasPrefix(name, f.dir+"/") {
		return nil, &fs.PathError{Op: "stat", Path: name, Err: f.err}
	}

	return f.MapFS.Stat(name) //nolint:wrapcheck // the file system's own error
}

// bootRefused returns the root of run, on which looking under /boot fails
// with err.
func bootRefused(run *kernelRun, err error) rootOnly {
	return rootOnly{MapFS: run.root, dir: relativeTo(bootDir), err: err}
}

// initramfsChecked runs the select step of run, which selects the newest
// tree, then its initramfs step, both of the same steps and on root, nil
// for run's own, the initramfs's commands answered with answers. It
// returns how the initramfs ended and the commands it ran; the output is
// its alone.
func initramfsChecked(t *testing.T, run *kernelRun, root fs.FS, answers ...runnertest.Answer) (
	pipeline.Outcome, []runner.Command,
) {
	t.Helper()

	all := run.steps(t)

	env := run.env()
	if root != nil {
		env.Root = root
	}

	require.Equal(t, pipeline.Success(), stepNamed(t, all, selectName).Run(t.Context(), env))

	before := len(run.runner.Commands())
	run.runner.Script(answers...)
	run.out.Reset()

	outcome := stepNamed(t, all, initramfsName).Run(t.Context(), env)

	return outcome, plain(run.runner.Commands()[before:])
}

func TestInitramfsTakesItsConfiguration(t *testing.T) {
	t.Parallel()

	run := initramfsRun(t)
	step := run.step(t, initramfsName)

	assert.True(t, step.Enabled())
	assert.Equal(t, "check the new kernel's initramfs, or make it with dracut", step.Title())

	_, isSelfConfirming := step.(pipeline.SelfConfirming)
	assert.False(t, isSelfConfirming, "the run asks whether to run it")

	making := initramfsRun(t)
	withDracut(making, "")
	assert.Equal(t, "make the new kernel's initramfs", making.step(t, initramfsName).Title())

	disabled := initramfsRun(t)
	disabled.cfg.Kernel.Steps.Initramfs.Enabled = false
	assert.False(t, disabled.step(t, initramfsName).Enabled())
}

func TestInitramfsChecksTheNewImageAsTheRunningKernelHasOne(t *testing.T) {
	t.Parallel()

	run := initramfsRun(t)

	outcome, commands := initramfsChecked(t, run, nil)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Empty(t, commands, "both images looked at as the user")
	assert.Equal(t, newImageNamed, run.out.String())
}

func TestInitramfsMakesTheImageWithDracutWhenTheInstallMadeNone(t *testing.T) {
	t.Parallel()

	run := initramfsRun(t)
	withoutNewImage(run, "new image")

	outcome, commands := initramfsChecked(t, run, nil)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{dracutImage}, commands,
		"as root, for the new release, into the image the step looks at")
	assert.Equal(t, dracutMakes+newImageNamed, run.out.String())
}

func TestInitramfsMakesNoImageWithDracutWhenTheNewKernelNeedsNone(t *testing.T) {
	t.Parallel()

	run := initramfsRun(t)
	delete(run.root, relativeTo(runningImage))
	withoutNewImage(run, "new image")

	outcome, commands := initramfsChecked(t, run, nil)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Empty(t, commands)
	assert.Equal(t, noneNeeded, run.out.String())
}

func TestInitramfsFailsWithoutDracutWhenTheInstallMadeNone(t *testing.T) {
	t.Parallel()

	run := initramfsRun(t)
	withoutNewImage(run, "new image")
	all := run.steps(t)
	// dracut is gone once the run has started, as when installkernel's
	// ugrd was to make the image.
	delete(run.root, sbinDracut)
	require.Equal(t, pipeline.Success(), stepNamed(t, all, selectName).Run(t.Context(), run.env()))

	before := len(run.runner.Commands())

	assert.Equal(t, pipeline.Fail(dracutAbsent), stepNamed(t, all, initramfsName).Run(t.Context(), run.env()))
	assert.Empty(t, run.runner.Commands()[before:], "nothing run")
}

func TestInitramfsNeedsNoneWhenTheRunningKernelHasNone(t *testing.T) {
	t.Parallel()

	run := initramfsRun(t)
	delete(run.root, relativeTo(runningImage))
	delete(run.root, relativeTo(newImage))

	outcome, commands := initramfsChecked(t, run, nil)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Empty(t, commands)
	assert.Equal(t, noneNeeded, run.out.String())
}

func TestInitramfsTakesTheImageItsConfigurationNames(t *testing.T) {
	t.Parallel()

	efiRun := func(withNew bool) *kernelRun {
		run := initramfsRun(t)
		run.cfg.Kernel.Steps.Initramfs.Image = "/efi/{release}/initrd-{release}"
		run.root["efi/6.12.5-gentoo/initrd-6.12.5-gentoo"] = &fstest.MapFile{Data: []byte("running image")}

		if withNew {
			run.root["efi/6.12.8-gentoo/initrd-6.12.8-gentoo"] = &fstest.MapFile{Data: []byte("new image")}
		}

		return run
	}

	outcome, commands := initramfsChecked(t, efiRun(false), nil)
	assert.Equal(t, pipeline.Fail("the new kernel has no initramfs, /efi/6.12.8-gentoo/initrd-6.12.8-gentoo"), outcome,
		"the release in place of each {release}, for each kernel")
	assert.Equal(t, []runner.Command{{
		Args: dracutArgs(newRelease, "/efi/6.12.8-gentoo/initrd-6.12.8-gentoo"),
		Mode: runner.Stream, Root: true,
	}}, commands, "dracut writes the image the step looks at")

	run := efiRun(true)

	outcome, _ = initramfsChecked(t, run, nil)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, "==> the new kernel's initramfs is /efi/6.12.8-gentoo/initrd-6.12.8-gentoo\n", run.out.String())
}

func TestInitramfsRunsItsCommandThenChecksTheImage(t *testing.T) {
	t.Parallel()

	run := initramfsRun(t)
	delete(run.root, relativeTo(runningImage))
	delete(run.root, relativeTo(newImage))
	withDracut(run, "new image")

	outcome, commands := initramfsChecked(t, run, nil)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{makeImage}, commands,
		"the release in place of {release}, as root; the image needed, the running kernel having none")
	assert.Equal(t, newImageNamed, run.out.String())
}

// initramfsFailure is a failure of the initramfs step of initramfsRun:
// how the run is changed, the answers of its commands, its reason, and the
// commands it ran.
type initramfsFailure struct {
	name     string
	change   func(*kernelRun)
	answers  []runnertest.Answer
	want     string
	commands []runner.Command
}

// initramfsFailures are the ways the initramfs step of initramfsRun fails
// as the invoking user sees /boot.
func initramfsFailures() []initramfsFailure {
	return []initramfsFailure{
		{
			"with an empty new image", func(run *kernelRun) { run.root[relativeTo(newImage)] = &fstest.MapFile{} }, nil,
			newImageEmpty,
			[]runner.Command{},
		},
		{
			"when the new image is not a file", func(run *kernelRun) {
				run.root[relativeTo(newImage)] = &fstest.MapFile{Mode: fs.ModeDir}
			}, nil,
			newImageMissing,
			[]runner.Command{dracutImage},
		},
		{
			"when the command makes no image", func(run *kernelRun) {
				delete(run.root, relativeTo(newImage))
				withDracut(run, "new image")
				run.writes = nil
			}, nil,
			newImageMissing,
			[]runner.Command{makeImage},
		},
		{
			"when the command makes an empty image", func(run *kernelRun) {
				delete(run.root, relativeTo(runningImage))
				delete(run.root, relativeTo(newImage))
				withDracut(run, "")
			}, nil,
			newImageEmpty,
			[]runner.Command{makeImage},
		},
		{
			"when dracut makes no image", func(run *kernelRun) { withoutNewImage(run, "new image"); run.writes = nil }, nil,
			newImageMissing,
			[]runner.Command{dracutImage},
		},
		{
			"when dracut makes an empty image", func(run *kernelRun) { withoutNewImage(run, "") }, nil,
			newImageEmpty,
			[]runner.Command{dracutImage},
		},
		{
			"when dracut fails", func(run *kernelRun) { withoutNewImage(run, "new image") },
			[]runnertest.Answer{exited(1)},
			"dracut exited with status 1",
			[]runner.Command{dracutImage},
		},
		{
			commandFails, func(run *kernelRun) { withDracut(run, "new image") },
			[]runnertest.Answer{exited(1)},
			"dracut exited with status 1",
			[]runner.Command{makeImage},
		},
		{
			commandDoesNotStart, func(run *kernelRun) { withDracut(run, "new image") },
			[]runnertest.Answer{{Err: errCannotStart}},
			errCannotStart.Error(),
			[]runner.Command{makeImage},
		},
	}
}

func TestInitramfsFails(t *testing.T) {
	t.Parallel()

	for _, tt := range initramfsFailures() {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := initramfsRun(t)
			tt.change(run)

			outcome, commands := initramfsChecked(t, run, nil, tt.answers...)
			assert.Equal(t, pipeline.Fail(tt.want), outcome)
			assert.Equal(t, tt.commands, commands)
		})
	}
}

// rootLook is a look of the initramfs step of initramfsRun at /boot as
// root, the invoking user refused there: the answers of find, how the
// step ends, what it says, and the commands it ran.
type rootLook struct {
	name     string
	answers  []runnertest.Answer
	outcome  pipeline.Outcome
	out      string
	commands []runner.Command
}

// rootLooks are the looks of the initramfs step of initramfsRun at /boot
// as root.
func rootLooks() []rootLook {
	both := []runner.Command{findRunningImage, findNewImage}

	return []rootLook{
		{
			"when both kernels have one",
			[]runnertest.Answer{printed("13\n"), printed("9\n")},
			pipeline.Success(), newImageNamed, both,
		},
		{
			runningHasNone,
			[]runnertest.Answer{printed("")},
			pipeline.Success(), noneNeeded,
			[]runner.Command{findRunningImage},
		},
		{
			"when the new kernel has none, nor once dracut has run",
			[]runnertest.Answer{printed("13\n"), printed(""), exited(0), printed("")},
			pipeline.Fail(newImageMissing), dracutMakes,
			[]runner.Command{findRunningImage, findNewImage, dracutImage, findNewImage},
		},
		{
			"when dracut makes the new kernel's",
			[]runnertest.Answer{printed("13\n"), printed(""), exited(0), printed("9\n")},
			pipeline.Success(), dracutMakes + newImageNamed,
			[]runner.Command{findRunningImage, findNewImage, dracutImage, findNewImage},
		},
		{
			"when the new image is empty",
			[]runnertest.Answer{printed("13\n"), printed("0\n")},
			pipeline.Fail(newImageEmpty), "", both,
		},
		{
			"when find fails on the running image",
			[]runnertest.Answer{exited(1)},
			pipeline.Fail(runningUnknownAt + findDidNotSucceed), "",
			[]runner.Command{findRunningImage},
		},
		{
			"when find does not start",
			[]runnertest.Answer{{Err: errCannotStart}},
			pipeline.Fail(runningUnknownAt + errCannotStart.Error()), "",
			[]runner.Command{findRunningImage},
		},
		{
			"when find fails on the new image",
			[]runnertest.Answer{printed("13\n"), exited(1)},
			pipeline.Fail(newUnknownAt + findDidNotSucceed), "", both,
		},
		{
			"when find prints no size",
			[]runnertest.Answer{printed("13\n"), printed("9 9\n")},
			pipeline.Fail(newUnknownAt + `find printed "9 9", not a size`), "", both,
		},
	}
}

func TestInitramfsLooksAsRootWhenOnlyRootCan(t *testing.T) {
	t.Parallel()

	for _, tt := range rootLooks() {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := initramfsRun(t)

			outcome, commands := initramfsChecked(t, run, bootRefused(run, fs.ErrPermission), tt.answers...)
			assert.Equal(t, tt.outcome, outcome)
			assert.Equal(t, tt.commands, commands)
			assert.Equal(t, tt.out, run.out.String())
		})
	}
}

func TestInitramfsGivesFindTheNameOfTheImageAsItIs(t *testing.T) {
	t.Parallel()

	run := initramfsRun(t)
	run.root[newReleaseFile] = &fstest.MapFile{Data: []byte(`6.12.8-a*b?c[d]\e` + "\n")}

	outcome, commands := initramfsChecked(t, run, bootRefused(run, fs.ErrPermission), printed("13\n"), printed("9\n"))
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{findRunningImage, findImage(`initramfs-6.12.8-a\*b\?c\[d]\\e.img`)}, commands,
		"the characters of a pattern escaped")
}

func TestInitramfsFailsWhenItCannotLook(t *testing.T) {
	t.Parallel()

	run := initramfsRun(t)

	outcome, commands := initramfsChecked(t, run, bootRefused(run, errIO))
	assert.Equal(t, pipeline.Fail(runningUnknownAt+"stat boot/initramfs-6.12.5-gentoo.img: input/output error"),
		outcome)
	assert.Empty(t, commands, "not as root: only a refusal is")

	making := initramfsRun(t)
	withDracut(making, "new image")

	outcome, commands = initramfsChecked(t, making, bootRefused(making, errIO))
	assert.Equal(t, pipeline.Fail(newUnknownAt+"stat boot/initramfs-6.12.8-gentoo.img: input/output error"), outcome)
	assert.Equal(t, []runner.Command{makeImage}, commands)
}

func TestInitramfsFailsWithoutTheReleaseBuilt(t *testing.T) {
	t.Parallel()

	run := initramfsRun(t)
	withDracut(run, "new image")
	delete(run.root, newReleaseFile)

	outcome, commands := initramfsChecked(t, run, nil)
	assert.Equal(t, pipeline.Fail("could not read the release built in linux-6.12.8-gentoo: open "+newReleaseFile+
		": file does not exist"), outcome)
	assert.Empty(t, commands, "nothing made")
}

func TestInitramfsFailsWithoutATreeToCheck(t *testing.T) {
	t.Parallel()

	run := initramfsRun(t)
	withDracut(run, "new image")
	step := run.step(t, initramfsName)
	before := len(run.runner.Commands())

	assert.Equal(t, pipeline.Fail("no tree was chosen to build"), step.Run(t.Context(), run.env()))
	assert.Empty(t, run.runner.Commands()[before:])
}

// initramfsPretend is what the initramfs step of initramfsRun would do:
// how the run is changed, its root, nil for its own, and the lines.
type initramfsPretend struct {
	name   string
	change func(*kernelRun)
	root   func(*kernelRun) fs.FS
	lines  []string
}

// initramfsPretends are the ways the initramfs step of initramfsRun says
// what it would do.
func initramfsPretends() []initramfsPretend {
	const (
		checkLine  = "would check that the new kernel's initramfs, /boot/initramfs-{release}.img, is there and not empty"
		dracutLine = "dracut --force --kver '{release}' '/boot/initramfs-{release}.img'"
	)

	return []initramfsPretend{
		{
			withACommand, func(run *kernelRun) { withDracut(run, "") }, nil,
			[]string{
				"would run, as root, with the new kernel's release in place of {release}: " +
					"dracut --force --kver '{release}'",
				"then " + checkLine,
			},
		},
		{
			"when the running kernel has one", nil, nil,
			[]string{
				"the running kernel has an initramfs, " + runningImage + ": when the install has not made the new " +
					"kernel's, would make it, as root, with the new kernel's release in place of {release}: " + dracutLine,
				"then " + checkLine,
			},
		},
		{
			runningHasNone, func(run *kernelRun) { delete(run.root, relativeTo(runningImage)) }, nil,
			[]string{"the running kernel has no initramfs, " + runningImage + ": the new kernel would need none"},
		},
		{
			"when only root can tell", nil, func(run *kernelRun) fs.FS { return bootRefused(run, fs.ErrPermission) },
			[]string{
				"only root can see whether the running kernel has an initramfs, " + runningImage + ": if it has, " +
					"and the install has not made the new kernel's, would make it, as root, with the new kernel's " +
					"release in place of {release}: " + dracutLine,
				"then, if it has, " + checkLine,
			},
		},
	}
}

func TestInitramfsPretend(t *testing.T) {
	t.Parallel()

	for _, tt := range initramfsPretends() {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := initramfsRun(t)
			if tt.change != nil {
				tt.change(run)
			}

			step := run.step(t, initramfsName)
			run.runner = runnertest.Fake{}

			env := run.env()
			if tt.root != nil {
				env.Root = tt.root(run)
			}

			lines, err := step.Pretend(t.Context(), env)
			require.NoError(t, err)
			assert.Equal(t, tt.lines, lines)
			assert.Empty(t, run.runner.Commands(), "nothing run")
		})
	}
}

func TestInitramfsPretendFailsWhenItCannotLook(t *testing.T) {
	t.Parallel()

	run := initramfsRun(t)
	step := run.step(t, initramfsName)

	env := run.env()
	env.Root = bootRefused(run, errIO)

	_, err := step.Pretend(t.Context(), env)
	require.EqualError(t, err, runningUnknownAt+"stat boot/initramfs-6.12.5-gentoo.img: input/output error")
}
