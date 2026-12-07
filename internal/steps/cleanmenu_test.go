// SPDX-License-Identifier: GPL-3.0-or-later

package steps_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/OrbintSoft/emergup/internal/config"
	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/runner/runnertest"
)

// The entries of GRUB's menu of the kernels of cleanRun, as grep prints
// them, and its menu before and after the kernels not kept are removed.
const (
	secondEntry = "\tmenuentry 'Gentoo GNU/Linux, with Linux 6.12.7-gentoo'\n" +
		"\t\tlinux /vmlinuz-6.12.7-gentoo\n"
	olderEntry = "\tmenuentry 'Gentoo GNU/Linux, with Linux 6.12.3-gentoo'\n" +
		"\t\tlinux /vmlinuz-6.12.3-gentoo\n"
	oldestEntry = "\tmenuentry 'Gentoo GNU/Linux, with Linux 6.12.1-gentoo'\n" +
		"\t\tlinux /vmlinuz-6.12.1-gentoo\n"
	menuOfAll  = topEntries + newEntry + secondEntry + runningEntry + olderEntry + oldestEntry + firmwareEntry
	menuOfKept = topEntries + newEntry + secondEntry + runningEntry + firmwareEntry
)

// What clean says of the bootloader's configuration once it removed the
// kernels not kept.
const (
	removedEntries = "==> the kernels' entries of GRUB's menu changed once the kernels not kept were removed:\n" +
		"    removed  Gentoo GNU/Linux, with Linux 6.12.3-gentoo\n" +
		"    removed  Gentoo GNU/Linux, with Linux 6.12.1-gentoo\n"
	namesTheKept = "==> the bootloader's configuration names the kernels kept, 6.12.8-gentoo, 6.12.5-gentoo, " +
		"6.12.7-gentoo, and none of those removed: " + grubConfig + "\n"
	mayStillName = "==> the bootloader's configuration may still name the kernels removed, as "
	runItAgain   = ": run grub-mkconfig -o " + grubConfig + "\n"
)

// The regular expressions of grep that match the releases of the kernels
// of cleanRun kept beside the new and the running one, and not kept.
const (
	secondAlone = `6\.12\.7-gentoo`
	olderAlone  = `6\.12\.3-gentoo`
	oldestAlone = `6\.12\.1-gentoo`
)

// menuCleanRun returns a cleanRun whose bootloader step is on.
func menuCleanRun(t *testing.T, keys ...rune) *kernelRun {
	t.Helper()

	run := cleanRun(t, keys...)
	run.cfg.Kernel.Steps.Bootloader.Enabled = true

	return run
}

// menuCleaned runs the select step of run, which selects the newest tree,
// its bootloader step, which updates GRUB's configuration and finds both
// kernels there, then its clean step, all of the same steps, the clean's
// commands answered with answers. It returns how the clean ended and the
// commands it ran; the output is the clean's alone.
func menuCleaned(t *testing.T, run *kernelRun, answers ...runnertest.Answer) (pipeline.Outcome, []runner.Command) {
	t.Helper()

	all := run.steps(t)
	require.Equal(t, pipeline.Success(), stepNamed(t, all, selectName).Run(t.Context(), run.env()))

	if len(run.cfg.Kernel.Steps.Bootloader.Command) > 0 {
		run.runner.Script(exited(0))
	}

	run.runner.Script(printed(grubListed), printed(grubListed))
	require.Equal(t, pipeline.Success(), stepNamed(t, all, bootloaderName).Run(t.Context(), run.env()))

	before := len(run.runner.Commands())
	run.runner.Script(answers...)
	run.out.Reset()

	outcome := stepNamed(t, all, cleanName).Run(t.Context(), run.env())

	return outcome, plain(run.runner.Commands()[before:])
}

// keptChecked are the searches of GRUB's configuration for the kernels of
// cleanRun kept, then for those removed.
func keptChecked() []runner.Command {
	return []runner.Command{
		grepNaming(newReleaseAlone, grubConfig), grepNaming(runningReleaseAlone, grubConfig),
		grepNaming(secondAlone, grubConfig), grepNaming(olderAlone, grubConfig), grepNaming(oldestAlone, grubConfig),
	}
}

// keptFound are the answers of keptChecked once GRUB's configuration names
// the kernels kept, and none of those removed.
func keptFound() []runnertest.Answer {
	return []runnertest.Answer{printed(grubListed), printed(grubListed), printed(grubListed), exited(1), exited(1)}
}

