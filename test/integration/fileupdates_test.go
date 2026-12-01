// SPDX-License-Identifier: GPL-3.0-or-later

//go:build integration

package integration_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// What the emergup mode of the config-files step asks and writes about
// the configuration file of emergup-test/conf.
const (
	confQuestion = "==> What to do with the update of " + confFile + "? [P/v/k/t/m/a/?] "
	confRow      = "\n    " + confFile + "  1 update, no base\n"
	confArchived = "/var/lib/emergup/config-archive" + confFile
	confBackups  = "/var/lib/emergup/config-backups"
	confDiff     = "\n-edited\n+1.1\n"
	confPostpone = "==> config-files skipped: every update is postponed\n"
	confNote     = "1 configuration file has its update postponed:\n    " + confFile + "\n"
)

// withPendingConfAskedAbout leaves the new configuration file of
// emergup-test/conf pending, and has emergup ask about it.
func withPendingConfAskedAbout(ctr *container) {
	ctr.t.Helper()

	withPendingConf(ctr)
	ctr.dropIns("config-files-emergup")
}

// ETC-2: with `mode = "emergup"`, emergup asks about each pending update:
// `v` shows the differences, `p` postpones it, `k` keeps the current file
// and removes the update, its newest version archived as a base.
func TestETC2_EmergupAsksAboutEachFile(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	withPendingConfAskedAbout(ctr)

	postponed := ctr.emergupRun("v\np\n")
	assert.Contains(t, postponed, confRow)
	assert.Contains(t, postponed, confQuestion+"view the differences\n")
	assert.Contains(t, postponed, confDiff, "diff, as the user who can read both files")
	assert.Contains(t, postponed, confQuestion+"postpone it\n")
	assert.Contains(t, postponed, confPostpone)
	assert.Contains(t, postponed, confNote)
	assert.True(t, ctr.exists(pendingConf), "the update is still pending")

	kept := ctr.emergupRun("k\n")
	assert.Contains(t, kept, confQuestion+"keep the current file\n")
	assert.Contains(t, kept, "==> kept "+confFile+" and removed its update\n")
	assert.Equal(t, "edited", rootOutput(ctr, "cat", confFile), "the current file is kept")
	assert.False(t, ctr.exists(pendingConf), "the update is removed")
	assert.Equal(t, "1.1", rootOutput(ctr, "cat", confArchived), "the update is the base of the next merge")
	assert.Equal(t, "root:root 600", rootOutput(ctr, "stat", "--format=%U:%G %a", confArchived))
	assert.Equal(t, "root:root 700", rootOutput(ctr, "stat", "--format=%U:%G %a", "/var/lib/emergup/config-archive"))
}

// ETC-2: `t` takes the new version, which keeps the owner and mode the
// package gave it, the current file backed up first in a directory only
// root can read.
func TestETC2_TheNewVersionIsTakenAfterABackup(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	withPendingConfAskedAbout(ctr)
	ctr.root("chmod", "0640", pendingConf)

	taken := ctr.emergupRun("t\n")
	assert.Contains(t, taken, confQuestion+"take the new one\n")
	assert.Contains(t, taken, "==> took the update of "+confFile+"; the old file is in "+confBackups+"/")
	assert.Contains(t, taken, "==> config-files succeeded")
	assert.Equal(t, "1.1", rootOutput(ctr, "cat", confFile), "the new version is taken")
	assert.Equal(t, "root:root 640", rootOutput(ctr, "stat", "--format=%U:%G %a", confFile),
		"the owner and mode of the update")
	assert.False(t, ctr.exists(pendingConf), "nothing is pending")

	backup := rootOutput(ctr, "find", confBackups, "-path", "*"+confFile)
	require.NotEmpty(t, backup, "the old file is backed up")
	assert.Contains(t, taken, backup, "the run says where the backup is")
	assert.Equal(t, "edited", rootOutput(ctr, "cat", backup))
	assert.Equal(t, "700", rootOutput(ctr, "stat", "--format=%a", backup[:len(backup)-len(confFile)]),
		"only root can open the run's backups")
	assert.Equal(t, "1.1", rootOutput(ctr, "cat", confArchived))
}

// ETC-2: under `--yes` an update is postponed, unless it is identical to
// its file, which is removed without a question.
func TestETC2_WithYesOnlyTheIdenticalUpdatesAreRemoved(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	withPendingConfAskedAbout(ctr)

	postponed := ctr.emergupRun("", "--yes")
	assert.Contains(t, postponed, confQuestion+"postpone it (--yes)\n")
	assert.Contains(t, postponed, confNote)
	assert.True(t, ctr.exists(pendingConf), "the update is still pending")

	ctr.root("cp", pendingConf, confFile)

	removed := ctr.emergupRun("", "--yes")
	assert.Contains(t, removed, "\n    "+confFile+"  identical to its update: removed\n")
	assert.NotContains(t, removed, confQuestion, "nothing is asked")
	assert.Contains(t, removed, "==> config-files succeeded")
	assert.False(t, ctr.exists(pendingConf), "the update is removed")
}

// ETC-2: a file and an update only root can read are compared and shown
// as root, on the terminal.
func TestETC2_AFileOnlyRootCanReadIsComparedAndShownAsRoot(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	withPendingConfAskedAbout(ctr)
	ctr.root("chmod", "0600", confFile, pendingConf)

	shown := ctr.emergupRun("v\np\n")
	assert.Contains(t, shown, confRow, "compared as root: they differ")
	assert.Contains(t, shown, confDiff)
	assert.Contains(t, shown, confPostpone)

	ctr.root("cp", "--preserve=mode", pendingConf, confFile)

	removed := ctr.emergupRun("", "--yes")
	assert.Contains(t, removed, "\n    "+confFile+"  identical to its update: removed\n", "compared as root")
	assert.False(t, ctr.exists(pendingConf), "the update is removed")
}

// ETC-2: a file that is a symbolic link is postponed, saying why, without
// a question.
func TestETC2_ASymbolicLinkIsPostponed(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	withPendingConfAskedAbout(ctr)
	ctr.root("mv", confFile, "/etc/emergup-test.conf.real")
	ctr.root("ln", "-s", "emergup-test.conf.real", confFile)

	postponed := ctr.emergupRun("")
	assert.Contains(t, postponed, "\n    "+confFile+"  a symbolic link: postponed\n")
	assert.NotContains(t, postponed, confQuestion)
	assert.Contains(t, postponed, confPostpone)
	assert.Contains(t, postponed, confFile+" (a symbolic link)\n")
	assert.True(t, ctr.exists(pendingConf), "the update is still pending")
}
