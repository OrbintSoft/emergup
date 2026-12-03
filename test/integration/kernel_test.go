// SPDX-License-Identifier: GPL-3.0-or-later

//go:build integration

package integration_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The running kernel of the kernel tests, built from the sources of
// emergup-test/kernel-sources-6.12.5, which the image installs.
const (
	kernelRelease = "6.12.5-emergup"
	kernelTree    = "/usr/src/linux-6.12.5-emergup"
)

// The kernel command, and the file in which the uname of the tests finds
// the release of the running kernel.
const (
	commandKernel = "kernel"
	releaseFile   = "/etc/emergup-test-release"
)

// runKernel makes release the running kernel, built from the tree at tree:
// uname -r says release, and the modules of release link to the tree, as
// make modules_install links them.
func (c *container) runKernel(release, tree string) {
	c.t.Helper()

	const uname = "/usr/local/bin/uname"

	c.install("testdata/uname-script/uname.sh", uname)
	c.root("chmod", "0755", uname)

	written := filepath.Join(c.t.TempDir(), "release")
	require.NoError(c.t, os.WriteFile(written, []byte(release+"\n"), 0o600))
	c.install(written, releaseFile)

	c.root("mkdir", "-p", "/lib/modules/"+release)
	c.root("ln", "-s", tree, "/lib/modules/"+release+"/build")
}

// withNewerSources publishes the kernel sources 6.12.7 and 6.12.8, newer
// than the running kernel's, and syncs them.
func (c *container) withNewerSources() {
	c.t.Helper()

	c.publishTree("snapshot-kernel")
	c.syncRepository()
}

// world returns the world set of the container.
func (c *container) world() string {
	c.t.Helper()

	got := c.exec(root, "", "cat", "/var/lib/portage/world")
	require.Equal(c.t, 0, got.code, "the world set cannot be read: %s", got.stderr)

	return got.stdout
}

