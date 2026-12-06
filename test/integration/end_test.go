// SPDX-License-Identifier: GPL-3.0-or-later

//go:build integration

package integration_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// rebootInto is what the summary of an upgrade that installed the new
// kernel says first.
const rebootInto = "==> reboot to boot the new kernel, " + newRelease + ": emergup never reboots\n" +
	"    if it does not boot, boot the old one, " + kernelRelease + ", and run emergup kernel revert\n"

// KRN-11: once the new kernel is installed and no step failed after, the
// summary at the end of the run, and the log, say to reboot into the new
// kernel and how to go back, that the running kernel's external modules,
// rebuilt for the new one, stay without a package, as they do, and the
// entry GRUB's menu has for the new kernel.
func TestKRN11_TheEndSaysToRebootAndHowToGoBack(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	ctr.readyToUpgrade()

	got := ctr.emergup(commandKernel, "--yes")
	require.Equal(t, 0, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)

	end := rebootInto + "    the external modules of " + kernelRelease + ", of emergup-test/kernel-module, stay in " +
		"/lib/modules/" + kernelRelease + " without a package: the revert makes them Portage's again\n" +
		"    the kernels' entries of GRUB's menu changed since the install: added \"Gentoo GNU/Linux, with Linux " +
		newRelease + "\"\n"
	assertInOrder(t, got.stdout, "==> Summary\n", end+"==> The run finished in ")
	assert.Contains(t, ctr.runLog(tester, got.stdout), end)
	assert.Equal(t, 1, ctr.exec(tester, "", "portageq", "owners", "/", "/lib/modules/"+kernelRelease+testModule).code,
		"no package owns the running kernel's module")
}

// KRN-11: a bootloader step skipped at its question is said at the end:
// the bootloader's configuration, which does not name the new kernel, was
// not checked for it.
func TestKRN11_TheEndSaysThatABootloaderSkippedCheckedNothing(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	ctr.runKernel(kernelRelease, kernelTree)
	ctr.dropIns("kernel-alone")
	ctr.withNewerSources()
	ctr.root("emerge", "--quiet", "--oneshot", "=emergup-test/kernel-sources-6.12.8")
	ctr.withRunningConfig()

	// Enter at select, backup, configure, build, modules, install and
	// initramfs; s at bootloader; Enter at clean.
	got := ctr.emergupInput(strings.Repeat("\n", 7)+skipStep+"\n", commandKernel)
	require.Equal(t, 0, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
	assertInOrder(t, got.stdout, "==> bootloader skipped", "==> Summary\n", rebootInto+
		"    bootloader was skipped: the bootloader's configuration was not checked for the new kernel\n"+
		"==> The run finished in ")
	assert.NotContains(t, ctr.exec(root, "", "cat", grubConfig).stdout, newRelease)
}
