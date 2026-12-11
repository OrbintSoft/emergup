// SPDX-License-Identifier: GPL-3.0-or-later

package steps_test

import (
	"io/fs"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/OrbintSoft/emergup/internal/config"
	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/runner/runnertest"
	"github.com/OrbintSoft/emergup/internal/steps"
)

// The bootloader step, its files, and what it says of them.
const (
	bootloaderName = "bootloader"
	grubConfig     = "/boot/grub/grub.cfg"
	grubMkconfig   = "grub-mkconfig"
	entriesDir     = "/efi/loader/entries"
	newImageName   = "initramfs-6.12.8-gentoo.img"
	grubListed     = grubConfig + "\n"
	namesRelease   = "==> the bootloader's configuration names the new kernel, " + newRelease + ": " + grubConfig + "\n"
	namesBoth      = "==> the bootloader's configuration names the new kernel, " + newRelease + ", and its " +
		"initramfs, " + newImageName + ": " + grubConfig + "\n"
	noFileNames = "no check file names the new kernel, " + newRelease + ": " + grubConfig
	noneNamesIt = "the check files that name the new kernel, " + newRelease + ", do not name its initramfs, " +
		newImageName + ": " + grubConfig
	grepFailed = "grep exited with status 2"
)

// The names of the cases of the tests of a step that runs a configured
// command, or can do without one, and of those whose grep does not start.
const (
	grepDoesNotStart    = "when grep does not start"
	commandFails        = "when the command fails"
	commandDoesNotStart = "when the command does not start"
	withACommand        = "with a command"
	withoutACommand     = "without a command"
)

// The commands of the bootloader step of bootloaderRun.
//
//nolint:gochecknoglobals // The commands every bootloader of bootloaderRun runs.
var (
	makeGrubConfig = runner.Command{
		Args: []string{grubMkconfig, "-o", grubConfig}, Mode: runner.Stream, Root: true,
	}
	grepRelease = grepNaming(newReleaseAlone, grubConfig)
	grepImage   = grepFor(newImageName, grubConfig)
)

// grepProgram searches the bootloader's files, and recursiveFlag makes it
// search the files under a directory.
const (
	grepProgram   = "grep"
	recursiveFlag = "--recursive"
)

// newReleaseAlone is the regular expression of grep that matches the new
// release.
const newReleaseAlone = `6\.12\.8-gentoo`

// grepNaming is the search, as root, of the files under files that name
// the release whose regular expression is release: neither a letter, a
// digit nor a dot before it, nor a letter, a digit, '-', '_' or '+' after
// it.
func grepNaming(release string, files ...string) runner.Command {
	return runner.Command{
		Args: append([]string{
			grepProgram, recursiveFlag, "--files-with-matches", "--extended-regexp",
			"--regexp=(^|[^[:alnum:].])" + release + "($|[^[:alnum:]_+-])", "--",
		}, files...),
		Mode: runner.Capture, Root: true,
	}
}

// grepFor is the search, as root, of the files under files that hold
// text.
func grepFor(text string, files ...string) runner.Command {
	return runner.Command{
		Args: append([]string{
			grepProgram, recursiveFlag, "--files-with-matches", "--fixed-strings", "--regexp=" + text, "--",
		}, files...),
		Mode: runner.Capture, Root: true,
	}
}

// bootloaderRun returns an initramfsRun, whose GRUB's configuration is
// there, as on every kernelRun.
func bootloaderRun(t *testing.T) *kernelRun {
	t.Helper()

	return initramfsRun(t)
}

// bootloaderChecked runs the select step of run, which selects the newest
// tree, then, with initramfs, its initramfs step, which finds both images
// as the user, then its bootloader step, all of the same steps and on
// root, nil for run's own, the bootloader's commands answered with
// answers. It returns how the bootloader ended and the commands it ran;
// the output is its alone.
func bootloaderChecked(t *testing.T, run *kernelRun, initramfs bool, root fs.FS, answers ...runnertest.Answer) (
	pipeline.Outcome, []runner.Command,
) {
	t.Helper()

	all := run.steps(t)

	env := run.env()
	if root != nil {
		env.Root = root
	}

	require.Equal(t, pipeline.Success(), stepNamed(t, all, selectName).Run(t.Context(), env))

	if initramfs {
		require.Equal(t, pipeline.Success(), stepNamed(t, all, initramfsName).Run(t.Context(), env))
	}

	before := len(run.runner.Commands())
	run.runner.Script(answers...)
	run.out.Reset()

	outcome := stepNamed(t, all, bootloaderName).Run(t.Context(), env)

	return outcome, plain(run.runner.Commands()[before:])
}

