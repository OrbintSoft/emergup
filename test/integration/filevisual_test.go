// SPDX-License-Identifier: GPL-3.0-or-later

//go:build integration

package integration_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// What the emergup mode asks about the file of emergup-test/settings with
// the graphical tools, and the version 1.1 of the file.
const (
	graphicalDisplay = "DISPLAY=:0"
	visualRecord     = "/tmp/emergup-test-visual"
	newSettings      = settingsHeader + "release = 1.1\n\ncolour = blue\n\nsize = medium"
)

// withGraphicalTools installs the graphical tool of the tests, and the
// drop-in that sets it as both graphical commands.
func withGraphicalTools(ctr *container) {
	ctr.t.Helper()

	ctr.install("testdata/visual-script/emergup-test-visual.sh", "/usr/local/bin/emergup-test-visual")
	ctr.root("chmod", "0755", "/usr/local/bin/emergup-test-visual")
	ctr.dropIns("visual-tools")
}

// ETC-5: in a graphical session, the graphical tools are offered beside the
// terminal ones: `w` shows the differences and `g` merges, as the invoking
// user, even a merge without conflicts, whose result is then shown and
// confirmed.
func TestETC5_TheGraphicalToolsAreOfferedInAGraphicalSession(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	withPendingSettings(ctr, settingsArchived, "colour.conf")
	withGraphicalTools(ctr)

	got := ctr.emergupInputWith([]string{graphicalDisplay}, "w\ng\ny\n", "run")
	require.Equal(t, 0, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
	assert.Contains(t, got.stdout, settingsQuestion+"[M/g/v/w/k/t/p/a/?] view them in the graphical tool\n")
	assert.Contains(t, got.stdout, settingsQuestion+"[M/g/v/w/k/t/p/a/?] merge them in the graphical tool\n")
	assert.Contains(t, got.stdout, settingsInstall+"install it\n")
	assert.Equal(t, newSettings, rootOutput(ctr, "cat", settingsFile), "what the graphical merge wrote")

	ran := rootOutput(ctr, "cat", visualRecord)
	assert.Contains(t, ran, "user=tester display=:0 diff "+settingsFile+" "+settingsPending+"\n")
	assert.Contains(t, ran, "user=tester display=:0 merge /home/tester/.local/state/emergup/runs/")
	assert.Contains(t, ran, "/config-files/merged"+settingsFile+" "+settingsPending)
}

// ETC-5: without a graphical session the graphical tools are not offered.
func TestETC5_NoGraphicalToolWithoutAGraphicalSession(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	withPendingSettings(ctr, settingsArchived, "colour.conf")
	withGraphicalTools(ctr)

	postponed := ctr.emergupRun("p\n")
	assert.Contains(t, postponed, settingsQuestion+"[M/v/k/t/p/a/?] postpone it\n")
	assert.False(t, ctr.exists(visualRecord), "no graphical tool ran")
}

// ETC-5: for a file only root can read the graphical tools are not offered,
// and emergup says why.
func TestETC5_AFileOnlyRootCanReadHasNoGraphicalTool(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	withPendingSettings(ctr, settingsArchived, "colour.conf")
	withGraphicalTools(ctr)
	ctr.root("chmod", "0600", settingsFile, settingsPending)

	got := ctr.emergupInputWith([]string{graphicalDisplay}, "p\n", "run")
	require.Equal(t, 0, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
	assert.Contains(t, got.stdout, "==> only root can read "+settingsFile+
		" or its update: the graphical tools are not offered for it\n"+settingsQuestion+"[M/v/k/t/p/a/?] postpone it\n")
}
