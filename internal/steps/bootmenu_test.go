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
)

// What grep finds of GRUB's menu: the start of each entry, up to its
// title, and of each line that boots a kernel, up to the kernel's file,
// as grub-mkconfig writes them, indented in a submenu.
const (
	topEntries = "menuentry 'Gentoo GNU/Linux'\n" +
		"submenu 'Advanced options for Gentoo GNU/Linux'\n"
	runningEntry = "\tmenuentry 'Gentoo GNU/Linux, with Linux 6.12.5-gentoo'\n" +
		"\t\tlinux /vmlinuz-6.12.5-gentoo\n"
	newEntry = "\tmenuentry 'Gentoo GNU/Linux, with Linux 6.12.8-gentoo'\n" +
		"\t\tlinux /vmlinuz-6.12.8-gentoo\n"
	firmwareEntry = "menuentry 'UEFI Firmware Settings'\n"
	bootNextEntry = "  menuentry 'Windows Boot Manager (EFI BootNext)'\n"
	proberEntry   = "menuentry 'Windows Boot Manager (on /dev/sdb1)'\n"
	menuBefore    = topEntries + runningEntry + firmwareEntry
	menuAfter     = topEntries + newEntry + runningEntry + firmwareEntry
)

// What the bootloader step says of GRUB's menu, and of the running kernel.
const (
	kernelsChanged = "==> the kernels' entries of GRUB's menu changed since the install:\n"
	newAdded       = "    added    Gentoo GNU/Linux, with Linux 6.12.8-gentoo\n"
	othersChanged  = "==> entries of GRUB's menu that are not a kernel's changed since the install:\n"
	bootNextAdded  = "    added    Windows Boot Manager (EFI BootNext)\n"
	proberRemoved  = "    removed  Windows Boot Manager (on /dev/sdb1)\n"
	fromGrubD      = "==> they come from the scripts of /etc/grub.d, which the settings of /etc/default/grub " +
		"turn on and off\n"
	bootNextHint = "==> those of the firmware's boot entries, \"(EFI BootNext)\", are turned off by " +
		"GRUB_DISABLE_BOOTNEXT=true\n"
	proberHint = "==> those of the systems os-prober finds, \"(on <device>)\", are left out by " +
		"GRUB_OS_PROBER_SKIP_LIST, with the UUIDs of their file systems, or all of them by " +
		"GRUB_DISABLE_OS_PROBER=true\n"
	keepMenu      = "==> Keep GRUB's menu with these entries? [Y/r/f/?] "
	keptMenu      = "keep the menu as it is"
	menuUnchanged = "==> GRUB's menu has the entries it had before the install\n"
	notCompared   = "==> could not read the entries of GRUB's menu, which are not compared: "
	namesRunning  = "==> the bootloader's configuration names the running kernel too, " + runningRelease + ": " +
		grubConfig + "\n"
	othersFailed = "entries of GRUB's menu that are not a kernel's changed since the install"
)

// grubMenuRegexp is the regular expression of grep that matches, in GRUB's
// configuration, the start of an entry up to its title, and of a line that
// boots a kernel up to the kernel's file.
const grubMenuRegexp = `^[[:space:]]*((menuentry|submenu)[[:space:]]+('([^']|'\\'')*'|"([^"\\]|\\.)*"|` +
	`[^[:space:]{;'"]+)|linux(16|efi)?[[:space:]]+[^[:space:]]+)`

// The searches of the bootloader step of menuRun, as root, of GRUB's menu:
// in the copy that install saved, and in the configuration.
//
//nolint:gochecknoglobals // The searches every bootloader of menuRun runs.
var (
	grepMenuBefore = grepMenu(savedGrubCopy)
	grepMenuAfter  = grepMenu(grubConfig)
)

// grepMenu is the search, as root, of GRUB's menu in the files under files,
// which prints what grubMenuRegexp matches alone.
func grepMenu(files ...string) runner.Command {
	return runner.Command{
		Args: append([]string{
			grepProgram, recursiveFlag, "--no-filename", "--only-matching", "--binary-files=without-match",
			"--extended-regexp", "--regexp=" + grubMenuRegexp, "--",
		}, files...),
		Mode: runner.Capture, Root: true,
	}
}

