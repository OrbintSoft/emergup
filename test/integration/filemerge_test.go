// SPDX-License-Identifier: GPL-3.0-or-later

//go:build integration

package integration_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The configuration file of emergup-test/settings, its update, its bases,
// and what the emergup mode asks and writes about it.
const (
	settingsFile     = "/etc/emergup-test-settings.conf"
	settingsPending  = "/etc/._cfg0000_emergup-test-settings.conf"
	settingsArchived = "/var/lib/emergup/config-archive" + settingsFile
	settingsDist     = "/etc/config-archive" + settingsFile + ".dist"
	settingsQuestion = "==> What to do with the update of " + settingsFile + "? "
	settingsMerge    = settingsQuestion + "[M/v/k/t/p/a/?] merge them"
	settingsInstall  = "==> Install this merge in place of " + settingsFile + "? [Y/n/?] "
	settingsMerged   = "1 configuration file merged with its update:\n    " + settingsFile + "\n"
	settingsHeader   = "# SPDX-License-Identifier: GPL-3.0-or-later\n#\n# The settings of emergup-test/settings.\n\n"
	// The user's colour and the package's release and size: the merge of
	// edited-settings/colour.conf with version 1.1.
	mergedSettings = settingsHeader + "release = 1.1\n\ncolour = green\n\nsize = medium"
	// Version 1.0 of the file, the base.
	baseSettings = settingsHeader + "release = 1.0\n\ncolour = blue\n\nsize = small"
)

// withPendingSettings installs version 1.0 of emergup-test/settings, keeps
// its file as the base at base, replaces the file with edited, a file of
// testdata/edited-settings, and updates the package to version 1.1, which
// leaves its update pending; emergup then asks about it.
func withPendingSettings(ctr *container, base, edited string) {
	ctr.t.Helper()

	ctr.publishTree("snapshot-settings-1")
	ctr.syncRepository()
	ctr.root("emerge", "--quiet", "emergup-test/settings")
	ctr.root("install", "-D", "--mode=0600", settingsFile, base)
	ctr.install("testdata/edited-settings/"+edited, settingsFile)

	ctr.publishTree("snapshot-settings-2")
	ctr.syncRepository()
	ctr.root("emerge", "--quiet", "emergup-test/settings")
	require.True(ctr.t, ctr.exists(settingsPending), "the new configuration file is pending")

	ctr.dropIns("config-files-only")
	ctr.dropIns("config-files-emergup")
}

// ETC-4: a file the user changed merges with its update from the base in
// emergup's archive: the merge is shown, installed once confirmed with the
// owner and mode of the update, and kept in the run directory.
func TestETC4_AFileMergesFromTheBaseInTheArchive(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	withPendingSettings(ctr, settingsArchived, "colour.conf")

	merged := ctr.emergupRun("\n\n")
	assert.Contains(t, merged, "\n    "+settingsFile+"  1 update, merges without conflicts\n")
	assert.Contains(t, merged, settingsMerge+"\n")
	assert.Contains(t, merged, "\n-release = 1.0\n+release = 1.1\n", "the merge's differences from the file")
	assert.Contains(t, merged, settingsInstall+"install it\n")
	assert.Contains(t, merged, "==> merged "+settingsFile+" with its update; the old file is in /var/lib/emergup/")
	assert.Contains(t, merged, settingsMerged)

	assert.Equal(t, mergedSettings, rootOutput(ctr, "cat", settingsFile))
	assert.Equal(t, "root:root 644", rootOutput(ctr, "stat", "--format=%U:%G %a", settingsFile))
	assert.False(t, ctr.exists(settingsPending), "nothing is pending")
	assert.Contains(t, rootOutput(ctr, "cat", settingsArchived), "release = 1.1", "version 1.1 is the next base")

	kept := ctr.exec(tester, "", "find", "/home/tester/.local/state/emergup/runs", "-path",
		"*/config-files/merged"+settingsFile)
	assert.NotEmpty(t, kept.stdout, "the merge is kept with the run")
}

// ETC-4: without a base in emergup's archive, dispatch-conf's serves; under
// `--yes` a merge without conflicts is installed without a question.
func TestETC4_TheBaseOfDispatchConfServesUnderYes(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	withPendingSettings(ctr, settingsDist, "colour.conf")

	merged := ctr.emergupRun("", "--yes")
	assert.Contains(t, merged, settingsMerge+" (--yes)\n")
	assert.NotContains(t, merged, settingsInstall, "nobody to show it to")
	assert.Contains(t, merged, settingsMerged)
	assert.Equal(t, mergedSettings, rootOutput(ctr, "cat", settingsFile))
}

// ETC-4: changes that conflict are postponed under `--yes`, and merged by
// the merge command, run as the user, which gets the merge with its
// conflicts marked and a copy of the base.
func TestETC4_ConflictsAreMergedByTheMergeCommand(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	withPendingSettings(ctr, settingsArchived, "size.conf")
	ctr.install("testdata/merge-script/emergup-test-merge.sh", "/usr/local/bin/emergup-test-merge")
	ctr.root("chmod", "0755", "/usr/local/bin/emergup-test-merge")
	ctr.dropIns("merge-command")

	postponed := ctr.emergupRun("", "--yes")
	assert.Contains(t, postponed, "\n    "+settingsFile+"  1 update, 1 conflict\n")
	assert.Contains(t, postponed, settingsQuestion+"[P/v/k/t/m/a/?] postpone it (--yes)\n")
	assert.True(t, ctr.exists(settingsPending), "the update is still pending")

	merged := ctr.emergupRun("m\ny\n")
	assert.Contains(t, merged, settingsQuestion+"[P/v/k/t/m/a/?] merge them\n")
	assert.Contains(t, merged, settingsInstall+"install it\n")
	assert.Equal(t, baseSettings, rootOutput(ctr, "cat", settingsFile), "what the command wrote is installed")

	ran := rootOutput(ctr, "cat", "/tmp/emergup-test-merge")
	assert.Contains(t, ran, "user=tester ")
	assert.Contains(t, ran, "/config-files/merged"+settingsFile+" ")
	assert.Contains(t, ran, "/config-files/bases"+settingsFile+" ")
	assert.Contains(t, ran, "conflicts=1")
}

// ETC-4: a file only root can read is merged as root, in the run's
// directory of backups, and nothing of it goes to the user's run
// directory.
func TestETC4_AFileOnlyRootCanReadIsMergedAsRoot(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	withPendingSettings(ctr, settingsArchived, "colour.conf")
	ctr.root("chmod", "0600", settingsFile, settingsPending)

	merged := ctr.emergupRun("\n\n")
	assert.Contains(t, merged, settingsInstall+"install it\n")
	assert.Equal(t, mergedSettings, rootOutput(ctr, "cat", settingsFile))
	assert.Equal(t, "600", rootOutput(ctr, "stat", "--format=%a", settingsFile), "the mode of the update")

	assert.NotEmpty(t, rootOutput(ctr, "find", "/var/lib/emergup/config-backups", "-path", "*/merged"+settingsFile))

	userFiles := ctr.exec(tester, "", "find", "/home/tester/.local/state/emergup/runs", "-path", "*/config-files*")
	assert.Empty(t, userFiles.stdout, "nothing in the user's run directory")
}
