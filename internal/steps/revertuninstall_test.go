// SPDX-License-Identifier: GPL-3.0-or-later

package steps_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/runner/runnertest"
)

// The uninstall of the revert, the listing install saved in the backup of
// the upgrade undone, and what is under /boot before and after the
// install, once more was added since: an intel-uc.img, GRUB's environment
// and a kernel of another release, whose name starts as the release undone.
const (
	uninstallName = "uninstall"
	listingBefore = lastBackup + "/files-before-install"
	bootBefore    = "/boot\n/boot/grub\n/boot/grub/grub.cfg\n/boot/vmlinuz-6.12.5-gentoo\n"
	bootAfter     = "/boot\n/boot/vmlinuz-6.12.8-gentoo\n/boot/grub\n/boot/grub/grubenv\n/boot/grub/grub.cfg\n" +
		"/boot/vmlinuz-6.12.5-gentoo\n/boot/System.map-6.12.8-gentoo\n/boot/config-6.12.8-gentoo\n" +
		"/boot/initramfs-6.12.8-gentoo.img\n/boot/vmlinuz-6.12.8-gentoo-r1\n/boot/intel-uc.img\n"
	// removeAskedFor is the question of the uninstall.
	removeAskedFor = "==> Remove them? [Y/s/a/?] "
	// bootLeft is what was added under /boot since the install and stays.
	bootLeft = "==> added under /boot since the install, without " + newRelease + " in their names, " +
		"left as they are:\n" +
		"    /boot/grub/grubenv\n    /boot/intel-uc.img\n    /boot/vmlinuz-6.12.8-gentoo-r1\n"
)

// The commands of the uninstall.
//
//nolint:gochecknoglobals // The commands every uninstall runs.
var (
	readListing  = runner.Command{Args: []string{catProgram, "--", listingBefore}, Mode: runner.Save, Root: true}
	removeUndone = elevated("rm", "--recursive", "--one-file-system", "--", newModules,
		"/boot/System.map-6.12.8-gentoo", "/boot/config-6.12.8-gentoo", "/boot/initramfs-6.12.8-gentoo.img",
		"/boot/vmlinuz-6.12.8-gentoo")
	undoneToRemove = "==> what is installed of the kernel undone, " + newRelease +
		", to remove as root:\n" +
		"    " + newModules + "\n    /boot/System.map-6.12.8-gentoo\n    /boot/config-6.12.8-gentoo\n" +
		"    /boot/initramfs-6.12.8-gentoo.img\n    /boot/vmlinuz-6.12.8-gentoo\n"
)

// uninstallRun returns an undoRun whose kernel undone has its modules,
// and whose upgrade's backup has the listing that install saved.
func uninstallRun(t *testing.T, keys ...rune) *kernelRun {
	t.Helper()

	run := undoRun(t)
	run.keys.keys = keys
	run.root["lib/modules/6.12.8-gentoo/kernel/fs/ext4.ko"] = &fstest.MapFile{Data: []byte("ko")}

	return run
}

// uninstalled runs the uninstall of run, its commands answered with
// answers, and returns how it ended and the commands it ran.
func uninstalled(t *testing.T, run *kernelRun, answers ...runnertest.Answer) (pipeline.Outcome, []runner.Command) {
	t.Helper()

	step := run.revertStep(t, uninstallName, false)
	run.runner.Script(answers...)

	outcome := step.Run(t.Context(), run.env())

	return outcome, plain(run.runner.Commands())
}

func TestRevertUninstallRemovesWhatIsInstalledOfTheKernelUndone(t *testing.T) {
	t.Parallel()

	run := uninstallRun(t, 'y')

	outcome, commands := uninstalled(t, run, noOwners(), printed(bootBefore), printed(bootAfter))
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{newOwners, readListing, listBoot, removeUndone}, commands,
		"the listings read and made as root, and neither shown nor logged")
	assert.Equal(t, undoneToRemove+bootLeft+removeAskedFor+"remove them\n"+
		"==> the kernel undone, "+newRelease+", is removed\n", run.out.String())
}

func TestRevertUninstallRemovesTheFilesOfTheReleaseThatWereThereBeforeTheInstall(t *testing.T) {
	t.Parallel()

	const (
		earlier = "/boot/vmlinuz-6.12.8-gentoo\n/boot/config-6.12.8-gentoo\n/boot/System.map-6.12.8-gentoo\n"
		kept    = "/boot/vmlinuz-6.12.8-gentoo.old\n/boot/config-6.12.8-gentoo.old\n/boot/System.map-6.12.8-gentoo.old\n"
	)

	run := uninstallRun(t, 'y')

	outcome, commands := uninstalled(t, run, noOwners(), printed(bootBefore+earlier), printed(bootAfter+kept))
	assert.Equal(t, pipeline.Success(), outcome)
	require.Len(t, commands, 4)
	assert.Equal(t, elevated("rm", "--recursive", "--one-file-system", "--", newModules,
		"/boot/System.map-6.12.8-gentoo", "/boot/System.map-6.12.8-gentoo.old", "/boot/config-6.12.8-gentoo",
		"/boot/config-6.12.8-gentoo.old", "/boot/initramfs-6.12.8-gentoo.img", "/boot/vmlinuz-6.12.8-gentoo",
		"/boot/vmlinuz-6.12.8-gentoo.old"), commands[3], "the build of an earlier attempt, and its .old copy")
	assert.Contains(t, run.out.String(), bootLeft, "what was added without the release left as before")
}