// menuRun returns a bootloaderRun whose keyboard answers with keys once
// the select step has selected the newest tree; a question asked without
// them stops the run.
func menuRun(t *testing.T, keys ...rune) *kernelRun {
	t.Helper()

	run := bootloaderRun(t)
	run.keys.keys = append(run.keys.keys, keys...)

	return run
}

// menuCompared runs the select step of run, its backup step and its
// install step, which saves GRUB's configuration, then its bootloader
// step, all of the same steps, the bootloader's commands answered with
// answers. It returns how the bootloader ended and the commands it ran;
// the output is its alone.
func menuCompared(t *testing.T, run *kernelRun, answers ...runnertest.Answer) (
	pipeline.Outcome, []runner.Command,
) {
	t.Helper()

	all := menuInstalled(t, run)

	before := len(run.runner.Commands())
	run.runner.Script(answers...)
	run.out.Reset()

	outcome := stepNamed(t, all, bootloaderName).Run(t.Context(), run.env())

	return outcome, plain(run.runner.Commands()[before:])
}

// menuInstalled runs the select step of run, its backup step and its
// install step, which saves GRUB's configuration, and returns the steps.
func menuInstalled(t *testing.T, run *kernelRun) []pipeline.Step {
	t.Helper()

	all := run.steps(t)
	require.Equal(t, pipeline.Success(), stepNamed(t, all, selectName).Run(t.Context(), run.env()))

	run.runner.Script(printed(vdbPath))
	require.Equal(t, pipeline.Success(), stepNamed(t, all, backupName).Run(t.Context(), run.env()))

	run.runner.Script(installedFine()...)
	require.Equal(t, pipeline.Success(), stepNamed(t, all, installName).Run(t.Context(), run.env()))

	return all
}

// menuChecked are the answers of the bootloader step of menuRun once it
// read GRUB's menu: both kernels found in its configuration.
func menuChecked() []runnertest.Answer {
	return []runnertest.Answer{printed(grubListed), printed(grubListed)}
}

// menuRead are the answers of the bootloader step of menuRun: its command,
// then GRUB's menu before and after, then both kernels found.
func menuRead(before, after string) []runnertest.Answer {
	return append([]runnertest.Answer{exited(0), printed(before), printed(after)}, menuChecked()...)
}

func TestBootloaderSaysTheKernelsEntriesAddedToGRUBsMenu(t *testing.T) {
	t.Parallel()

	run := menuRun(t)

	outcome, commands := menuCompared(t, run, menuRead(menuBefore, menuAfter)...)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{makeGrubConfig, grepMenuBefore, grepMenuAfter, grepRelease, namingRunning},
		commands, "the copy install saved and the configuration read as root, after the command")
	assert.Equal(t, kernelsChanged+newAdded+namesRelease+namesRunning, run.out.String(), "nothing asked")
}