func TestCleanRunsTheBootloadersCommandAgainOnceItRemovedKernels(t *testing.T) {
	t.Parallel()

	run := menuCleanRun(t, 'y', 'y')

	outcome, commands := menuCleaned(t, run, slices.Concat(cleanedFine(), []runnertest.Answer{
		printed(menuOfAll), exited(0), printed(menuOfKept),
	}, keptFound())...)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, slices.Concat(cleanedAll(), []runner.Command{
		grepMenu(grubConfig), makeGrubConfig, grepMenu(grubConfig),
	}, keptChecked()), commands)
	assert.Equal(t, keptThree+takenOutTwo+removeAsked+"remove them\n"+leftIntro+olderLeft+oldestLeft+kernelsAsked+
		"remove them\n"+bothRemoved+removedEntries+namesTheKept, run.out.String())
}

func TestCleanOnlyChecksTheBootloadersConfigurationWithoutACommand(t *testing.T) {
	t.Parallel()

	run := menuCleanRun(t, 'y', 'y')
	run.cfg.Kernel.Steps.Bootloader.Command = []string{}

	outcome, commands := menuCleaned(t, run, slices.Concat(cleanedFine(), []runnertest.Answer{
		printed(menuOfAll), printed(menuOfAll),
		printed(grubListed), printed(grubListed), printed(grubListed), printed(grubListed), exited(1),
	})...)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, slices.Concat(cleanedAll(), []runner.Command{grepMenu(grubConfig), grepMenu(grubConfig)},
		keptChecked()), commands)
	assert.True(t, strings.HasSuffix(run.out.String(), bothRemoved+
		"==> GRUB's menu has the entries it had before the kernels not kept were removed\n"+
		mayStillName+"the check files still name the kernels removed 6.12.3-gentoo: update it\n"), run.out.String())
}

func TestCleanSaysWhatIsWrongWithTheBootloadersConfigurationAndGoesOn(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name     string
		answers  []runnertest.Answer
		commands []runner.Command
		said     string
	}{
		{
			commandFails,
			[]runnertest.Answer{printed(menuOfAll), exited(1)},
			[]runner.Command{grepMenu(grubConfig), makeGrubConfig},
			mayStillName + "grub-mkconfig exited with status 1" + runItAgain,
		},
		{
			"when it names a kernel removed, and not one kept",
			slices.Concat([]runnertest.Answer{printed(menuOfAll), exited(0), printed(menuOfAll)},
				[]runnertest.Answer{printed(grubListed), printed(grubListed), exited(1), printed(grubListed), exited(1)}),
			slices.Concat([]runner.Command{grepMenu(grubConfig), makeGrubConfig, grepMenu(grubConfig)}, keptChecked()),
			"==> GRUB's menu has the entries it had before the kernels not kept were removed\n" + mayStillName +
				"no check file names the kernels kept 6.12.7-gentoo; the check files still name the kernels removed " +
				"6.12.3-gentoo" + runItAgain,
		},
		{
			"when grep fails",
			[]runnertest.Answer{printed(menuOfAll), exited(0), printed(menuOfKept), exited(2)},
			slices.Concat([]runner.Command{grepMenu(grubConfig), makeGrubConfig, grepMenu(grubConfig)},
				keptChecked()[:1]),
			removedEntries + mayStillName + grepFailed + runItAgain,
		},
		{
			"when the menu before cannot be read",
			slices.Concat([]runnertest.Answer{exited(2), exited(0)}, keptFound()),
			slices.Concat([]runner.Command{grepMenu(grubConfig), makeGrubConfig}, keptChecked()),
			notCompared + grepFailed + "\n" + namesTheKept,
		},
		{
			"when the configuration has no entry of GRUB's",
			slices.Concat([]runnertest.Answer{exited(1), exited(0), exited(1)}, keptFound()),
			slices.Concat([]runner.Command{grepMenu(grubConfig), makeGrubConfig, grepMenu(grubConfig)}, keptChecked()),
			namesTheKept,
		},
		{
			"when the menu after cannot be read",
			slices.Concat([]runnertest.Answer{printed(menuOfAll), exited(0), exited(2)}, keptFound()),
			slices.Concat([]runner.Command{grepMenu(grubConfig), makeGrubConfig, grepMenu(grubConfig)}, keptChecked()),
			notCompared + grepFailed + "\n" + namesTheKept,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := menuCleanRun(t, 'y', 'y')

			outcome, commands := menuCleaned(t, run, slices.Concat(cleanedFine(), tt.answers)...)
			assert.Equal(t, pipeline.Success(), outcome, "the step goes on")
			assert.Equal(t, append(cleanedAll(), tt.commands...), commands)
			assert.True(t, strings.HasSuffix(run.out.String(), bothRemoved+tt.said), run.out.String())
		})
	}
}

