// SPDX-License-Identifier: GPL-3.0-or-later

//go:build integration

package integration_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// What the emergup mode asks about the file of emergup-test/settings with
// AI on, and the merge the AI of the tests answers with.
const (
	settingsAIQuestion = settingsQuestion + "[M/v/k/t/p/a/e/d/?] "
	mergeOfTheAI       = settingsHeader + "release = 1.1\n\ncolour = green\n\nsize = large"
	editedSettings     = settingsHeader + "release = 1.0\n\ncolour = green\n\nsize = small\n"
)

// AI-5: `e` explains a configuration file's update; the AI is sent the
// file and its package, the file, its update, their base and their merge.
func TestAI5_TheUpdateOfAConfigurationFileIsExplained(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	withPendingSettings(ctr, settingsArchived, "colour.conf")
	withTheAI(ctr)

	explained := ctr.emergupRun("e\ny\np\n")
	assert.Contains(t, explained, settingsAIQuestion+"explain the update\n")
	assert.Contains(t, explained, "This answer comes from the AI of the integration tests.\n")
	assert.Contains(t, explained, settingsAIQuestion+"postpone it\n", "the question comes back")

	sent := ctr.requestSent()
	assert.Contains(t, sent, "user=tester\n")
	assert.Contains(t, sent, "\n## The file\n\n"+settingsFile+", of emergup-test/settings-1.1\n")
	assert.Contains(t, sent, "\n## The file as it is\n\n"+editedSettings)
	assert.Contains(t, sent, "\n## The base\n\n"+baseSettings+"\n")
	assert.Contains(t, sent, "\n## Their merge from the base, without conflicts\n\n"+mergedSettings+"\n")
}

// AI-5: `d` asks for the file merged; emergup shows how the AI merged
// them, then the merge, which it installs once the user confirms it.
func TestAI5_TheMergeOfTheAIIsInstalledOnceConfirmed(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	withPendingSettings(ctr, settingsArchived, "colour.conf")
	withTheAI(ctr)
	withPreparedAnswer(ctr, "testdata/ai-script/merge.json", "merge.json")

	merged := ctr.emergupRun("d\ny\n\n")
	assert.Contains(t, merged, settingsAIQuestion+"propose a merge\n")
	assert.Contains(t, merged, "==> How emergup-test-ai merged them:\n"+
		"    Kept the green colour.\n    Took the new release, and a larger size.\n")
	assert.Contains(t, merged, "\n-size = small\n+size = large\n", "the merge's differences from the file")
	assert.Contains(t, merged, settingsInstall+"install it\n")
	assert.Contains(t, merged, settingsMerged)
	assert.Equal(t, mergeOfTheAI, rootOutput(ctr, "cat", settingsFile))
	assert.False(t, ctr.exists(settingsPending), "nothing is pending")
}

// AI-5, AI-4: with Claude Code, `i` investigates the update within the
// limits of the configuration, and `c` is offered.
func TestAI5_ClaudeCodeInvestigatesTheUpdate(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	withPendingSettings(ctr, settingsArchived, "colour.conf")
	withClaudeCode(ctr)

	investigated := ctr.emergupRun("i\ny\np\n")
	assert.Contains(t, investigated, settingsQuestion+"[M/v/k/t/p/a/e/i/c/d/?] investigate the update\n")

	calls := ctr.readAsTester(claudeCalls)
	assert.Contains(t, calls, "--permission-mode dontAsk")
	assert.Contains(t, calls, "--add-dir /etc/portage /var/db/repos /var/db/pkg", "the configured limits")

	requests := ctr.exec(tester, "", "sh", "-c", "cat "+claudeRequests+"*")
	require.Equal(t, 0, requests.code, requests.stderr)
	assert.Contains(t, requests.stdout, "Investigate why the package changed the file")
}

// AI-5: for a file only root can read, which may hold secrets, no AI action
// is offered, and emergup says why.
func TestAI5_NoAIActionForAFileOnlyRootCanRead(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	withPendingSettings(ctr, settingsArchived, "colour.conf")
	withTheAI(ctr)
	ctr.root("chmod", "0600", settingsFile, settingsPending)

	postponed := ctr.emergupRun("p\n")
	assert.Contains(t, postponed, "==> only root can read "+settingsFile+
		" or its update: the AI actions are not offered for it\n"+settingsQuestion+"[M/v/k/t/p/a/?] postpone it\n")
	assert.False(t, ctr.exists(aiRequest), "nothing is sent")
}