func TestBootloaderTellsTheKernelsEntriesFromTheOthers(t *testing.T) {
	t.Parallel()

	const removedOld = "    removed  Gentoo GNU/Linux, with Linux 6.12.3-gentoo\n"

	tests := []struct {
		name          string
		before, after string
		said          string
	}{
		{
			"by a kernel the menu booted, no longer installed",
			menuBefore + "\tmenuentry 'Gentoo GNU/Linux, with Linux 6.12.3-gentoo'\n\t\tlinux /vmlinuz-6.12.3-gentoo\n",
			menuBefore, removedOld,
		},
		{
			"by a kernel the menu boots, as linuxefi does",
			menuBefore, menuBefore + "\tmenuentry 'Gentoo, 6.12.7-gentoo'\n\t\tlinuxefi /boot/kernel-6.12.7-gentoo\n",
			"    added    Gentoo, 6.12.7-gentoo\n",
		},
		{
			"by a release installed",
			menuBefore, menuBefore + "\tmenuentry 'Gentoo GNU/Linux, with Xen and Linux 6.12.6-gentoo'\n",
			"    added    Gentoo GNU/Linux, with Xen and Linux 6.12.6-gentoo\n",
		},
		{
			"by the new release, in its recovery entry",
			menuBefore, menuBefore + "\tmenuentry 'Gentoo GNU/Linux, with Linux 6.12.8-gentoo (recovery mode)'\n",
			"    added    Gentoo GNU/Linux, with Linux 6.12.8-gentoo (recovery mode)\n",
		},
		{
			"by a release named after a longer one",
			menuBefore, menuBefore + "\tmenuentry 'Gentoo 6.12.8-gentoo-r1, or 6.12.8-gentoo'\n",
			"    added    Gentoo 6.12.8-gentoo-r1, or 6.12.8-gentoo\n",
		},
		{
			"by the running release, in its earlier build",
			menuBefore, menuBefore + "\tmenuentry 'Gentoo GNU/Linux, with Linux 6.12.5-gentoo.old'\n",
			"    added    Gentoo GNU/Linux, with Linux 6.12.5-gentoo.old\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := menuRun(t)
			run.root["lib/modules/6.12.6-gentoo"] = &fstest.MapFile{Mode: fs.ModeDir | 0o755}

			outcome, _ := menuCompared(t, run, menuRead(tt.before, tt.after)...)
			assert.Equal(t, pipeline.Success(), outcome)
			assert.Equal(t, kernelsChanged+tt.said+namesRelease+namesRunning, run.out.String(), "nothing asked")
		})
	}
}

func TestBootloaderSaysThatGRUBsMenuHasTheEntriesItHad(t *testing.T) {
	t.Parallel()

	run := menuRun(t)

	outcome, _ := menuCompared(t, run, menuRead(menuAfter, menuAfter)...)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, menuUnchanged+namesRelease+namesRunning, run.out.String())
}

func TestBootloaderSaysNothingOfFilesWithoutGRUBsEntries(t *testing.T) {
	t.Parallel()

	run := menuRun(t)

	outcome, commands := menuCompared(t, run, append([]runnertest.Answer{exited(0), exited(1), exited(1)},
		menuChecked()...)...)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{makeGrubConfig, grepMenuBefore, grepMenuAfter, grepRelease, namingRunning},
		commands)
	assert.Equal(t, namesRelease+namesRunning, run.out.String(), "another bootloader's files")
}

func TestBootloaderComparesWithAMenuWithoutEntries(t *testing.T) {
	t.Parallel()

	const runningTitle = "Gentoo GNU/Linux, with Linux 6.12.5-gentoo\n"

	tests := []struct {
		name          string
		before, after runnertest.Answer
		said          string
	}{
		{"when the copy had none", exited(1), printed(newEntry + runningEntry), newAdded + "    added    " + runningTitle},
		{"when the configuration has none", printed(runningEntry), exited(1), "    removed  " + runningTitle},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := menuRun(t)

			outcome, _ := menuCompared(t, run, append([]runnertest.Answer{exited(0), tt.before, tt.after},
				menuChecked()...)...)
			assert.Equal(t, pipeline.Success(), outcome)
			assert.Equal(t, kernelsChanged+tt.said+namesRelease+namesRunning, run.out.String())
		})
	}
}

func TestBootloaderReadsTheMenuOfAConfigurationTheCommandMade(t *testing.T) {
	t.Parallel()

	run := menuRun(t)
	all := run.steps(t)
	require.Equal(t, pipeline.Success(), stepNamed(t, all, selectName).Run(t.Context(), run.env()))

	run.runner.Script(printed(vdbPath))
	require.Equal(t, pipeline.Success(), stepNamed(t, all, backupName).Run(t.Context(), run.env()))

	delete(run.root, relativeTo(grubConfig))
	run.runner.Script(installedFine()...)
	require.Equal(t, pipeline.Success(), stepNamed(t, all, installName).Run(t.Context(), run.env()),
		"no bootloader's file to save")

	run.writes = map[string][2]string{"grub-mkconfig -o " + grubConfig: {relativeTo(grubConfig), "menuentry\n"}}
	before := len(run.runner.Commands())
	run.runner.Script(append([]runnertest.Answer{exited(0), printed(newEntry)}, menuChecked()...)...)
	run.out.Reset()

	assert.Equal(t, pipeline.Success(), stepNamed(t, all, bootloaderName).Run(t.Context(), run.env()))
	assert.Equal(t, []runner.Command{makeGrubConfig, grepMenuAfter, grepRelease, namingRunning},
		plain(run.runner.Commands()[before:]), "no copy to read")
	assert.Equal(t, kernelsChanged+newAdded+namesRelease+namesRunning, run.out.String())
}