func TestCleanSaysWhenNoCheckFileIsLeftOnceItRemovedKernels(t *testing.T) {
	t.Parallel()

	run := menuCleanRun(t, 'y', 'y')
	run.removes = map[string]string{strings.Join(removedLeft().Args, " "): relativeTo(grubConfig)}

	outcome, commands := menuCleaned(t, run, cleanedFine()...)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, cleanedAll(), commands)
	assert.True(t, strings.HasSuffix(run.out.String(), bothRemoved+mayStillName+
		"none of the check files is there: "+grubConfig+runItAgain), run.out.String())
}

func TestCleanSaysWhenTheBootloaderStepDidNotUpdateTheConfiguration(t *testing.T) {
	t.Parallel()

	run := menuCleanRun(t, 'y', 'y')

	outcome, commands := cleaned(t, run, nil, cleanedFine()...)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, cleanedAll(), commands, "the bootloader's command not run")
	assert.True(t, strings.HasSuffix(run.out.String(), bothRemoved+mayStillName+
		"bootloader did not update it for the new kernel"+runItAgain), run.out.String())
}

func TestCleanLeavesTheBootloaderAsItIsWhenItRemovedNoKernel(t *testing.T) {
	t.Parallel()

	run := menuCleanRun(t, 'y', 's')

	outcome, commands := menuCleaned(t, run, cleanedFine()[:7]...)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, append(cleanedSources(), leftOwners()), commands)
	assert.True(t, strings.HasSuffix(run.out.String(), "you chose to keep them\n"), run.out.String())
}

func TestCleanLeavesTheBootloaderAsItIsWhenNoRemovalRan(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name     string
		cleaner  []string
		answers  []runnertest.Answer
		outcome  pipeline.Outcome
		commands []runner.Command
	}{
		{
			"aborted at the removal's question", nil, cleanedFine()[:7], pipeline.Abort("you aborted the run"),
			append(cleanedSources(), leftOwners()),
		},
		{
			"aborted at the cleaner's question",
			[]string{ecleanKernel, numOption, config.PlaceholderKeep},
			cleanedFine()[:6], pipeline.Abort("you aborted the run"), cleanedSources(),
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := menuCleanRun(t, 'y', 'a')
			run.cfg.Kernel.Steps.Clean.Cleaner = tt.cleaner

			outcome, commands := menuCleaned(t, run, tt.answers...)
			assert.Equal(t, tt.outcome, outcome)
			assert.Equal(t, tt.commands, commands, "grub-mkconfig does not run again")
		})
	}
}

func TestCleanUpdatesTheBootloaderOnceTheCleanerRemovedKernels(t *testing.T) {
	t.Parallel()

	cleaner := []string{ecleanKernel, numOption, config.PlaceholderKeep}

	for _, tt := range []struct {
		name     string
		removes  map[string]string
		answers  []runnertest.Answer
		commands []runner.Command
		said     string
	}{
		{
			"those whose modules it removed",
			map[string]string{"eclean-kernel --num 3": relativeTo(modulesOf(olderRelease))},
			[]runnertest.Answer{
				printed(menuOfAll), exited(0), printed(topEntries + newEntry + secondEntry + runningEntry + oldestEntry +
					firmwareEntry),
				printed(grubListed), printed(grubListed), exited(1),
			},
			[]runner.Command{
				grepMenu(grubConfig), makeGrubConfig, grepMenu(grubConfig), grepNaming(newReleaseAlone, grubConfig),
				grepNaming(runningReleaseAlone, grubConfig), grepNaming(olderAlone, grubConfig),
			},
			"==> the kernels' entries of GRUB's menu changed once the kernels not kept were removed:\n" +
				"    removed  Gentoo GNU/Linux, with Linux 6.12.3-gentoo\n" +
				"==> the bootloader's configuration names the kernels kept, 6.12.8-gentoo, 6.12.5-gentoo, and none " +
				"of those removed: " + grubConfig + "\n",
		},
		{"not when it removed none", nil, nil, nil, cleanerAsked + "run it\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := menuCleanRun(t, 'y', 'y')
			run.cfg.Kernel.Steps.Clean.Cleaner = cleaner
			run.removes = tt.removes

			outcome, commands := menuCleaned(t, run, slices.Concat(cleanedFine()[:6], []runnertest.Answer{exited(0)},
				tt.answers)...)
			assert.Equal(t, pipeline.Success(), outcome)
			assert.Equal(t, slices.Concat(cleanedSources(), []runner.Command{elevated(ecleanKernel, numOption, "3")},
				tt.commands), commands)
			assert.True(t, strings.HasSuffix(run.out.String(), tt.said), run.out.String())
		})
	}
}