func TestBootloaderTakesItsConfiguration(t *testing.T) {
	t.Parallel()

	run := bootloaderRun(t)
	step := run.step(t, bootloaderName)

	assert.True(t, step.Enabled())
	assert.Equal(t, "update the bootloader's configuration", step.Title())

	_, isSelfConfirming := step.(pipeline.SelfConfirming)
	assert.False(t, isSelfConfirming, "the run asks whether to run it")

	checking := bootloaderRun(t)
	checking.cfg.Kernel.Steps.Bootloader.Command = []string{}
	assert.Equal(t, "check the bootloader's configuration", checking.step(t, bootloaderName).Title())

	disabled := bootloaderRun(t)
	disabled.cfg.Kernel.Steps.Bootloader.Enabled = false
	assert.False(t, disabled.step(t, bootloaderName).Enabled())
}

func TestBootloaderRunsItsCommandThenLooksForTheRelease(t *testing.T) {
	t.Parallel()

	run := bootloaderRun(t)

	outcome, commands := bootloaderChecked(t, run, false, nil, exited(0), printed(grubListed), printed(grubListed))
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{makeGrubConfig, grepRelease, namingRunning}, commands,
		"the command as root, then the searches as root, the initramfs not checked")
	assert.Equal(t, namesRelease+namesRunning, run.out.String())
}

func TestBootloaderLooksForTheInitramfsWhereTheReleaseIs(t *testing.T) {
	t.Parallel()

	run := bootloaderRun(t)
	run.root[relativeTo(entriesDir)+"/gentoo 6.12.8.conf"] = &fstest.MapFile{Data: []byte("title Gentoo\n")}
	run.cfg.Kernel.Steps.Bootloader.CheckFiles = config.Entries{grubConfig, entriesDir}

	outcome, commands := bootloaderChecked(t, run, true, nil,
		exited(0), printed(grubListed+entriesDir+"/gentoo 6.12.8.conf\n"), printed(grubListed), printed(grubListed))
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{
		makeGrubConfig, grepNaming(newReleaseAlone, grubConfig, entriesDir),
		grepFor(newImageName, grubConfig, entriesDir+"/gentoo 6.12.8.conf"),
		grepNaming(runningReleaseAlone, grubConfig, entriesDir),
	}, commands, "the image's name, in the files that name the release, a name a line; the running kernel anywhere")
	assert.Equal(t, namesBoth+namesRunning, run.out.String())
}

func TestBootloaderOnlyChecksWithoutACommand(t *testing.T) {
	t.Parallel()

	run := bootloaderRun(t)
	run.cfg.Kernel.Steps.Bootloader.Command = []string{}

	outcome, commands := bootloaderChecked(t, run, true, nil, printed(grubListed), printed(grubListed),
		printed(grubListed))
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{grepRelease, grepImage, namingRunning}, commands)
	assert.Equal(t, namesBoth+namesRunning, run.out.String())
}

func TestBootloaderSearchesTheCheckFilesThatAreThere(t *testing.T) {
	t.Parallel()

	run := bootloaderRun(t)
	run.cfg.Kernel.Steps.Bootloader.CheckFiles = config.Entries{entriesDir, grubConfig}

	_, commands := bootloaderChecked(t, run, false, nil, exited(0), printed(grubListed), printed(grubListed))
	assert.Equal(t, []runner.Command{makeGrubConfig, grepRelease, namingRunning}, commands, "no /efi/loader/entries")

	refused := bootloaderRun(t)
	refused.cfg.Kernel.Steps.Bootloader.CheckFiles = config.Entries{entriesDir, grubConfig}

	_, commands = bootloaderChecked(t, refused, false,
		efiRefused(refused), exited(0), printed(grubListed), printed(grubListed))
	assert.Equal(t, []runner.Command{
		makeGrubConfig, grepNaming(newReleaseAlone, entriesDir, grubConfig),
		grepNaming(runningReleaseAlone, entriesDir, grubConfig),
	}, commands, "one the user cannot look at is there for root to search")
}

