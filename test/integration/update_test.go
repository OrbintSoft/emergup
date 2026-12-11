// SPDX-License-Identifier: GPL-3.0-or-later

//go:build integration

package integration_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// withHeld installs emergup-test/held 1.0, adds it to the target set and
// excludes it from the update, then brings version 1.1 of it and of
// emergup-test/upgrade.
func withHeld(ctr *container) {
	ctr.t.Helper()

	ctr.publishTree("snapshot-held")
	ctr.syncRepository()
	ctr.root("emerge", "--quiet", "emergup-test/held")
	ctr.install("testdata/set-with-held/emergup-test", "/etc/portage/sets/emergup-test")

	ctr.dropIns("update-only")
	ctr.dropIns("exclude-held")
	ctr.publishTree("snapshot-updates")
	ctr.syncRepository()
}

// UPD-10: before the update, emergup shows what emerge would do
// (`--pretend`) and asks for confirmation itself; with `--yes` it goes
// ahead without asking.
func TestUPD10_TheUpdateShowsWhatItWouldDoAndAsks(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	ctr.dropIns("update-only")
	ctr.publishTree("snapshot-updates")
	ctr.syncRepository()

	skipped := ctr.emergupRun("s\n")
	assert.Contains(t, skipped, "[ebuild     U  ] emergup-test/upgrade-1.1::emergup-test [1.0::emergup-test]")
	assert.Contains(t, skipped, "==> Update these packages? [Y/s/a/?] skip the update\n")
	assert.Equal(t, "1.0", ctr.version("upgrade"), "the update is skipped")

	updated := ctr.emergupRun("", "--yes")
	assert.Contains(t, updated, "==> Update these packages? [Y/s/a/?] update them (--yes)\n")
	assert.Equal(t, "1.1", ctr.version("upgrade"), "the package is updated")
}

// EXC-1: packages listed in the configuration are excluded from the
// update.
func TestEXC1_AnExcludedPackageIsNotUpdated(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	withHeld(ctr)

	stdout := ctr.emergupRun("", "--yes")
	assert.Contains(t, stdout, "emergup-test/upgrade-1.1::emergup-test")
	assert.NotContains(t, stdout, "emergup-test/held-1.1::emergup-test")
	assert.Equal(t, "1.1", ctr.version("upgrade"), "the other package is updated")
	assert.Equal(t, "1.0", ctr.version("held"), "the excluded package is not")
}

// EXC-2: excluded packages that have an update available are listed at the
// end of the run, once the update has updated or had nothing to update.
func TestEXC2_TheExcludedPackagesWithAnUpdateAreListed(t *testing.T) {
	t.Parallel()

	const held = "\n==> 1 excluded package has an update:\n    emergup-test/held-1.1\n"

	ctr := start(t)
	withHeld(ctr)

	updated := ctr.emergupRun("", "--yes")
	assert.Contains(t, updated, held, "after an update")

	unchanged := ctr.emergupRun("", "--yes")
	assert.Contains(t, unchanged, "==> update skipped: nothing to update\n")
	assert.Contains(t, unchanged, held, "with nothing to update")
	assert.NotContains(t, unchanged, "emergup kernel builds", "no package of the running kernel's sources")
}

// EXC-2: an excluded package that emerge cannot check, as it is no longer
// in the tree, is named as not checked, and the others are checked all
// the same.
func TestEXC2_AnExcludedPackageEmergeCannotCheckDoesNotHideTheOthers(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	withHeld(ctr)
	ctr.dropIns("exclude-gone")

	got := ctr.emergup("run", "--yes")
	assert.Equal(t, 0, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
	assertInOrder(t, got.stdout, "==> update succeeded in ",
		"\n==> excluded packages that emerge could not check for an update:\n    emergup-test/gone\n"+
			"==> 1 excluded package has an update:\n    emergup-test/held-1.1\n")
	assert.NotContains(t, got.stdout, "could not check the excluded packages")
	assert.Contains(t, got.stderr, `there are no ebuilds to satisfy "emergup-test/gone"`, "emerge says why")
}

// KRN-15, EXC-2: when the excluded packages with an update have a newer
// version of the running kernel's sources, the end of the run says that
// emergup kernel builds it, after the list, and nothing is installed.
func TestKRN15_ANewerVersionOfTheRunningKernelsSourcesIsForEmergupKernel(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	ctr.runKernel(kernelRelease, kernelTree)
	ctr.dropIns("update-only")
	ctr.dropIns("exclude-kernel")
	ctr.withNewerSources()

	stdout := ctr.emergupRun("", "--yes")
	assert.Contains(t, stdout, "\n==> 1 excluded package has an update:\n    emergup-test/kernel-sources-6.12.8\n"+
		"==> emergup-test/kernel-sources-6.12.8 is a newer version of the running kernel's sources: "+
		"emergup kernel builds it\n")
	assert.False(t, ctr.installedSources("6.12.8"), "the sources are not installed")
}