func TestBootloaderAsksOfEntriesThatNameNoKernel(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name, title, more string
	}{
		{"by a longer release", "Gentoo GNU/Linux, with Linux 6.12.8-gentoo-r1", ""},
		{"by a release that ends a longer one", "Gentoo 16.12.8-gentoo", ""},
		{"by a release after a dot", "Gentoo v.6.12.8-gentoo", ""},
		{"by a file of /lib/modules", "Gentoo 6.12.9-gentoo", ""},
		{"by a kernel without a release", "Memtest86+", "\t\tlinux /vmlinuz-\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := menuRun(t, 'y')
			run.root["lib/modules/6.12.9-gentoo"] = &fstest.MapFile{Data: []byte("not a release\n")}

			outcome, _ := menuCompared(t, run, menuRead(menuAfter, menuAfter+"menuentry '"+tt.title+"'\n"+tt.more)...)
			assert.Equal(t, pipeline.Success(), outcome)
			assert.Equal(t, othersChanged+"    added    "+tt.title+"\n"+fromGrubD+keepMenu+keptMenu+"\n"+
				namesRelease+namesRunning, run.out.String())
		})
	}
}

func TestBootloaderAsksWhenAnEntryThatIsNotAKernelsIsGone(t *testing.T) {
	t.Parallel()

	run := menuRun(t, 'y')

	outcome, _ := menuCompared(t, run, menuRead(menuAfter, topEntries+newEntry+runningEntry)...)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, othersChanged+"    removed  UEFI Firmware Settings\n"+fromGrubD+keepMenu+keptMenu+"\n"+
		namesRelease+namesRunning, run.out.String())
}

func TestBootloaderAsksWhenEntriesThatAreNotAKernelsChanged(t *testing.T) {
	t.Parallel()

	run := menuRun(t, 'y')

	outcome, commands := menuCompared(t, run, menuRead(menuBefore+bootNextEntry+proberEntry,
		menuAfter+bootNextEntry+bootNextEntry)...)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{makeGrubConfig, grepMenuBefore, grepMenuAfter, grepRelease, namingRunning},
		commands)
	assert.Equal(t, kernelsChanged+newAdded+
		othersChanged+bootNextAdded+proberRemoved+fromGrubD+bootNextHint+proberHint+
		keepMenu+keptMenu+"\n"+namesRelease+namesRunning,
		run.out.String(), "a title there once more is an entry added; the hints of the entries changed")
}

func TestBootloaderKeepsTheMenuUnderYes(t *testing.T) {
	t.Parallel()

	run := menuRun(t)
	run.yes = true

	outcome, _ := menuCompared(t, run, menuRead(menuBefore, menuAfter+bootNextEntry)...)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, kernelsChanged+newAdded+othersChanged+bootNextAdded+fromGrubD+bootNextHint+
		keepMenu+keptMenu+" (--yes)\n"+namesRelease+namesRunning, run.out.String())
}

func TestBootloaderRunsItsCommandAgainToCompareTheMenuAgain(t *testing.T) {
	t.Parallel()

	run := menuRun(t, 'r')

	outcome, commands := menuCompared(t, run, append([]runnertest.Answer{
		exited(0), printed(menuBefore), printed(menuAfter + bootNextEntry),
		exited(0), printed(menuBefore), printed(menuAfter),
	}, menuChecked()...)...)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{
		makeGrubConfig, grepMenuBefore, grepMenuAfter,
		makeGrubConfig, grepMenuBefore, grepMenuAfter, grepRelease, namingRunning,
	}, commands, "once /etc/default/grub is changed")
	assert.Equal(t, kernelsChanged+newAdded+othersChanged+bootNextAdded+fromGrubD+bootNextHint+
		keepMenu+"run grub-mkconfig again, once /etc/default/grub is changed\n"+
		kernelsChanged+newAdded+namesRelease+namesRunning, run.out.String())
}

