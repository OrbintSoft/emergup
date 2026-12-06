// SPDX-License-Identifier: GPL-3.0-or-later

//go:build integration

package integration_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The module that no package installed of the running kernel of the tests,
// as a vendor's installer puts it, and what the run says of it.
const (
	vendorModule = "/kernel/drivers/video/emergup-vendor.ko"
	vendorBuilt  = "==> the modules that no package installed are built for " + newRelease + ": emergup-vendor\n"
	vendorAtEnd  = "the modules that no package installed, emergup-vendor, are built for the new kernel too"
)

// withUnpackagedModule installs the running kernel's own modules, with
// make modules_install in its tree, then a module that no package
// installed, as a vendor's installer does.
func (c *container) withUnpackagedModule() {
	c.t.Helper()

	c.root("make", "--directory="+kernelTree, "modules_install")
	c.root("mkdir", "-p", "/lib/modules/"+kernelRelease+"/kernel/drivers/video")
	c.installText("the vendor's module of "+kernelRelease+"\n", "/lib/modules/"+kernelRelease+vendorModule)
}

// withStandIn installs the stand-in script of testdata/unpackaged-modules
// as target, for root to run.
func (c *container) withStandIn(script, target string) {
	c.t.Helper()

	c.install("testdata/unpackaged-modules/"+script, target)
	c.root("chmod", "0755", target)
}

// KRN-17: modules rebuilds the running kernel's modules that no package
// installed with unpackaged-rebuild-command, as root, the new release in
// place of {release}, after make modules_install, then checks that the new
// kernel has a module of the same name; the kernel's own module, which
// modules.order lists, is not one of them. The end of the run names it.
func TestKRN17_ModulesRebuildsTheModulesNoPackageInstalledWithItsCommand(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	ctr.runKernel(kernelRelease, kernelTree)
	ctr.dropIns("kernel-alone")
	ctr.dropIns("kernel-unpackaged-command")
	ctr.withRunningConfig()
	ctr.withNewerSources()
	ctr.withUnpackagedModule()
	ctr.withStandIn("vendor-installer.sh", "/usr/local/bin/emergup-test-vendor-installer")

	got := ctr.emergup(commandKernel, "--yes")
	require.Equal(t, 0, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
	assert.NotContains(t, got.stdout, "nothing would rebuild them", "the command rebuilds them")
	assertInOrder(t, got.stdout, "==> [6/10] modules: install the new kernel's modules\n",
		vendorBuilt, "==> modules succeeded", vendorAtEnd)
	assertInOrder(t, ctr.runLog(tester, got.stdout), "sudo make modules_install\n",
		"sudo /usr/local/bin/emergup-test-vendor-installer --kernel-name="+newRelease+"\n")

	assert.Equal(t, "the vendor's module of "+newRelease+"\n",
		ctr.exec(root, "", "cat", "/lib/modules/"+newRelease+vendorModule).stdout)
	assert.Equal(t, "the vendor's module of "+kernelRelease+"\n",
		ctr.exec(root, "", "cat", "/lib/modules/"+kernelRelease+vendorModule).stdout, "the running kernel's left")
}

// KRN-17: without unpackaged-rebuild-command, DKMS rebuilds them when it is
// installed, found in /usr/local/sbin, which the invoking user's PATH does
// not have.
func TestKRN17_DKMSRebuildsTheModulesNoPackageInstalledWhenItIsInstalled(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	ctr.runKernel(kernelRelease, kernelTree)
	ctr.dropIns("kernel-alone")
	ctr.withRunningConfig()
	ctr.withNewerSources()
	ctr.withUnpackagedModule()
	ctr.withStandIn("dkms.sh", "/usr/local/sbin/dkms")

	got := ctr.emergup(commandKernel, "--yes")
	require.Equal(t, 0, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
	assertInOrder(t, got.stdout,
		"==> DKMS is installed: dkms rebuilds for "+newRelease+" the modules that no package installed: "+
			"emergup-vendor\n", vendorBuilt, "==> modules succeeded")
	assert.Contains(t, ctr.runLog(tester, got.stdout), "sudo dkms autoinstall -k "+newRelease+"\n")
	assert.Equal(t, "the module DKMS built for "+newRelease+"\n",
		ctr.exec(root, "", "cat", "/lib/modules/"+newRelease+"/updates/dkms/emergup-vendor.ko").stdout)
}

// KRN-17: when nothing would rebuild them, the start says so, before any
// step, with --pretend too, and the run goes on; then modules fails naming
// them and saying how to rebuild them, before the new kernel is installed.
func TestKRN17_TheStartSaysThatNothingWouldRebuildThemAndModulesFails(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	ctr.runKernel(kernelRelease, kernelTree)
	ctr.dropIns("kernel-alone")
	ctr.withRunningConfig()
	ctr.withNewerSources()
	ctr.withUnpackagedModule()

	said := "==> the running kernel has modules that no package installed, emergup-vendor, and nothing would " +
		"rebuild them for the new kernel: set unpackaged-rebuild-command, in [kernel.steps.modules], or the " +
		"modules step fails without them\n"

	pretended := ctr.emergup(commandKernel, "--pretend")
	require.Equal(t, 0, pretended.code, "the exit status, with the output:\n%s%s", pretended.stdout, pretended.stderr)
	assertInOrder(t, pretended.stdout, said, "==> [1/10] sources",
		"then would check that the new kernel has a module of the same name for each of the modules that no "+
			"package installed, emergup-vendor: nothing would rebuild them")

	got := ctr.emergup(commandKernel, "--yes")
	require.Equal(t, 1, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
	assertInOrder(t, got.stdout, said, "==> [1/10] sources",
		"==> the modules that no package installed have none of the same name for "+newRelease+":\n"+
			"    /lib/modules/"+kernelRelease+vendorModule+"\n"+
			"==> rebuild them for "+newRelease+" with what installed them, then run the step again, "+
			"or go on without them\n",
		"==> modules failed after ", ": "+newRelease+" has no module for emergup-vendor, which no package installed\n",
		"    install     not run")
	assert.False(t, ctr.exists("/boot/vmlinuz-"+newRelease), "the new kernel not installed")
}