func TestBootloaderLooksAtTheFilesTheCommandMade(t *testing.T) {
	t.Parallel()

	const made = "/boot/grub/custom.cfg"

	run := bootloaderRun(t)
	run.cfg.Kernel.Steps.Bootloader.CheckFiles = config.Entries{grubConfig, made}
	run.writes = map[string][2]string{"grub-mkconfig -o " + grubConfig: {relativeTo(made), "menuentry\n"}}

	outcome, commands := bootloaderChecked(t, run, false, nil, exited(0), printed(grubListed), printed(grubListed))
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{
		makeGrubConfig, grepNaming(newReleaseAlone, grubConfig, made), grepNaming(runningReleaseAlone, grubConfig, made),
	}, commands)
}

func TestBootloaderFailsWhenNoCheckFileIsLeft(t *testing.T) {
	t.Parallel()

	run := bootloaderRun(t)
	all := run.steps(t)
	require.Equal(t, pipeline.Success(), stepNamed(t, all, selectName).Run(t.Context(), run.env()))
	delete(run.root, relativeTo(grubConfig))

	assert.Equal(t, pipeline.Fail("none of the check files is there: "+grubConfig),
		stepNamed(t, all, bootloaderName).Run(t.Context(), run.env()), "removed since the run started")
}

func TestBootloaderTakesWhatGrepFoundDespiteAComplaint(t *testing.T) {
	t.Parallel()

	run := bootloaderRun(t)

	outcome, _ := bootloaderChecked(t, run, false, nil,
		exited(0), runnertest.Answer{Result: runner.Result{ExitCode: 2, Output: []byte(grubListed)}},
		printed(grubListed))
	assert.Equal(t, pipeline.Success(), outcome, "grep said what it could not read; a file it read names the release")
	assert.Equal(t, namesRelease+namesRunning, run.out.String())
}

// bootloaderFailure is a failure of the bootloader step of bootloaderRun:
// how the run is changed, whether the initramfs step ran first, the
// answers of the bootloader's commands, its reason, and the commands it
// ran.
type bootloaderFailure struct {
	name      string
	change    func(*kernelRun)
	initramfs bool
	answers   []runnertest.Answer
	want      string
	commands  []runner.Command
}

// bootloaderFailures are the ways the bootloader step of bootloaderRun
// fails.
func bootloaderFailures() []bootloaderFailure {
	return []bootloaderFailure{
		{
			commandFails, nil, false,
			[]runnertest.Answer{exited(1)},
			"grub-mkconfig exited with status 1",
			[]runner.Command{makeGrubConfig},
		},
		{
			commandDoesNotStart, nil, false,
			[]runnertest.Answer{{Err: errCannotStart}},
			errCannotStart.Error(),
			[]runner.Command{makeGrubConfig},
		},
		{
			"when no file names the release", nil, false,
			[]runnertest.Answer{exited(0), exited(1)},
			noFileNames,
			[]runner.Command{makeGrubConfig, grepRelease},
		},
		{
			"when grep fails", nil, false,
			[]runnertest.Answer{exited(0), exited(2)},
			grepFailed,
			[]runner.Command{makeGrubConfig, grepRelease},
		},
		{
			grepDoesNotStart, nil, false,
			[]runnertest.Answer{exited(0), {Err: errCannotStart}},
			errCannotStart.Error(),
			[]runner.Command{makeGrubConfig, grepRelease},
		},
		{
			"when the files that name the release do not name the initramfs", nil, true,
			[]runnertest.Answer{exited(0), printed(grubListed), exited(1)},
			noneNamesIt,
			[]runner.Command{makeGrubConfig, grepRelease, grepImage},
		},
		{
			"when grep fails on the initramfs", nil, true,
			[]runnertest.Answer{exited(0), printed(grubListed), exited(2)},
			grepFailed,
			[]runner.Command{makeGrubConfig, grepRelease, grepImage},
		},
		{
			"when no file names the running kernel", nil, false,
			[]runnertest.Answer{exited(0), printed(grubListed), exited(1)},
			"no check file names the running kernel, " + runningRelease + ": " + grubConfig,
			[]runner.Command{makeGrubConfig, grepRelease, namingRunning},
		},
		{
			"when grep fails on the running kernel", nil, true,
			[]runnertest.Answer{exited(0), printed(grubListed), printed(grubListed), {Err: errCannotStart}},
			errCannotStart.Error(),
			[]runner.Command{makeGrubConfig, grepRelease, grepImage, namingRunning},
		},
	}
}