func TestBootloaderFailsWhenTheMenuIsNotKept(t *testing.T) {
	t.Parallel()

	run := menuRun(t, 'f')

	outcome, commands := menuCompared(t, run, menuRead(menuBefore, menuBefore+proberEntry)...)
	assert.Equal(t, pipeline.Fail(othersFailed), outcome)
	assert.Equal(t, []runner.Command{makeGrubConfig, grepMenuBefore, grepMenuAfter}, commands, "nothing checked")
	assert.Equal(t, othersChanged+"    added    Windows Boot Manager (on /dev/sdb1)\n"+fromGrubD+proberHint+
		keepMenu+"fail the step: the menu of before is put back at the end of the run\n", run.out.String())
}

func TestBootloaderStopsWhenTheQuestionOnTheMenuIsNotAnswered(t *testing.T) {
	t.Parallel()

	run := menuRun(t)

	outcome, _ := menuCompared(t, run, menuRead(menuBefore, menuBefore+proberEntry)...)
	assert.Equal(t, pipeline.Abort(abortedRun), outcome)
}

func TestBootloaderWithoutACommandCannotRunItAgain(t *testing.T) {
	t.Parallel()

	run := menuRun(t, 'r', 'y')
	run.cfg.Kernel.Steps.Bootloader.Command = []string{}

	outcome, commands := menuCompared(t, run, append([]runnertest.Answer{
		printed(menuBefore), printed(menuAfter + firmwareEntry),
	}, menuChecked()...)...)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{grepMenuBefore, grepMenuAfter, grepRelease, namingRunning}, commands)
	assert.Equal(t, kernelsChanged+newAdded+othersChanged+"    added    UEFI Firmware Settings\n"+fromGrubD+
		"==> Keep GRUB's menu with these entries? [Y/f/?] \n"+
		"==> Not an answer: press one of the keys in brackets, or ? for the list.\n"+
		"==> Keep GRUB's menu with these entries? [Y/f/?] "+keptMenu+"\n"+namesRelease+namesRunning,
		run.out.String(), "no hint of its own for an entry of another script")
}

func TestBootloaderTakesTheTitlesAsGRUBQuotesThem(t *testing.T) {
	t.Parallel()

	run := menuRun(t, 'y')

	outcome, _ := menuCompared(t, run, menuRead(menuAfter,
		menuAfter+`menuentry 'Bob'\''s system' --class os {`+"\n"+
			`submenu  "Tools \"extra\""`+"\n"+
			"menuentry\tMemtest\n")...)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, othersChanged+
		"    added    Bob's system\n"+
		"    added    Tools \"extra\"\n"+
		"    added    Memtest\n"+
		fromGrubD+keepMenu+keptMenu+"\n"+namesRelease+namesRunning, run.out.String())
}

func TestBootloaderGoesOnWhenItCannotReadTheMenu(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		answers  []runnertest.Answer
		said     string
		commands []runner.Command
	}{
		{
			"when grep fails on the copy",
			[]runnertest.Answer{exited(0), exited(2)},
			grepFailed,
			[]runner.Command{makeGrubConfig, grepMenuBefore},
		},
		{
			"when grep fails on the configuration",
			[]runnertest.Answer{exited(0), printed(menuBefore), exited(2)},
			grepFailed,
			[]runner.Command{makeGrubConfig, grepMenuBefore, grepMenuAfter},
		},
		{
			grepDoesNotStart,
			[]runnertest.Answer{exited(0), {Err: errCannotStart}},
			errCannotStart.Error(),
			[]runner.Command{makeGrubConfig, grepMenuBefore},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := menuRun(t)

			outcome, commands := menuCompared(t, run, append(tt.answers, menuChecked()...)...)
			assert.Equal(t, pipeline.Success(), outcome)
			assert.Equal(t, append(tt.commands, grepRelease, namingRunning), commands, "the check goes on")
			assert.Equal(t, notCompared+tt.said+"\n"+namesRelease+namesRunning, run.out.String())
		})
	}
}