// failedRemoval is a removal of the kernels not kept that fails: by the
// cleaner, when set, or by emergup's rm, which removes removes, the
// commands after it answered with answers; and what clean then runs and
// says, and why it fails.
type failedRemoval struct {
	name     string
	cleaner  []string
	removes  string
	answers  []runnertest.Answer
	commands []runner.Command
	said     string
	why      string
}

// failedRemovals are the removals of TestCleanUpdatesTheBootloaderOnceARemovalFailed.
func failedRemovals() []failedRemoval {
	const rmFailed = "rm exited with status 1"

	olderGone := relativeTo(modulesOf(olderRelease))
	menuWithoutOlder := topEntries + newEntry + secondEntry + runningEntry + oldestEntry + firmwareEntry
	withoutOlder := "==> the kernels' entries of GRUB's menu changed once the kernels not kept were removed:\n" +
		"    removed  Gentoo GNU/Linux, with Linux 6.12.3-gentoo\n"
	namesKept := "==> the bootloader's configuration names the kernels kept, 6.12.8-gentoo, 6.12.5-gentoo, "

	return []failedRemoval{
		{
			"the kernels whose modules emergup's rm removed", nil, olderGone,
			[]runnertest.Answer{
				exited(1), printed(menuOfAll), exited(0), printed(menuWithoutOlder),
				printed(grubListed), printed(grubListed), printed(grubListed), exited(1),
			},
			slices.Concat(cleanedAll(), []runner.Command{
				grepMenu(grubConfig), makeGrubConfig, grepMenu(grubConfig), grepNaming(newReleaseAlone, grubConfig),
				grepNaming(runningReleaseAlone, grubConfig), grepNaming(secondAlone, grubConfig),
				grepNaming(olderAlone, grubConfig),
			}),
			withoutOlder + namesKept + "6.12.7-gentoo, and none of those removed: " + grubConfig + "\n",
			rmFailed,
		},
		{
			"no kernel, as rm removed no modules", nil, "",
			[]runnertest.Answer{
				exited(1), printed(menuOfAll), exited(0), printed(menuOfAll),
				printed(grubListed), printed(grubListed), printed(grubListed),
			},
			slices.Concat(cleanedAll(), []runner.Command{
				grepMenu(grubConfig), makeGrubConfig, grepMenu(grubConfig), grepNaming(newReleaseAlone, grubConfig),
				grepNaming(runningReleaseAlone, grubConfig), grepNaming(secondAlone, grubConfig),
			}),
			kernelsAsked + "remove them\n==> GRUB's menu has the entries it had before the kernels not kept were " +
				"removed\n" + namesKept + "6.12.7-gentoo: " + grubConfig + "\n",
			rmFailed,
		},
		{
			"the kernels whose modules the cleaner removed",
			[]string{ecleanKernel, numOption, config.PlaceholderKeep},
			olderGone,
			[]runnertest.Answer{
				exited(2), printed(menuOfAll), exited(0), printed(menuWithoutOlder),
				printed(grubListed), printed(grubListed), exited(1),
			},
			slices.Concat(cleanedSources(), []runner.Command{
				elevated(ecleanKernel, numOption, "3"), grepMenu(grubConfig), makeGrubConfig, grepMenu(grubConfig),
				grepNaming(newReleaseAlone, grubConfig), grepNaming(runningReleaseAlone, grubConfig),
				grepNaming(olderAlone, grubConfig),
			}),
			withoutOlder + namesKept + "and none of those removed: " + grubConfig + "\n",
			"eclean-kernel exited with status 2",
		},
	}
}