// KRN-1: `emergup kernel` runs its own hooks, those of [kernel.hooks], as
// those of a run work, and not the hooks of `emergup run`; --pretend shows
// them, runs none and elevates nothing (KRN-13).
func TestKRN1_TheKernelRunsItsOwnHooks(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	ctr.runKernel(kernelRelease, kernelTree)
	ctr.installHook()
	ctr.dropIns("kernel-alone")
	ctr.dropIns("kernel-hooks")

	pretend := ctr.emergup(commandKernel, "--pretend")
	assert.Equal(t, 0, pretend.code, "the exit status, with the output:\n%s%s", pretend.stdout, pretend.stderr)
	assertInOrder(t, pretend.stdout,
		"    "+hookLine("backup", "before the run"), "==> [1/2] sources: update the kernel sources\n",
		"    emerge --verbose --update --oneshot --pretend --color=n emergup-test/kernel-sources\n",
		"==> [2/2] select: choose the tree to build\n",
		"    no installed tree is newer than the running kernel, 6.12.5-emergup: the run would end here\n",
		"    "+hookLine("chosen", "after select"), "    "+hookLine("notify", "after the run"))
	assert.NotContains(t, pretend.stdout, "hook check", "the hooks of a run are not the kernel's")
	assert.Empty(t, ctr.hooksRan(), "a pretend runs no hook")

	got := ctr.emergup(commandKernel, "--yes")
	require.Equal(t, 0, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
	assert.Equal(t, []string{"backup before run", "chosen after select", "notify after run"}, places(ctr.hooksRan()),
		"the kernel's hooks, as the invoking user, not those of a run")
	assert.NotContains(t, got.stdout, "hook check")
}

// KRN-1: a distribution kernel, a package that inherits kernel-install, is
// not for `emergup kernel`: it says so and ends with status 1, before any
// hook or step, --pretend too.
func TestKRN1_ADistributionKernelIsRefused(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	ctr.installHook()
	ctr.dropIns("kernel-hooks")
	ctr.publishTree("snapshot-dist-kernel")
	ctr.syncRepository()
	ctr.root("emerge", "--quiet", "emergup-test/dist-kernel")
	ctr.runKernel("6.12.5-dist", "/usr/src/linux-6.12.5-dist")

	for _, option := range []string{"--yes", "--pretend"} {
		got := ctr.emergup(commandKernel, option)
		assert.Equal(t, 1, got.code, "%s: the exit status, with the output:\n%s%s", option, got.stdout, got.stderr)
		assert.True(t, strings.HasPrefix(got.stdout, "==> the running kernel, 6.12.5-dist, comes from "+
			"emergup-test/dist-kernel-6.12.5, a distribution kernel, which emergup run updates with the other "+
			"packages: emergup kernel upgrades a kernel built from sources\n"), "%s:\n%s", option, got.stdout)
		assert.NotContains(t, got.stdout, "sources:", "%s: no step", option)
	}

	assert.Empty(t, ctr.hooksRan(), "no hook")
}

// KRN-2: sources updates the package of the running kernel's sources,
// which emergup finds from its tree, to its newest version, and the
// packages of the configuration, after a pretend and its question, and
// keeps them out of the world set.
func TestKRN2_SourcesUpdatesTheRunningKernelsPackage(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	ctr.runKernel(kernelRelease, kernelTree)
	ctr.dropIns("kernel-with-upgrade")
	ctr.publishTree("snapshot-updates")
	ctr.withNewerSources()

	world := ctr.world()

	got := ctr.emergupInput("\na\n", commandKernel)
	assert.Equal(t, 130, got.code, "aborted at select, with the output:\n%s%s", got.stdout, got.stderr)
	assertInOrder(t, got.stdout,
		"==> [1/2] sources: update the kernel sources\n",
		"emergup-test/kernel-sources-6.12.8", "==> Update these packages? [Y/s/a/?] update them\n",
		"==> [2/2] select: choose the tree to build\n",
		"==> 1 installed tree is newer than the running kernel, 6.12.5-emergup\n")
	assert.Contains(t, ctr.runLog(tester, got.stdout), " emerge --verbose --update --oneshot --pretend --color=n "+
		"emergup-test/kernel-sources emergup-test/upgrade\n", "the package of the running kernel, then the others")

	assert.True(t, ctr.exists("/usr/src/linux-6.12.8-emergup"), "the newest sources are installed")
	assert.False(t, ctr.exists("/usr/src/linux-6.12.7-emergup"), "only the newest")
	assert.Equal(t, "1.1", ctr.version("upgrade"), "the package of the configuration is updated too")
	assert.Equal(t, world, ctr.world(), "the world set is left as it was")
}

// KRN-3: select offers the newest of the installed trees newer than the
// running kernel, lists the installed trees, offers the other newer ones,
// and makes the chosen one the tree of eselect kernel, elevated.
func TestKRN3_SelectMakesTheChosenTreeTheKernels(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	ctr.runKernel(kernelRelease, kernelTree)
	ctr.dropIns("kernel-alone")
	ctr.withNewerSources()
	ctr.root("emerge", "--quiet", "--oneshot",
		"=emergup-test/kernel-sources-6.12.7", "=emergup-test/kernel-sources-6.12.8")

	got := ctr.emergupInput("l\no\n2\n", commandKernel)
	require.Equal(t, 0, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
	assertInOrder(t, got.stdout,
		"==> 2 installed trees are newer than the running kernel, 6.12.5-emergup\n",
		"==> Select the newest, linux-6.12.8-emergup? [Y/o/l/a/?] list the installed trees\n",
		"    linux-6.12.5-emergup  6.12.5  emergup-test/kernel-sources-6.12.5, running\n",
		"    linux-6.12.7-emergup  6.12.7  emergup-test/kernel-sources-6.12.7, newer\n",
		"    linux-6.12.8-emergup  6.12.8  emergup-test/kernel-sources-6.12.8, newer\n",
		"==> Select the newest, linux-6.12.8-emergup? [Y/o/l/a/?] choose another newer tree\n",
		"    2  linux-6.12.7-emergup  6.12.7  emergup-test/kernel-sources-6.12.7\n",
		"==> Which newer tree to select? [1/2/b/?] linux-6.12.7-emergup\n")

	link := ctr.exec(root, "", "readlink", "/usr/src/linux")
	assert.Equal(t, "linux-6.12.7-emergup\n", link.stdout, "the tree of eselect kernel")
	assert.Contains(t, ctr.runLog(tester, got.stdout), "sudo eselect kernel set linux-6.12.7-emergup\n")
}

// KRN-3: with no installed tree newer than the running kernel, the run
// ends at select, saying so, and eselect kernel is left as it was.
func TestKRN3_WithoutANewerTreeTheRunEndsThere(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	ctr.runKernel(kernelRelease, kernelTree)
	ctr.dropIns("kernel-alone")

	got := ctr.emergup(commandKernel, "--yes")
	require.Equal(t, 0, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
	assert.Contains(t, got.stdout, "no installed tree is newer than the running kernel, 6.12.5-emergup")
	assert.False(t, ctr.exists("/usr/src/linux"), "no tree is selected")
}
