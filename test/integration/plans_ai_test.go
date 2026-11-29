// SPDX-License-Identifier: GPL-3.0-or-later

//go:build integration

package integration_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// The questions before the update and the depclean when the AI can
// explain them, and the action that explains.
const (
	aiUpdateQuestion   = "==> Update these packages? [Y/s/a/e/?] "
	aiDepcleanQuestion = "==> Remove these packages? [Y/s/a/e/?] "
	explainThePlan     = "explain what emerge would do\n"
)

// AI-12, AI-2, AI-6: with the command backend, the question before the
// update offers to explain what emerge would do; the AI, run as the
// invoking user, is sent emerge's command line and what its --pretend
// showed, and the profile of the system; its answer is shown, and the same
// question comes again.
func TestAI12_WhatTheUpdateWouldDoIsExplained(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	withUpdate(ctr)
	withTheAI(ctr)

	got := ctr.emergupRun("e\ny\ns\n")
	assertInOrder(t, got,
		aiUpdateQuestion+explainThePlan+"==> To send to emergup-test-ai:\n    emergup's instructions ",
		"\n    The command ", "\n    What emerge would do ", "\n    The system (emerge --version) ",
		sendPrompt+"send them\n==> The answer of emergup-test-ai:\n"+aiAnswer,
		aiUpdateQuestion+"skip the update\n")

	request := ctr.requestSent()
	assertInOrder(t, request, "user=tester\n", "shows what the update of the system would do",
		"\n## The command\n\nemerge ", " --pretend ", "@emergup-test\n",
		"\n## What emerge would do\n\n", "emergup-test/upgrade-1.1",
		"\n## The system (emerge --version)\n\nPortage 3.")
	assert.NotContains(t, request, "\x1b[", "no colours")
	assert.Equal(t, "1.0", ctr.version("upgrade"), "the update is skipped")
}

// AI-12: so does the question before the depclean, about what it would
// remove.
func TestAI12_WhatTheDepcleanWouldRemoveIsExplained(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	ctr.publishTree("snapshot-held")
	ctr.syncRepository()
	// Installed without being added to the world set: nothing needs it.
	ctr.root("emerge", "--quiet", "--oneshot", "emergup-test/held")
	ctr.dropIns("depclean-only")
	withTheAI(ctr)

	got := ctr.emergupRun("e\ny\ns\n")
	assertInOrder(t, got,
		aiDepcleanQuestion+explainThePlan+"==> To send to emergup-test-ai:\n",
		sendPrompt+"send them\n==> The answer of emergup-test-ai:\n"+aiAnswer,
		aiDepcleanQuestion+"skip the depclean\n")

	request := ctr.requestSent()
	assertInOrder(t, request, "the packages that nothing on the system needs",
		"\n## The command\n\nemerge --depclean --pretend",
		"\n## What emerge would do\n\n", ">>> These are the packages that would be unmerged:", "emergup-test/held")
	assert.Equal(t, "1.0", ctr.version("held"), "the depclean is skipped")
}