func TestRevertUninstallAsksItself(t *testing.T) {
	t.Parallel()

	step := uninstallRun(t).revertStep(t, uninstallName, false)

	assert.Equal(t, "remove the kernel undone", step.Title())
	assert.True(t, step.Enabled(), "it asks before it removes anything")

	confirming, isSelfConfirming := step.(pipeline.SelfConfirming)
	require.True(t, isSelfConfirming)
	assert.True(t, confirming.ConfirmsItself(), "it asks once it knows what it would remove")
}

func TestRevertUninstallKeepsTheKernelUndoneWhenAsked(t *testing.T) {
	t.Parallel()

	tests := []struct {
		key  rune
		want pipeline.Outcome
		said string
	}{
		{'s', pipeline.Skip("the kernel undone stays installed: you chose to keep it"), "keep them\n"},
		{'a', pipeline.Abort("you aborted the run"), "abort the run\n"},
	}
	for _, tt := range tests {
		t.Run(string(tt.key), func(t *testing.T) {
			t.Parallel()

			run := uninstallRun(t, tt.key)

			outcome, commands := uninstalled(t, run, noOwners(), printed(bootBefore), printed(bootAfter))
			assert.Equal(t, tt.want, outcome)
			assert.Equal(t, []runner.Command{newOwners, readListing, listBoot}, commands, "nothing removed")
			assert.Equal(t, undoneToRemove+bootLeft+removeAskedFor+tt.said, run.out.String())
		})
	}
}

func TestRevertUninstallRemovesWithoutAskingUnderYes(t *testing.T) {
	t.Parallel()

	run := uninstallRun(t)
	run.yes = true

	outcome, commands := uninstalled(t, run, noOwners(), printed(bootBefore), printed(bootAfter))
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, removeUndone, commands[3])
}

func TestRevertUninstallLeavesTheModulesThatAPackageStillOwns(t *testing.T) {
	t.Parallel()

	run := uninstallRun(t, 'y')

	outcome, commands := uninstalled(t, run, owning(newModules, broadcomSta+"-6.30"), printed(bootBefore),
		printed(bootAfter))
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, elevated("rm", "--recursive", "--one-file-system", "--", "/boot/System.map-6.12.8-gentoo",
		"/boot/config-6.12.8-gentoo", "/boot/initramfs-6.12.8-gentoo.img", "/boot/vmlinuz-6.12.8-gentoo"),
		commands[3])
	assert.True(t, strings.HasPrefix(run.out.String(), "==> "+broadcomSta+" still owns files in "+newModules+
		", which stay: rebuild their modules for the running kernel with modules first\n"), run.out.String())
}

func TestRevertUninstallLeavesTheModulesThatAreGone(t *testing.T) {
	t.Parallel()

	run := uninstallRun(t, 'y')
	delete(run.root, "lib/modules/6.12.8-gentoo/kernel/fs/ext4.ko")

	outcome, commands := uninstalled(t, run, noOwners(), printed(bootBefore), printed(bootAfter))
	assert.Equal(t, pipeline.Success(), outcome)
	assert.NotContains(t, commands[3].Args, newModules)
}

func TestRevertUninstallRemovesADirectoryOfTheReleaseAsAWhole(t *testing.T) {
	t.Parallel()

	run := uninstallRun(t, 'y')
	run.cfg.Kernel.Steps.Install.ListedDirs = append(run.cfg.Kernel.Steps.Install.ListedDirs, "/efi")

	const (
		efiBefore = "/efi\n/efi/0123abcd\n/efi/loader\n/efi/loader/entries\n"
		efiAfter  = efiBefore + "/efi/0123abcd/6.12.8-gentoo\n/efi/0123abcd/6.12.8-gentoo/linux\n" +
			"/efi/0123abcd/6.12.8-gentoo/initrd\n/efi/loader/entries/0123abcd-6.12.8-gentoo.conf\n" +
			"/efi/EFI\n/efi/EFI/memtest86\n/efi/EFI/memtest86/memtest.efi\n"
	)

	outcome, commands := uninstalled(t, run, noOwners(), printed(bootBefore+efiBefore), printed(bootAfter+efiAfter))
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, runner.Command{Args: []string{findProgram, bootDir, "/efi"}, Mode: runner.Save, Root: true},
		commands[2])
	assert.Equal(t, elevated("rm", "--recursive", "--one-file-system", "--", newModules,
		"/boot/System.map-6.12.8-gentoo", "/boot/config-6.12.8-gentoo", "/boot/initramfs-6.12.8-gentoo.img",
		"/boot/vmlinuz-6.12.8-gentoo", "/efi/0123abcd/6.12.8-gentoo", "/efi/loader/entries/0123abcd-6.12.8-gentoo.conf"),
		commands[3], "the modules first, then what was added in order, a directory without what is in it")
	assert.Contains(t, run.out.String(), "    /boot/vmlinuz-6.12.8-gentoo-r1\n    /efi/EFI\n==> Remove them?",
		"what was added without the release, a directory without what is in it")
}