func TestBootloaderFails(t *testing.T) {
	t.Parallel()

	for _, tt := range bootloaderFailures() {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := bootloaderRun(t)
			if tt.change != nil {
				tt.change(run)
			}

			outcome, commands := bootloaderChecked(t, run, tt.initramfs, nil, tt.answers...)
			assert.Equal(t, pipeline.Fail(tt.want), outcome)
			assert.Equal(t, tt.commands, commands)
			assert.Empty(t, run.out.String())
		})
	}
}

func TestBootloaderChecksTheReleaseAloneWhenTheNewKernelNeedsNoInitramfs(t *testing.T) {
	t.Parallel()

	run := bootloaderRun(t)
	delete(run.root, relativeTo(runningImage))
	delete(run.root, relativeTo(newImage))

	outcome, commands := bootloaderChecked(t, run, true, nil, exited(0), printed(grubListed), printed(grubListed))
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{makeGrubConfig, grepRelease, namingRunning}, commands,
		"the initramfs step found none needed")
}

func TestBootloaderFailsWithoutTheReleaseBuilt(t *testing.T) {
	t.Parallel()

	run := bootloaderRun(t)
	delete(run.root, newReleaseFile)

	outcome, commands := bootloaderChecked(t, run, false, nil)
	assert.Equal(t, pipeline.Fail("could not read the release built in linux-6.12.8-gentoo: open "+newReleaseFile+
		": file does not exist"), outcome)
	assert.Empty(t, commands, "nothing run")
}

func TestBootloaderFailsWithoutATreeToCheck(t *testing.T) {
	t.Parallel()

	run := bootloaderRun(t)
	step := run.step(t, bootloaderName)
	before := len(run.runner.Commands())

	assert.Equal(t, pipeline.Fail("no tree was chosen to build"), step.Run(t.Context(), run.env()))
	assert.Empty(t, run.runner.Commands()[before:])
}

func TestBootloaderPretend(t *testing.T) {
	t.Parallel()

	const (
		runLine   = "would run, as root: grub-mkconfig -o " + grubConfig
		compareIt = "would compare, as root, the titles of the entries of GRUB's menu with those of the copy " +
			"install saves, and ask when entries that are not a kernel's changed"
		checkLine = "would check, as root, that one of " + grubConfig + ", " + entriesDir +
			" names the new kernel's release, and its initramfs when it has one, and the running kernel's release"
	)

	tests := []struct {
		name       string
		command    []string
		installing bool
		lines      []string
	}{
		{
			withACommand,
			[]string{grubMkconfig, "-o", grubConfig},
			true,
			[]string{runLine, "then " + compareIt, "then " + checkLine},
		},
		{withoutACommand, []string{}, true, []string{compareIt, "then " + checkLine}},
		{
			"when install is turned off, and saves nothing to compare with",
			[]string{grubMkconfig, "-o", grubConfig},
			false,
			[]string{runLine, "then " + checkLine},
		},
		{"with nothing to run or compare", []string{}, false, []string{checkLine}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := bootloaderRun(t)
			run.cfg.Kernel.Steps.Bootloader.Command = tt.command
			run.cfg.Kernel.Steps.Bootloader.CheckFiles = config.Entries{grubConfig, entriesDir}
			run.cfg.Kernel.Steps.Install.Enabled = tt.installing
			step := run.step(t, bootloaderName)
			run.runner = runnertest.Fake{}

			lines, err := step.Pretend(t.Context(), run.env())
			require.NoError(t, err)
			assert.Equal(t, tt.lines, lines)
			assert.Empty(t, run.runner.Commands(), "nothing run")
		})
	}
}

// notSetUp is what emergup kernel says of a bootloader step it cannot run.
const notSetUp = ": set up [kernel.steps.bootloader] for the system's bootloader, or turn the step off"