func TestBootloaderComparesTheMenuOnlyOnceInstallSavedIt(t *testing.T) {
	t.Parallel()

	run := menuRun(t)

	outcome, commands := bootloaderChecked(t, run, false, nil, append([]runnertest.Answer{exited(0)},
		menuChecked()...)...)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{makeGrubConfig, grepRelease, namingRunning}, commands, "install did not run")
}

// menuEnded runs the steps of run up to its install step, which saves
// GRUB's configuration, then its bootloader step, whose commands answer
// answers, and returns what the install step tells at the end of the run,
// which succeeded.
func menuEnded(t *testing.T, run *kernelRun, answers ...runnertest.Answer) []pipeline.Note {
	t.Helper()

	all := menuInstalled(t, run)

	run.runner.Script(answers...)
	require.Equal(t, pipeline.Success(), stepNamed(t, all, bootloaderName).Run(t.Context(), run.env()))

	concluding, isConcluding := stepNamed(t, all, installName).(pipeline.Concluding)
	require.True(t, isConcluding)

	return concluding.Conclude(t.Context(), run.env(), stepsEnded(pipeline.RunFinished, nil))
}

func TestTheEndNamesTheChangesOfGRUBsMenu(t *testing.T) {
	t.Parallel()

	const kernelsRow = `the kernels' entries of GRUB's menu changed since the install: ` +
		`added "Gentoo GNU/Linux, with Linux 6.12.8-gentoo"`

	run := menuRun(t)
	assert.Equal(t, rebootNote(kernelsRow), menuEnded(t, run, menuRead(menuBefore, menuAfter)...))

	kept := menuRun(t, 'y')
	assert.Equal(t, rebootNote(kernelsRow+`; removed "Gentoo GNU/Linux, with Linux 6.12.5-gentoo"`,
		`entries of GRUB's menu that are not a kernel's changed since the install, and were kept: `+
			`added "Windows Boot Manager (EFI BootNext)", "Windows Boot Manager (EFI BootNext)"; `+
			`removed "UEFI Firmware Settings"`),
		menuEnded(t, kept, menuRead(menuBefore, topEntries+newEntry+bootNextEntry+bootNextEntry)...))

	unchanged := menuRun(t)
	assert.Equal(t, rebootNote(), menuEnded(t, unchanged, menuRead(menuAfter, menuAfter)...), "nothing changed")
}

func TestTheEndForgetsTheChangesOfAMenuComparedAgain(t *testing.T) {
	t.Parallel()

	run := menuRun(t, 'r')

	assert.Equal(t, rebootNote(), menuEnded(t, run, append([]runnertest.Answer{
		exited(0), printed(menuBefore), printed(menuBefore + proberEntry),
		exited(0), printed(menuBefore), printed(menuBefore),
	}, menuChecked()...)...), "only what the last comparison found")
}

func TestTheEndForgetsTheChangesOfAnEarlierAttempt(t *testing.T) {
	t.Parallel()

	run := menuRun(t)
	all := menuInstalled(t, run)
	bootloader := stepNamed(t, all, bootloaderName)

	run.runner.Script(exited(0), printed(menuBefore), printed(menuAfter), exited(1))
	require.Equal(t, pipeline.Fail(noFileNames), bootloader.Run(t.Context(), run.env()))

	run.runner.Script(append([]runnertest.Answer{exited(0), exited(2)}, menuChecked()...)...)
	require.Equal(t, pipeline.Success(), bootloader.Run(t.Context(), run.env()), "the menu not read again")

	concluding, isConcluding := stepNamed(t, all, installName).(pipeline.Concluding)
	require.True(t, isConcluding)
	assert.Equal(t, rebootNote(), concluding.Conclude(t.Context(), run.env(), stepsEnded(pipeline.RunFinished, nil)))
}