func TestRevertUninstallRemovesNothingUnderTheListedDirectoriesWithoutTheListing(t *testing.T) {
	t.Parallel()

	found := foundUpgrade(t, false)
	found[0] = printed("2026-12-01T09-00-00/files-before-install\n" + lastBuilt + "/upgrade.toml\n")

	run := uninstallRun(t, 'y')
	step := run.revertStepAfter(t, uninstallName, false, found)
	run.runner.Script(noOwners())

	assert.Equal(t, pipeline.Success(), step.Run(t.Context(), run.env()))
	assert.Equal(t, []runner.Command{newOwners, elevated("rm", "--recursive", "--one-file-system", "--", newModules)},
		plain(run.runner.Commands()), "the listing of an older backup is not the upgrade's")
	assert.True(t, strings.HasPrefix(run.out.String(), "==> the upgrade's backup has no listing of the files "+
		"under /boot, which install saves: nothing there is removed\n"), run.out.String())
}

func TestRevertUninstallRemovesOnlyTheModulesWithoutListedDirectories(t *testing.T) {
	t.Parallel()

	run := uninstallRun(t, 'y')
	run.cfg.Kernel.Steps.Install.ListedDirs = nil

	outcome, commands := uninstalled(t, run, noOwners())
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{newOwners, elevated("rm", "--recursive", "--one-file-system", "--", newModules)},
		commands)
	assert.Equal(t, "==> what is installed of the kernel undone, "+newRelease+", to remove as root:\n"+
		"    "+newModules+"\n"+removeAskedFor+"remove them\n==> the kernel undone, "+newRelease+", is removed\n",
		run.out.String())
}

func TestRevertUninstallHasNothingToRemove(t *testing.T) {
	t.Parallel()

	run := uninstallRun(t)
	delete(run.root, "lib/modules/6.12.8-gentoo/kernel/fs/ext4.ko")

	outcome, commands := uninstalled(t, run, noOwners(), printed(bootBefore), printed(bootBefore))
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{newOwners, readListing, listBoot}, commands)
	assert.Equal(t, "==> nothing of the kernel undone, "+newRelease+", is left to remove\n", run.out.String())
}

func TestRevertUninstallFails(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		answers []runnertest.Answer
		want    string
	}{
		{
			"owners of the modules",
			[]runnertest.Answer{exited(2)},
			modulesNotFound + newRelease + ": qfile exited with status 2",
		},
		{
			"listing of the backup",
			[]runnertest.Answer{noOwners(), exited(1)},
			"could not read " + listingBefore + ": cat exited with status 1",
		},
		{
			"listing of now",
			[]runnertest.Answer{noOwners(), printed(bootBefore), exited(1)},
			"find exited with status 1",
		},
		{
			"removal",
			[]runnertest.Answer{noOwners(), printed(bootBefore), printed(bootAfter), exited(1)},
			"rm exited with status 1",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := uninstallRun(t, 'y')

			outcome, _ := uninstalled(t, run, tt.answers...)
			assert.Equal(t, pipeline.Fail(tt.want), outcome)
			assert.NotContains(t, run.out.String(), "is removed")
		})
	}
}

func TestRevertUninstallPretendsToRemoveTheKernelUndone(t *testing.T) {
	t.Parallel()

	run := uninstallRun(t)
	step := run.revertStep(t, uninstallName, true)

	lines, err := step.Pretend(t.Context(), run.env())
	require.NoError(t, err)
	assert.Equal(t, []string{
		"would remove, as root, once asked: the modules of the kernel undone, unless a package still owns files " +
			"there, and the files under /boot with the release undone in their names, there before the install or not",
		"would list what was added there since the listing that install saved without it, and leave it",
	}, lines)
	assert.Empty(t, run.runner.Commands())

	run.cfg.Kernel.Steps.Install.ListedDirs = nil
	step = run.revertStep(t, uninstallName, true)

	lines, err = step.Pretend(t.Context(), run.env())
	require.NoError(t, err)
	assert.Equal(t, []string{
		"would remove, as root, once asked: the modules of the kernel undone, unless a package still owns files there",
	}, lines)
}
