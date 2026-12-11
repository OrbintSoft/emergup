// SPDX-License-Identifier: GPL-3.0-or-later

package cli_test

import (
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Where an investigation of a failed step of the kernel commands may read
// besides the state directory: the directories of the configuration, then
// the trees of the new kernel and of the running one.
const (
	newKernelTree  = "/usr/src/linux-6.12.8-gentoo"
	readsBothTrees = ", /usr/src/linux, " + newKernelTree + ", " + kernelTree + "\n"
	investigateIt  = investigatePrompt + "investigate the failure\n"
)

func TestAFailedStepOfAnUpgradeIsInvestigatedInItsConversation(t *testing.T) {
	t.Parallel()

	sess := newKernelSession(t)
	// e and y at select, then Enter; Enter at backup and at configure,
	// whose olddefconfig fails; i and y, then a.
	sess.keys.keys = []rune{'e', 'y', '\n', '\n', '\n', 'i', 'y', 'a'}
	root := upgradeRoot()
	root[configFile] = &fstest.MapFile{Data: []byte(kernelHooksConfig + withClaude)}
	sess.root = root
	sess.runner.outputs[kindOwners] = kernelPackage + ": " + kernelTree + "\n" +
		"sys-kernel/gentoo-sources-6.12.8: " + newKernelTree + "\n"
	sess.runner.outputs["emerge --version"] = emergeVersion + "\n"
	sess.runner.codes = map[string]int{sudo + " " + makeProgram: 2}
	claudeFinds(t, sess, noFix)

	code, stdout, stderr := sess.run(t, commandKernel)
	assert.Equal(t, 1, code)
	assert.Empty(t, stderr)
	assert.Contains(t, stdout, "==> configure failed after <1s: make exited with status 2\n"+investigateIt)
	assert.Contains(t, stdout, readsBothTrees)

	runs := claudeRuns(sess)
	require.Len(t, runs, 2, "select's explanation, then the investigation")

	started, explained := sessionOf(t, runs[0].Args)
	resumed, investigated := sessionOf(t, runs[1].Args)
	assert.Equal(t, "--session-id", started)
	assert.Equal(t, "--resume", resumed)
	assert.Equal(t, explained, investigated, "the conversation of the upgrade")
	assert.Subset(t, runs[1].Args, []string{newKernelTree, kernelTree})
}

func TestEachFailureOfARevertIsInvestigatedInAConversationOfItsOwn(t *testing.T) {
	t.Parallel()

	sess := newRevertSession(t)
	// Enter at select, which fails; i, y and r, which fails again; i, y
	// and a.
	sess.keys.keys = []rune{'\n', 'i', 'y', 'r', 'i', 'y', 'a'}
	root := revertRoot()
	root[configFile] = &fstest.MapFile{Data: []byte(revertHooksConfig + withClaude)}
	root[newKernelTree[1:]+"/Makefile"] = &fstest.MapFile{Data: []byte("all:\n")}
	root[kernelTree[1:]+"/Makefile"] = &fstest.MapFile{Data: []byte("all:\n")}
	sess.root = root
	sess.runner.outputs["emerge --version"] = emergeVersion + "\n"
	sess.runner.codes = map[string]int{sudo + " eselect": 1}
	claudeFinds(t, sess, noFix)

	code, stdout, stderr := sess.run(t, commandKernel, commandRevert)
	assert.Equal(t, 1, code)
	assert.Empty(t, stderr)
	assert.Contains(t, stdout, "==> select failed after <1s: eselect exited with status 1\n"+investigateIt)
	assert.Contains(t, stdout, readsBothTrees)

	runs := claudeRuns(sess)
	require.Len(t, runs, 2)

	firstOption, first := sessionOf(t, runs[0].Args)
	secondOption, second := sessionOf(t, runs[1].Args)
	assert.Equal(t, "--session-id", firstOption)
	assert.Equal(t, "--session-id", secondOption)
	assert.NotEqual(t, first, second)

	for _, run := range runs {
		assert.Subset(t, run.Args, []string{newKernelTree, kernelTree})
	}
}
