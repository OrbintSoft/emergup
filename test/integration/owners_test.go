// SPDX-License-Identifier: GPL-3.0-or-later

//go:build integration

package integration_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The rows of select's list of the trees of a run with the kernel sources
// 6.12.8 installed beside the running kernel's, and what a line before
// portageq owners ends with.
const (
	runningTreeRow = "    linux-6.12.5-emergup  6.12.5  emergup-test/kernel-sources-6.12.5, running\n"
	newestTreeRow  = "    linux-6.12.8-emergup  6.12.8  emergup-test/kernel-sources-6.12.8, newer\n"
	slowly         = ": portageq owners takes a while; qfile, of app-portage/portage-utils, is faster\n"
)

// listedTrees starts a container whose running kernel has the newer
// sources 6.12.8 installed beside its own, takes qfile away unless
// withQfile, then lists the trees at select's question and stops the run
// there; it returns what emergup showed.
func listedTrees(t *testing.T, withQfile bool) string {
	t.Helper()

	ctr := start(t)
	ctr.runKernel(kernelRelease, kernelTree)
	ctr.dropIns("kernel-alone")
	ctr.withNewerSources()
	ctr.root("emerge", "--quiet", "--oneshot", "=emergup-test/kernel-sources-6.12.8")
	ctr.withRunningConfig()

	if !withQfile {
		// The image merges /usr/sbin into /usr/bin: one file for both.
		ctr.root("rm", "/usr/bin/qfile")
		require.False(t, ctr.exists("/usr/sbin/qfile"), "qfile is gone")
	}

	got := ctr.emergupInput("l\na\n", commandKernel)
	require.Equal(t, 130, got.code, "the run stopped at the question, with the output:\n%s%s", got.stdout, got.stderr)

	return got.stdout
}

// KRN-16: the packages that own the running kernel's tree and the installed
// trees are found with qfile, which says nothing before it, as fast as it
// is.
func TestKRN16_TheOwnersOfTheTreesAreFoundWithQfile(t *testing.T) {
	t.Parallel()

	got := listedTrees(t, true)
	assertInOrder(t, got, "==> 1 installed tree is newer than the running kernel, 6.12.5-emergup\n",
		runningTreeRow, newestTreeRow)
	assert.NotContains(t, got, "portageq owners")
}

// KRN-16: without qfile, portageq owners finds them, a line before each
// query saying what it looks for, and that qfile is faster.
func TestKRN16_WithoutQfilePortageqOwnersFindsThemSayingSoFirst(t *testing.T) {
	t.Parallel()

	got := listedTrees(t, false)
	assertInOrder(t, got,
		"==> looking for the package of the running kernel's tree, "+kernelTree+slowly,
		"==> looking for the packages of the kernel trees"+slowly,
		"==> 1 installed tree is newer than the running kernel, 6.12.5-emergup\n", runningTreeRow, newestTreeRow)
}
