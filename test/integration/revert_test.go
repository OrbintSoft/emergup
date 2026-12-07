// SPDX-License-Identifier: GPL-3.0-or-later

//go:build integration

package integration_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The revert command, the module of emergup-test/kernel-module under the
// modules of a release, and a file in /boot that only the listings of the
// files under it name.
const (
	commandRevert = "revert"
	testModule    = "/extra/emergup-test.ko"
	listedOnly    = "/boot/memtest86.bin"
)

// undoing is what the revert says of the upgrade of upgradedKernel, whose
// backup is in backup.
func undoing(backup string) string {
	return "==> the upgrade to undo is the last one that built a kernel, from " + kernelRelease + " to " +
		newRelease + ": its backup is in " + backup + "\n"
}

// upgradedKernel upgrades the running kernel to newRelease with emergup
// kernel --yes, from the system of readyToUpgrade, and leaves it as the
// revert finds it once the new kernel did not boot: the old one running,
// and the module of emergup-test/kernel-module rebuilt for the new one,
// so that Portage owns the new kernel's. It returns the directory of the
// upgrade's backup.
func (c *container) upgradedKernel() string {
	c.t.Helper()

	c.readyToUpgrade()

	got := c.emergup(commandKernel, "--yes")
	require.Equal(c.t, 0, got.code, "the upgrade's exit status, with the output:\n%s%s", got.stdout, got.stderr)

	return c.upgradeBackup()
}

// readyToUpgrade sets up a system whose running kernel, with its image in
// /boot and the module of emergup-test/kernel-module built for it, has
// newer sources to upgrade to.
func (c *container) readyToUpgrade() {
	c.t.Helper()

	c.runKernel(kernelRelease, kernelTree)
	c.dropIns("kernel-alone")
	c.withRunningConfig()
	c.installText("the kernel "+kernelRelease+"\n", "/boot/vmlinuz-"+kernelRelease)
	c.installText("a memory test\n", listedOnly)
	c.root("make", "--directory="+kernelTree)
	c.root("eselect", "kernel", "set", "linux-"+kernelRelease)
	c.publishTree("snapshot-module")
	c.withNewerSources()
	c.root("emerge", "--quiet", "emergup-test/kernel-module")
}