func TestKernelRefusesABootloaderThatIsNotSetUp(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		change func(*kernelRun)
		want   string
	}{
		{
			"without its program", func(run *kernelRun) { delete(run.root, sbinGrubMkconfig) },
			"the bootloader's command, grub-mkconfig, is not installed" + notSetUp,
		},
		{
			"when its program cannot be run", func(run *kernelRun) {
				run.root[sbinGrubMkconfig] = &fstest.MapFile{Data: []byte("#!/bin/sh\n"), Mode: 0o644}
			},
			"the bootloader's command, grub-mkconfig, is not installed" + notSetUp,
		},
		{
			"when its program is a directory", func(run *kernelRun) {
				run.root[sbinGrubMkconfig] = &fstest.MapFile{Mode: fs.ModeDir | 0o755}
			},
			"the bootloader's command, grub-mkconfig, is not installed" + notSetUp,
		},
		{
			"with a program by its path", func(run *kernelRun) {
				run.cfg.Kernel.Steps.Bootloader.Command = []string{"./grub-mkconfig"}
			},
			"the bootloader's command, ./grub-mkconfig, is not installed" + notSetUp,
		},
		{
			"without its check files", func(run *kernelRun) { delete(run.root, relativeTo(grubConfig)) },
			"none of the bootloader's check files is there, " + grubConfig + notSetUp,
		},
		{
			"without check files", func(run *kernelRun) {
				run.cfg.Kernel.Steps.Bootloader.CheckFiles = config.Entries{}
			},
			"the bootloader's check-files lists no file" + notSetUp,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := newKernelRun(t)
			tt.change(run)

			plan, err := steps.Kernel(t.Context(), run.env(), run.cfg, steps.Options{})
			require.ErrorIs(t, err, steps.ErrBootloaderNotSetUp)
			require.EqualError(t, err, tt.want)
			assert.Empty(t, plan)
			assert.Equal(t, queries(), run.runner.Commands(), "nothing run but the queries, unprivileged")
		})
	}
}

func TestKernelTakesABootloaderThatIsSetUp(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		change func(*kernelRun)
	}{
		{"with its program in /usr/sbin", func(*kernelRun) {}},
		{"with its program in /sbin", func(run *kernelRun) { moveProgram(run, "sbin") }},
		{"with its program executable by its group alone, which root runs", func(run *kernelRun) {
			run.root[sbinGrubMkconfig] = &fstest.MapFile{Data: []byte("#!/bin/sh\n"), Mode: 0o654}
		}},
		{"with its program in /usr/local/sbin", func(run *kernelRun) { moveProgram(run, "usr/local/sbin") }},
		{"with its program on the PATH", func(run *kernelRun) {
			delete(run.root, sbinGrubMkconfig)
			run.onPath = append(run.onPath, grubMkconfig)
		}},
		{"with a program by its path on the PATH", func(run *kernelRun) {
			run.cfg.Kernel.Steps.Bootloader.Command = []string{"/opt/grub/grub-mkconfig"}
			run.onPath = append(run.onPath, "/opt/grub/grub-mkconfig")
		}},
		{withoutACommand, func(run *kernelRun) {
			delete(run.root, sbinGrubMkconfig)
			run.cfg.Kernel.Steps.Bootloader.Command = []string{}
		}},
		{"with a check file only root can look at", func(run *kernelRun) {
			delete(run.root, relativeTo(grubConfig))
			run.cfg.Kernel.Steps.Bootloader.CheckFiles = config.Entries{entriesDir}
		}},
		{"with one of its check files there", func(run *kernelRun) {
			run.cfg.Kernel.Steps.Bootloader.CheckFiles = config.Entries{entriesDir, grubConfig}
		}},
		{"turned off, set up or not", func(run *kernelRun) {
			delete(run.root, sbinGrubMkconfig)
			delete(run.root, relativeTo(grubConfig))
			run.cfg.Kernel.Steps.Bootloader.Enabled = false
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := newKernelRun(t)
			tt.change(run)

			env := run.env()
			env.Root = efiRefused(run)

			_, err := steps.Kernel(t.Context(), env, run.cfg, steps.Options{})
			require.NoError(t, err)
		})
	}
}

// efiRefused returns the root of run, on which only root can look under
// /efi, as on an EFI system partition mounted for root alone.
func efiRefused(run *kernelRun) rootOnly {
	return rootOnly{MapFS: run.root, dir: relativeTo(efiDir), err: fs.ErrPermission}
}

// moveProgram moves the grub-mkconfig of run into dir, of its root.
func moveProgram(run *kernelRun, dir string) {
	run.root[dir+"/grub-mkconfig"] = run.root[sbinGrubMkconfig]
	delete(run.root, sbinGrubMkconfig)
}