func TestCleanUpdatesTheBootloaderOnceARemovalFailed(t *testing.T) {
	t.Parallel()

	for _, tt := range failedRemovals() {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := menuCleanRun(t, 'y', 'y')
			run.cfg.Kernel.Steps.Clean.Cleaner = tt.cleaner

			removal, cleaning := strings.Join(removedLeft().Args, " "), cleanedFine()[:7]
			if len(tt.cleaner) > 0 {
				removal, cleaning = "eclean-kernel --num 3", cleanedFine()[:6]
			}

			if tt.removes != "" {
				run.removes = map[string]string{removal: tt.removes}
			}

			outcome, commands := menuCleaned(t, run, slices.Concat(cleaning, tt.answers)...)
			assert.Equal(t, pipeline.Fail(tt.why), outcome, "the step still fails")
			assert.Equal(t, tt.commands, commands)
			assert.True(t, strings.HasSuffix(run.out.String(), tt.said), run.out.String())
		})
	}
}

func TestCleanPretendSaysHowItWouldUpdateTheBootloader(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name    string
		command []string
		line    string
	}{
		{
			withACommand,
			[]string{grubMkconfig, "-o", grubConfig},
			"then, once kernels are removed or a removal failed, would run again, as root: grub-mkconfig -o " +
				grubConfig + ", say how GRUB's menu changed, and check, as root, that one of " + grubConfig +
				" names the kernels kept and none of those removed",
		},
		{
			withoutACommand,
			[]string{},
			"then, once kernels are removed or a removal failed, would check, as root, that one of " + grubConfig +
				" names the kernels kept and none of those removed",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := menuCleanRun(t)
			run.cfg.Kernel.Steps.Bootloader.Command = tt.command

			lines, err := run.step(t, cleanName).Pretend(t.Context(), run.env())
			require.NoError(t, err)
			require.Len(t, lines, 6)
			assert.Equal(t, tt.line, lines[4], "before the last line")
		})
	}
}

// cleanEnded runs the select step of run, its backup step, its install
// step, which saves GRUB's configuration, its bootloader step, which finds
// GRUB's menu as it was, then its clean step once for each slice of
// answers, which answer its commands, and returns what the end of the run
// says of the new kernel.
func cleanEnded(t *testing.T, run *kernelRun, answers ...[]runnertest.Answer) []pipeline.Note {
	t.Helper()

	all := menuInstalled(t, run)

	run.runner.Script(menuRead(menuAfter, menuAfter)...)
	require.Equal(t, pipeline.Success(), stepNamed(t, all, bootloaderName).Run(t.Context(), run.env()))

	for _, each := range answers {
		run.runner.Script(each...)
		require.Equal(t, pipeline.Success(), stepNamed(t, all, cleanName).Run(t.Context(), run.env()))
	}

	concluding, isConcluding := stepNamed(t, all, installName).(pipeline.Concluding)
	require.True(t, isConcluding)

	return concluding.Conclude(t.Context(), run.env(), stepsEnded(pipeline.RunFinished, nil))
}

// The rows of the end of the run once clean removed the kernels not kept.
const (
	removedRow = "the kernels not kept were removed: 6.12.3-gentoo, 6.12.1-gentoo"
	leftRow    = "the bootloader's configuration may still name them, as grub-mkconfig exited with status 1: " +
		"run grub-mkconfig -o " + grubConfig
)

func TestTheEndNamesTheKernelsCleanRemoved(t *testing.T) {
	t.Parallel()

	updated := menuCleanRun(t, 'y', 'y')
	assert.Equal(t, rebootNote(removedRow), cleanEnded(t, updated, slices.Concat(cleanedFine(),
		[]runnertest.Answer{printed(menuOfAll), exited(0), printed(menuOfKept)}, keptFound())))

	left := menuCleanRun(t, 'y', 'y')
	assert.Equal(t, rebootNote(removedRow, leftRow), cleanEnded(t, left, slices.Concat(cleanedFine(),
		[]runnertest.Answer{printed(menuOfAll), exited(1)})), "and that the bootloader may still name them")

	kept := menuCleanRun(t, 'y', 's')
	assert.Equal(t, rebootNote(), cleanEnded(t, kept, cleanedFine()[:7]), "none removed")
}

func TestTheEndForgetsTheKernelsAnEarlierCleanRemoved(t *testing.T) {
	t.Parallel()

	run := menuCleanRun(t, 'y', 'y', 'y', 's')

	assert.Equal(t, rebootNote(), cleanEnded(t, run,
		slices.Concat(cleanedFine(), []runnertest.Answer{printed(menuOfAll), exited(1)}),
		cleanedFine()[:7]), "only what the last attempt did")
}
