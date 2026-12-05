// SPDX-License-Identifier: GPL-3.0-or-later

//go:build integration

package integration_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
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
	aiBuildQuestion  = "==> Build with this configuration? [B/o/v/t/l/a/e/?] "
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