// KRN-14: emergup kernel revert, from the old kernel, undoes the last
// upgrade, as root where it must, with the hooks of [kernel.revert.hooks]
// alone: select makes the running kernel's tree eselect kernel's again;
// modules rebuilds the external modules for it, so that Portage owns the
// running kernel's again; uninstall removes the modules and the files of
// the kernel undone, once asked, and lists what was added without its
// release, which stays; bootloader makes GRUB's configuration again, which
// names the running kernel and not the one undone. The listings and
// GRUB's configuration reach neither the terminal nor the log. The sources
// of the kernel undone stay installed and in the world set.
func TestKRN14_TheRevertUndoesTheLastUpgrade(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	backup := ctr.upgradedKernel()
	ctr.installHook()
	ctr.dropIns("kernel-revert-hooks")
	ctr.installText("a microcode update\n", "/boot/intel-uc.img")

	got := ctr.emergup(commandKernel, commandRevert, "--yes")
	require.Equal(t, 0, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
	assertInOrder(t, got.stdout, undoing(backup), hookLine("backup", "before the run"),
		"==> [1/4] select: make the running kernel's tree eselect kernel's again\n",
		"==> eselect kernel names the running kernel's tree again, linux-"+kernelRelease+"\n",
		"==> [2/4] modules: rebuild the external modules for the running kernel\n",
		"==> the external modules of 1 package are built for "+kernelRelease+": emergup-test/kernel-module\n",
		"==> [3/4] uninstall: remove the kernel undone\n", hookLine("removing", "before uninstall"),
		"==> what is installed of the kernel undone, "+newRelease+", to remove as root:\n"+
			"    /lib/modules/"+newRelease+"\n    /boot/System.map-"+newRelease+"\n    /boot/vmlinuz-"+newRelease+"\n",
		"==> added under /boot since the install, without "+newRelease+" in their names, left as they are:\n"+
			"    /boot/intel-uc.img\n",
		"==> Remove them? [Y/s/a/?] remove them (--yes)\n", "==> the kernel undone, "+newRelease+", is removed\n",
		"==> [4/4] bootloader: update the bootloader's configuration without the kernel undone\n",
		"==> the bootloader's configuration does not name the kernel undone, "+newRelease+", and names the running "+
			"kernel, "+kernelRelease+": "+grubConfig+"\n",
		"==> The run finished in ")

	log := ctr.runLog(tester, got.stdout)
	assertInOrder(t, log,
		"sudo find -H "+kernelBackups+" -mindepth 2 -maxdepth 2 -type f '(' -name upgrade.toml -o -name "+
			"files-before-install ')' -printf '%P\\n'\n",
		"sudo cat -- "+backup+"/upgrade.toml\n", "sudo eselect kernel set linux-"+kernelRelease+"\n",
		"sudo emerge --oneshot --usepkg=n @module-rebuild\n", "sudo cat -- "+backup+filesBeforeInstall+"\n",
		"sudo find /boot\n",
		"sudo rm --recursive --one-file-system -- /lib/modules/"+newRelease+" /boot/System.map-"+newRelease+
			" /boot/vmlinuz-"+newRelease+"\n",
		"sudo grub-mkconfig -o "+grubConfig+"\n",
		"sudo grep --recursive --files-with-matches --extended-regexp "+
			"'--regexp=(^|[^[:alnum:].])6\\.12\\.8-emergup($|[^[:alnum:]_+-])' -- "+grubConfig+"\n",
		"sudo grep --recursive --files-with-matches --extended-regexp "+
			"'--regexp=(^|[^[:alnum:].])6\\.12\\.5-emergup($|[^[:alnum:]_+-])' -- "+grubConfig+"\n")
	assert.NotContains(t, got.stdout+log, listedOnly, "the listings are neither shown nor logged")
	assert.NotContains(t, got.stdout+log, grubHash, "GRUB's configuration never through emergup")
	assert.Equal(t, []string{"backup before run", "removing before uninstall"}, places(ctr.hooksRan()),
		"the revert's hooks, not those of emergup kernel")

	ctr.assertUndone()
}

// assertUndone checks that the upgrade of upgradedKernel is undone: the
// running kernel's tree is eselect kernel's, Portage owns its module, the
// kernel undone is gone, from /boot, from its modules and from GRUB's
// configuration, which names the running kernel; what was added to /boot
// without its release stays, and so do its sources, in the world set.
func (c *container) assertUndone() {
	c.t.Helper()

	t := c.t

	assert.Equal(t, "linux-"+kernelRelease+"\n", c.exec(root, "", "readlink", "/usr/src/linux").stdout)
	assert.Equal(t, 0, c.exec(tester, "", "portageq", "owners", "/", "/lib/modules/"+kernelRelease+testModule).code,
		"Portage owns the running kernel's module again")

	for _, file := range []string{
		"/lib/modules/" + newRelease, "/boot/vmlinuz-" + newRelease, "/boot/System.map-" + newRelease,
	} {
		assert.False(t, c.exists(file), "%s is removed", file)
	}

	assert.True(t, c.exists("/boot/intel-uc.img"), "what was added without the release stays")

	grub := c.exec(root, "", "cat", grubConfig).stdout
	assert.NotContains(t, grub, newRelease)
	assert.Contains(t, grub, "linux /vmlinuz-"+kernelRelease+"\n")
	assert.True(t, c.installedSources("6.12.8"), "the sources undone stay installed")
	assert.Contains(t, sortedLines(c.world()), sourcesSlot+"6.12.8", "and in the world set")
}

// KRN-14: undoing a release installed again, as by a second attempt, the
// revert removes the files of the release that were there before the
// install too: the earlier build, and the .old copy make install kept of
// it, so that GRUB's menu names neither.
func TestKRN14_TheRevertRemovesTheEarlierBuildOfTheReleaseUndone(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	ctr.withEarlierBuild()
	ctr.upgradedKernel()
	ctr.installText("a microcode update\n", "/boot/intel-uc.img")

	got := ctr.emergup(commandKernel, commandRevert, "--yes")
	require.Equal(t, 0, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
	assert.Contains(t, got.stdout, "==> what is installed of the kernel undone, "+newRelease+", to remove as root:\n"+
		"    /lib/modules/"+newRelease+"\n    /boot/System.map-"+newRelease+"\n    /boot/System.map-"+newRelease+
		".old\n    /boot/vmlinuz-"+newRelease+"\n    /boot/vmlinuz-"+newRelease+".old\n==> added under /boot")

	ctr.assertUndone()

	for _, file := range []string{"/boot/vmlinuz-" + newRelease + ".old", "/boot/System.map-" + newRelease + ".old"} {
		assert.False(t, ctr.exists(file), "%s is removed", file)
	}
}

// KRN-14: the upgrade to undo is the last one that built a kernel: one
// stopped before the build, here at the question of configure, is passed
// over; and it is refused from the kernel the upgrade installed.
func TestKRN14_TheUpgradeToUndoIsTheLastThatBuiltAKernel(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	backup := ctr.upgradedKernel()

	// Enter at select and backup; the input ends at the question of
	// configure.
	stopped := ctr.emergupInput("\n\n", commandKernel)
	require.Equal(t, 130, stopped.code, "the exit status, with the output:\n%s%s", stopped.stdout, stopped.stderr)
	require.Contains(t, stopped.stdout, "==> backup succeeded")

	ctr.installText(newRelease+"\n", releaseFile)

	refused := ctr.emergup(commandKernel, commandRevert, "--yes")
	assert.Equal(t, 1, refused.code, "the exit status, with the output:\n%s%s", refused.stdout, refused.stderr)
	assert.True(t, strings.HasPrefix(refused.stdout, "==> the running kernel, "+newRelease+", is the one the "+
		"upgrade to undo installed: boot another, such as "+kernelRelease+", the one it started from, and run "+
		"emergup kernel revert again\n"), refused.stdout)
	assert.True(t, ctr.exists("/boot/vmlinuz-"+newRelease), "nothing undone")

	ctr.installText(kernelRelease+"\n", releaseFile)

	got := ctr.emergup(commandKernel, commandRevert, "--yes")
	require.Equal(t, 0, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
	assert.True(t, strings.HasPrefix(got.stdout, undoing(backup)), got.stdout)
}

// KRN-14: kept at the question of uninstall, the kernel undone stays;
// then GRUB's configuration, made again, still names it, and bootloader
// fails saying so.
func TestKRN14_AKernelKeptIsStillInTheBootloadersConfiguration(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	ctr.upgradedKernel()

	// Enter at select and modules; s at the question of uninstall; Enter
	// at bootloader, which fails; s passes it over.
	got := ctr.emergupInput("\n\ns\n"+"\ns\n", commandKernel, commandRevert)
	require.Equal(t, 1, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
	assertInOrder(t, got.stdout, "==> Remove them? [Y/s/a/?] keep them\n",
		"==> [4/4] bootloader: update the bootloader's configuration without the kernel undone\n",
		"==> bootloader failed after ", ": the bootloader's configuration still names the kernel undone, "+
			newRelease+": "+grubConfig+"\n", "==> The run failed after ")
	assert.NotContains(t, ctr.runLog(tester, got.stdout), "sudo rm ", "nothing removed")
	assert.True(t, ctr.exists("/boot/vmlinuz-"+newRelease), "the kernel undone stays")
	assert.Contains(t, ctr.exec(root, "", "cat", grubConfig).stdout, "linux /vmlinuz-"+newRelease+"\n")
}

// KRN-14, KRN-13: --pretend reads no record, and elevates nothing, so that
// it runs without sudo: it says that it would read the records, and what
// each step would do.
func TestKRN14_APretendElevatesNothing(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	ctr.runKernel(kernelRelease, kernelTree)
	ctr.dropIns("kernel-alone")
	ctr.root("mkdir", "--parents", "--mode=0700", kernelBackups)
	withoutSudo(ctr)

	got := ctr.emergup(commandKernel, commandRevert, "--pretend")
	require.Equal(t, 0, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
	assertInOrder(t, got.stdout,
		"==> would read, as root, the records of the backups in "+kernelBackups+", to undo the last upgrade "+
			"that built a kernel\n",
		"==> [1/4] select: make the running kernel's tree eselect kernel's again\n",
		"    would run, as root: eselect kernel set linux-"+kernelRelease+"\n",
		"==> [2/4] modules: rebuild the external modules for the running kernel\n",
		"==> [3/4] uninstall: remove the kernel undone\n",
		"==> [4/4] bootloader: update the bootloader's configuration without the kernel undone\n",
		"    would run, as root: grub-mkconfig -o "+grubConfig+"\n",
		"    then would check, as root, that none of "+grubConfig+" names the kernel undone, and that one of "+
			"them names the running kernel, "+kernelRelease+"\n")
}

// KRN-14: without an upgrade to undo, the revert says so and ends with
// status 1, before any hook, --pretend too; the backups are listed as
// root when their directory is there.
func TestKRN14_WithoutAnUpgradeThereIsNothingToUndo(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	ctr.runKernel(kernelRelease, kernelTree)
	ctr.installHook()
	ctr.dropIns("kernel-alone")
	ctr.dropIns("kernel-revert-hooks")

	for _, option := range askingNothing() {
		got := ctr.emergup(commandKernel, commandRevert, option)
		assert.Equal(t, 1, got.code, "%s: the exit status, with the output:\n%s%s", option, got.stdout, got.stderr)
		assert.True(t, strings.HasPrefix(got.stdout, "==> there is nothing to undo: there is no "+kernelBackups+"\n"),
			"%s:\n%s", option, got.stdout)
	}

	ctr.root("mkdir", "--parents", "--mode=0700", kernelBackups)

	got := ctr.emergup(commandKernel, commandRevert, "--yes")
	assert.Equal(t, 1, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
	assert.True(t, strings.HasPrefix(got.stdout, "==> there is nothing to undo: no backup in "+kernelBackups+
		" has the record of an upgrade that built a kernel\n"), got.stdout)
	assert.Empty(t, ctr.hooksRan(), "no hook")
}
