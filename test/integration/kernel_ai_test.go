// SPDX-License-Identifier: GPL-3.0-or-later

//go:build integration

package integration_test

import (
	"path"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// select's question when the AI can explain what is new in the newest
// tree.
const aiSelectQuestion = "==> Select the newest, linux-6.12.8-emergup? [Y/l/a/e/?] "

// setLines returns the lines of config, a kernel configuration, that set
// an option.
func setLines(config string) string {
	var set strings.Builder

	for line := range strings.Lines(config) {
		if strings.HasPrefix(line, "CONFIG_") {
			set.WriteString(line)
		}
	}

	return set.String()
}

// AI-15, AI-2, AI-6: with the command backend, select's question offers to
// explain what is new in the newest tree; the AI, run as the invoking user,
// is sent the running kernel and the newest tree with their packages, the
// ebuild of each package as Portage installed it, the options set in the
// running configuration, without the comments and the options not set,
// and the profile of the system; its answer is shown, and the same
// question comes again.
func TestAI15_SelectExplainsWhatIsNewInTheNewestTree(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	ctr.runKernel(kernelRelease, kernelTree)
	ctr.dropIns("kernel-alone")
	ctr.withNewerSources()
	ctr.root("emerge", "--quiet", "--oneshot", "=emergup-test/kernel-sources-6.12.8")
	ctr.root("mkdir", "-p", "/boot")
	ctr.installText("# Automatically generated file; DO NOT EDIT.\n"+runningConfig+
		"# CONFIG_EMERGUP_OFF is not set\n", bootConfig)
	withTheAI(ctr)

	config, source := ctr.theRunningConfig()

	got := ctr.emergupInput("e\ny\na\n", commandKernel)
	assert.Equal(t, 130, got.code, "the run stopped at the question, with the output:\n%s%s", got.stdout, got.stderr)
	assertInOrder(t, got.stdout,
		"==> 1 installed tree is newer than the running kernel, 6.12.5-emergup\n",
		aiSelectQuestion+"explain what is new in linux-6.12.8-emergup\n==> To send to emergup-test-ai:\n",
		"\n    The running kernel ", "\n    The newest tree ",
		"\n    The ebuild of emergup-test/kernel-sources-6.12.5 ", "\n    The ebuild of emergup-test/kernel-sources-6.12.8 ",
		"\n    The options set in the running configuration, "+source+" ", "\n    The system (emerge --version) ",
		sendPrompt+"send them\n==> The answer of emergup-test-ai:\n"+aiAnswer,
		aiSelectQuestion+"abort the run\n")

	request := ctr.requestSent()
	assertInOrder(t, request, "user=tester\n", "what is\nnew from the running release to the newest one",
		"\n## The running kernel\n\nRelease:  "+kernelRelease+"\nTree:     "+kernelTree+
			"\nPackage:  emergup-test/kernel-sources-6.12.5\n",
		"\n## The newest tree\n\nTree:     /usr/src/linux-6.12.8-emergup\nVersion:  6.12.8\n"+
			"Package:  emergup-test/kernel-sources-6.12.8\n",
		"\n## The ebuild of emergup-test/kernel-sources-6.12.5\n\n# SPDX-License-Identifier: GPL-3.0-or-later\n",
		"\n## The ebuild of emergup-test/kernel-sources-6.12.8\n\n# SPDX-License-Identifier: GPL-3.0-or-later\n",
		"\n## The options set in the running configuration, "+source+"\n\n"+setLines(config)+
			"\n## The system (emerge --version)\n\nPortage 3.")
	assert.NotContains(t, request, " is not set\n", "the options set alone")
	assert.NotContains(t, request, "Automatically generated file", "without the comments")
	assert.NotEqual(t, "linux-6.12.8-emergup\n", ctr.exec(root, "", "readlink", "/usr/src/linux").stdout,
		"no tree selected")
}

// configure's question when the AI can explain the options, and the
// question before a request of configure, which offers the hardware.
const (
	aiBuildQuestion  = "==> Build with this configuration? [B/o/v/t/l/a/e/d/?] "
	hardwarePrompt   = "==> Send them to emergup-test-ai? [Y/v/p/i/h/n/?] "
	sentWithHardware = "==> Send them to emergup-test-ai? [Y/v/p/i/n/?] "
)

// AI-16, AI-2: with the command backend, configure's question offers to
// explain the options of the configuration made; the AI is sent the
// running kernel and the new tree, the new, removed and changed options
// with their help, as o lists them, the options set in the two
// configurations, and the profile of the system. h adds the hardware,
// what lsmod writes, run as the invoking user, and says that lspci, not
// installed in the image, is left out.
func TestAI16_ConfigureExplainsTheOptionsWithTheHardware(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	ctr.runKernel(kernelRelease, kernelTree)
	ctr.dropIns("kernel-alone")
	ctr.withNewerSources()
	ctr.withRunningConfig()
	ctr.root("emerge", "--quiet", "--oneshot", "=emergup-test/kernel-sources-6.12.8")
	withTheAI(ctr)

	running, source := ctr.theRunningConfig()

	// Enter at select; s at backup; e at configure's question, h and y at
	// the question before sending, then a.
	got := ctr.emergupInput("\ns\ne\nh\ny\na\n", commandKernel)
	assert.Equal(t, 130, got.code, "the run stopped at the question, with the output:\n%s%s", got.stdout, got.stderr)
	assertInOrder(t, got.stdout,
		aiBuildQuestion+"explain the options of linux-6.12.8-emergup\n==> To send to emergup-test-ai:\n",
		"\n    The running kernel ", "\n    The new tree ",
		"\n    The options that are new, removed or changed, with their help ",
		"\n    The options set in the running configuration, "+source+" ",
		"\n    The options set in the new configuration, "+newConfig+" ", "\n    The system (emerge --version) ",
		hardwarePrompt+"add the hardware\n"+
			"==> the hardware is added without lspci -k: lspci, of sys-apps/pciutils, is not installed\n",
		"\n    The hardware ", sentWithHardware+"send them\n==> The answer of emergup-test-ai:\n"+aiAnswer,
		aiBuildQuestion+"abort the run\n")

	made := ctr.exec(root, "", "cat", newConfig).stdout
	request := ctr.requestSent()
	assertInOrder(t, request, "user=tester\n", "- each new option: what it does",
		"\n## The running kernel\n\nRelease:  "+kernelRelease+"\nTree:     "+kernelTree+
			"\nPackage:  emergup-test/kernel-sources-6.12.5\n",
		"\n## The new tree\n\nTree:     /usr/src/linux-6.12.8-emergup\nVersion:  6.12.8\n"+
			"Package:  emergup-test/kernel-sources-6.12.8\n",
		"\n## The options that are new, removed or changed, with their help\n\n"+
			"The options of linux-6.12.8-emergup against the running kernel's configuration (6.12.5-emergup).\n\n"+
			"1 new option:\n\nCONFIG_EMERGUP_NEW=y\n"+standInHelp("CONFIG_EMERGUP_NEW"),
		"\n## The options set in the running configuration, "+source+"\n\n"+setLines(running),
		"\n## The options set in the new configuration, "+newConfig+"\n\n"+setLines(made),
		"\n## The system (emerge --version)\n\nPortage 3.", "\n## The hardware\n\n$ lsmod\nModule ")
	assert.Contains(t, made, "CONFIG_EMERGUP_NEW=y\n", "olddefconfig gave the new option its default")
	assert.Contains(t, ctr.runLog(tester, got.stdout), "Z lsmod\n", "as the invoking user, after the time")
}

// AI-16: with the command backend, d at configure's question asks the AI
// for values, which emergup shows; it sets them on a copy of the
// configuration in the run directory with the tree's scripts/config, as
// the invoking user, runs olddefconfig on the copy as root, which writes
// it in place, the user's still, says the value that does not hold, and
// shows the differences; once confirmed, it installs the copy as the
// tree's configuration, as root, and the options are counted again.
func TestAI16_ConfigureAppliesTheValuesTheAIProposes(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	ctr.runKernel(kernelRelease, kernelTree)
	ctr.dropIns("kernel-alone")
	ctr.withNewerSources()
	ctr.withRunningConfig()
	ctr.root("emerge", "--quiet", "--oneshot", "=emergup-test/kernel-sources-6.12.8")
	withTheAI(ctr)
	withPreparedAnswer(ctr, "testdata/ai-script/values.json", "values.json")

	// Enter at select; s at backup; d at configure's question, Enter at
	// the question before sending, y at the question of the values, then a.
	got := ctr.emergupInput("\ns\nd\n\ny\na\n", commandKernel)
	assert.Equal(t, 130, got.code, "the run stopped at the question, with the output:\n%s%s", got.stdout, got.stderr)

	proposed := path.Dir(logPath(t, got.stdout)) + "/config-linux-6.12.8-emergup-proposed"
	assertInOrder(t, got.stdout,
		aiBuildQuestion+"propose values\n==> To send to emergup-test-ai:\n",
		hardwarePrompt+"send them\n==> Waiting for the values of emergup-test-ai.\n",
		"==> The values of emergup-test-ai:\n    1. CONFIG_EMERGUP_NEW is not set\n"+
			"       Nothing on this system uses it.\n",
		"==> The notes of emergup-test-ai:\n    Check the firmware of the tests too.\n",
		"==> The values that would not hold:\n    CONFIG_EMERGUP_UNMET=y: it would not be set\n",
		"-CONFIG_EMERGUP_NEW=y\n+# CONFIG_EMERGUP_NEW is not set\n+CONFIG_EMERGUP_NAME=\"desk\"\n",
		"==> Apply these values to "+newConfig+"? [Y/n/?] apply them\n",
		" against the running kernel's configuration\n"+aiBuildQuestion+"abort the run\n")

	made := ctr.exec(root, "", "cat", newConfig).stdout
	assert.True(t, strings.HasSuffix(made, "\n# CONFIG_EMERGUP_NEW is not set\nCONFIG_EMERGUP_NAME=\"desk\"\n"), made)
	assert.NotContains(t, made, "CONFIG_EMERGUP_UNMET", "olddefconfig dropped it")
	assert.Equal(t, "644 root\n", ctr.exec(root, "", "stat", "--format=%a %U", newConfig).stdout)

	assert.Equal(t, "tester\n", ctr.exec(root, "", "stat", "--format=%U", proposed).stdout,
		"olddefconfig wrote the copy in place")
	assert.False(t, ctr.exists(proposed+".old"), "and kept no backup")

	log := ctr.runLog(tester, got.stdout)
	assert.Contains(t, log, "Z "+path.Dir(newConfig)+"/scripts/config --file "+proposed+
		" --disable CONFIG_EMERGUP_NEW --enable CONFIG_EMERGUP_UNMET --set-str CONFIG_EMERGUP_NAME desk\n",
		"as the invoking user")
	assert.Contains(t, log, "sudo make olddefconfig KCONFIG_CONFIG="+proposed+" KCONFIG_OVERWRITECONFIG=1\n")

	assert.Contains(t, ctr.requestSent(), "propose the values you suggested or found there")
}

// readsBothTrees ends the line that says what an investigation of a
// failed step of emergup kernel, or of its revert, may read: after the
// directories of the configuration, the new kernel's tree and the running
// one's.
const readsBothTrees = ", /usr/src/linux, /usr/src/linux-6.12.8-emergup, " + kernelTree + "\n"

// AI-16, AI-15: with Claude Code, the investigation of a failed step of
// emergup kernel, here configure, whose olddefconfig cannot run, goes on in
// the conversation that select's explanation started, and may read the
// trees of the new kernel and of the running one too.
func TestAI16_AFailedStepOfTheUpgradeIsInvestigatedInItsConversation(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	ctr.runKernel(kernelRelease, kernelTree)
	ctr.dropIns("kernel-alone")
	ctr.withNewerSources()
	ctr.withRunningConfig()
	ctr.root("emerge", "--quiet", "--oneshot", "=emergup-test/kernel-sources-6.12.8")
	ctr.root("chmod", "0644", "/usr/local/bin/emergup-test-olddefconfig")
	withClaudeCode(ctr)
	withPreparedAnswer(ctr, "testdata/claude-script/investigation.jsonl", "claude-investigation.jsonl")

	// e and y at select, then Enter; s at backup; configure fails: i and y,
	// s at the command proposed, then a.
	got := ctr.emergupInput("e\ny\n\ns\ni\ny\ns\na\n", commandKernel)
	assert.Equal(t, 1, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
	assertInOrder(t, got.stdout, "explain what is new in linux-6.12.8-emergup\n==> To send to claude:\n",
		"==> configure failed after ", claudePrompt+"investigate the failure\n"+
			"==> What claude may do while it investigates:\n", readsBothTrees,
		"==> The diagnosis of claude:\n", claudePrompt+"end the run\n")

	calls := ctr.claudeCallsOf()
	require.Len(t, calls, 2, "select's explanation, then the investigation")
	assert.Equal(t, "--session-id", calls[0].option)
	assert.Equal(t, "--resume", calls[1].option)
	assert.Equal(t, calls[0].session, calls[1].session, "the conversation of the upgrade")
	assert.Contains(t, calls[1].args, " /usr/src/linux /usr/src/linux-6.12.8-emergup "+kernelTree+" --allowedTools ")
	assert.Contains(t, ctr.readAsTester(claudeRequests+calls[1].session), "\n## The failure report's summary\n\n",
		"the failure is sent")
}

// AI-16, AI-9: with Claude Code, the question after each failure of a step
// of emergup kernel revert, here modules, once select is skipped, has a
// conversation of its own, and its investigation may read the trees of the
// kernel undone and of the running one too.
func TestAI16_EachFailureOfTheRevertHasAConversationOfItsOwn(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	ctr.upgradedKernel()
	withClaudeCode(ctr)
	withPreparedAnswer(ctr, "testdata/claude-script/investigation.jsonl", "claude-investigation.jsonl")

	// s at select; y at modules, which fails: e and y, i and y, s at the
	// command proposed; r, and it fails again: e and y, then a.
	got := ctr.emergupInput("s\ny\ne\ny\ni\ny\ns\nr\ne\ny\na\n", commandKernel, commandRevert)
	assert.Equal(t, 1, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
	assertInOrder(t, got.stdout, "==> modules failed after ", claudePrompt+"explain the failure\n",
		claudePrompt+"investigate the failure\n==> What claude may do while it investigates:\n", readsBothTrees,
		claudePrompt+"run it again\n", "==> modules failed after ", claudePrompt+"explain the failure\n",
		claudePrompt+"end the run\n")

	calls := ctr.claudeCallsOf()
	require.Len(t, calls, 3)
	assert.Equal(t, "--session-id", calls[0].option)
	assert.Equal(t, "--resume", calls[1].option)
	assert.Equal(t, calls[0].session, calls[1].session, "one conversation at one question")
	assert.Equal(t, "--session-id", calls[2].option)
	assert.NotEqual(t, calls[0].session, calls[2].session, "another at the next")
}
