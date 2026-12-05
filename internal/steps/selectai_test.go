// SPDX-License-Identifier: GPL-3.0-or-later

package steps_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/OrbintSoft/emergup/internal/ai"
	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/runner/runnertest"
)

// select's question with the AI on, its AI action, and what the AI is sent
// of the kernels of selectAIRun.
const (
	selectAIQuestion = "==> Select the newest, " + newestTree + "? [Y/o/l/a/e/?] "
	explainNew       = "explain what is new in " + newestTree
	newestPackage    = "sys-kernel/gentoo-sources-6.12.8"
	runningEbuild    = "EAPI=\"8\"\nETYPE=\"sources\"\nK_GENPATCHES_VER=\"6\"\ninherit kernel-2\n"
	newestEbuild     = "EAPI=\"8\"\nETYPE=\"sources\"\nK_GENPATCHES_VER=\"9\"\ninherit kernel-2\n"
	runningOptions   = "#\n# Automatically generated file; DO NOT EDIT.\n" +
		"# Linux/x86 6.12.5-gentoo Kernel Configuration\n" +
		"#\nCONFIG_CC_VERSION_TEXT=\"gcc (Gentoo 14.2.1) 14.2.1\"\nCONFIG_64BIT=y\n\n#\n# General setup\n#\n" +
		"# CONFIG_COMPILE_TEST is not set\nCONFIG_LOCALVERSION=\"\"\nCONFIG_DRM_AMDGPU=m\n"
	setOptions = "CONFIG_CC_VERSION_TEXT=\"gcc (Gentoo 14.2.1) 14.2.1\"\nCONFIG_64BIT=y\nCONFIG_LOCALVERSION=\"\"\n" +
		"CONFIG_DRM_AMDGPU=m\n"
	explained      = "It adds a driver.\n"
	procConfigFile = "/proc/config.gz"
)

// selectAIRun returns a selectRun with the AI on, the command backend of
// the tests answering what the kernels' answers give: the running kernel's
// configuration in /proc/config.gz, and the ebuilds of the two trees'
// packages in the package database.
func selectAIRun(t *testing.T, keys ...rune) *kernelRun {
	t.Helper()

	run := selectRun(t, keys...)
	withSelectAI(t, run)

	return run
}

// withSelectAI turns the AI on in run, and gives its system the running
// kernel's configuration and the ebuilds of selectAIRun.
func withSelectAI(t *testing.T, run *kernelRun) {
	t.Helper()

	run.backend = ai.Command{Runner: &run.runner, Args: []string{askAI}}
	run.root["proc/config.gz"] = gzipped(t, runningOptions)
	run.root["var/db/pkg/sys-kernel/gentoo-sources-6.12.5/gentoo-sources-6.12.5.ebuild"] = &fstest.MapFile{
		Data: []byte(runningEbuild),
	}
	run.root["var/db/pkg/"+newestPackage+"/gentoo-sources-6.12.8.ebuild"] = &fstest.MapFile{Data: []byte(newestEbuild)}
}

// runningKernelPart is the part of the request about the running kernel,
// whose tree and package lines are tree and pkg.
func runningKernelPart(tree, pkg string) ai.Part {
	return ai.Part{
		Title: "The running kernel",
		Text:  "Release:  " + runningRelease + "\nTree:     " + tree + "\nPackage:  " + pkg + "\n",
	}
}

// newestTreePart is the part of the request about the newest tree, whose
// package line is pkg.
func newestTreePart(pkg string) ai.Part {
	return ai.Part{
		Title: "The newest tree", Text: "Tree:     /usr/src/" + newestTree + "\nVersion:  6.12.8\nPackage:  " + pkg + "\n",
	}
}

// bothKernels are the parts of the request about the running kernel and
// the newest tree, each of its package.
func bothKernels() []ai.Part {
	return []ai.Part{runningKernelPart(runningTree, runningPackage), newestTreePart(newestPackage)}
}

// ebuildOf is the part of the request with the ebuild of pkg, text.
func ebuildOf(pkg, text string) ai.Part {
	return ai.Part{Title: "The ebuild of " + pkg, Text: text}
}

// optionsPart is the part of the request with the options set in the
// running configuration, read from source.
func optionsPart(source string) ai.Part {
	return ai.Part{Title: "The options set in the running configuration, " + source, Text: setOptions}
}

// askedAI returns what the AI backend of run read, once for each time it
// was asked.
func askedAI(run *kernelRun) []string {
	var inputs []string

	for index, command := range run.runner.Commands() {
		if command.Args[0] == askAI {
			inputs = append(inputs, run.runner.Inputs()[index])
		}
	}

	return inputs
}

func TestSelectExplainsWhatIsNewInTheNewestTree(t *testing.T) {
	t.Parallel()

	run := selectAIRun(t, 'e', 'y', 'a')
	run.runner.Script(printed("/var/db/pkg\n"), printed(explained))

	outcome, _ := selected(t, run)
	assert.Equal(t, pipeline.Abort(aborted), outcome)

	out := run.out.String()
	assert.True(t, strings.HasPrefix(out, twoNewer+selectAIQuestion+explainNew+"\n==> To send to ask-ai:\n"), out)
	assert.Contains(t, out, "==> Send them to ask-ai? [Y/v/n/?] send them\n==> The answer of ask-ai:\n"+
		selectAIQuestion+"abort the run\n", "the answer on the terminal, then the same question again")

	assert.Equal(t, []string{ai.ExplainKernel(slices.Concat(bothKernels(), []ai.Part{
		ebuildOf(runningPackage, runningEbuild), ebuildOf(newestPackage, newestEbuild), optionsPart(procConfigFile),
		aProfile(),
	})...).Text()}, askedAI(run))
}

// materialCase is a system whose kernels select sends the AI what it has
// of: change makes it from selectAIRun's, whose runner gives answers before
// the AI's; the AI is sent parts, then the profile, and the user is told
// said.
type materialCase struct {
	name    string
	change  func(*kernelRun)
	answers []runnertest.Answer
	parts   []ai.Part
	said    string
}

// materialCases are the cases of TestSelectSendsWhatItHasOfTheKernels.
func materialCases() []materialCase {
	database := []runnertest.Answer{printed("/var/db/pkg\n")}
	ebuilds := []ai.Part{ebuildOf(runningPackage, runningEbuild), ebuildOf(newestPackage, newestEbuild)}
	newestEbuildFile := "var/db/pkg/" + newestPackage + "/gentoo-sources-6.12.8.ebuild"

	return []materialCase{
		{
			"the running configuration in /boot",
			func(run *kernelRun) {
				delete(run.root, "proc/config.gz")
				run.root["boot/config-"+runningRelease] = &fstest.MapFile{Data: []byte(runningOptions)}
			},
			database, slices.Concat(bothKernels(), ebuilds, []ai.Part{optionsPart("/boot/config-" + runningRelease)}), "",
		},
		{
			"no running configuration", func(run *kernelRun) { delete(run.root, "proc/config.gz") },
			database, slices.Concat(bothKernels(), ebuilds),
			"==> the running configuration is not sent: the running kernel's configuration is in neither " +
				"/proc/config.gz nor /boot/config-" + runningRelease + "\n",
		},
		{
			"an ebuild that cannot be read", func(run *kernelRun) { delete(run.root, newestEbuildFile) },
			database, slices.Concat(bothKernels(), ebuilds[:1], []ai.Part{optionsPart(procConfigFile)}),
			"==> the ebuild of " + newestPackage + " is not sent: open " + newestEbuildFile + ": file does not exist\n",
		},
		{
			"no package database", nil,
			[]runnertest.Answer{exited(1)},
			append(bothKernels(), optionsPart(procConfigFile)), "==> the ebuilds are not sent: " + noDatabase + "\n",
		},
	}
}

func TestSelectSendsWhatItHasOfTheKernels(t *testing.T) {
	t.Parallel()

	for _, tt := range materialCases() {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := selectAIRun(t, 'e', 'y', 'a')
			if tt.change != nil {
				tt.change(run)
			}

			run.runner.Script(append(tt.answers, printed(explained))...)
			selected(t, run)

			assert.Equal(t, []string{ai.ExplainKernel(append(tt.parts, aProfile())...).Text()}, askedAI(run))
			assert.Contains(t, run.out.String(), selectAIQuestion+explainNew+"\n"+tt.said+"==> To send to ask-ai:\n")
		})
	}
}

func TestSelectSendsTheNewestTreeOfNoPackage(t *testing.T) {
	t.Parallel()

	noOwner := strings.Replace(treesOwned, newestPackage+": /usr/src/"+newestTree+"\n", "", 1)

	run := selectRunOwning(t, noOwner, 'e', 'y', 'a')
	withSelectAI(t, run)
	run.runner.Script(printed("/var/db/pkg\n"), printed(explained))
	selected(t, run)

	assert.Equal(t, []string{ai.ExplainKernel(
		runningKernelPart(runningTree, runningPackage), newestTreePart("not known: no package owns it"),
		ebuildOf(runningPackage, runningEbuild), optionsPart(procConfigFile), aProfile(),
	).Text()}, askedAI(run))
	assert.NotContains(t, run.out.String(), "not sent", "nothing to read of no package")
}

func TestSelectSendsWhatItHasOfTheRunningKernel(t *testing.T) {
	t.Parallel()

	ofNoPackage := runningKernelPart(runningTree, "not known: "+noPackageFound)
	newest := []ai.Part{newestTreePart(newestPackage), ebuildOf(newestPackage, newestEbuild)}

	for _, tt := range []struct {
		name    string
		change  func(*kernelRun)
		found   []runnertest.Answer
		owned   string
		parts   []ai.Part
		answers []runnertest.Answer
	}{
		{
			"of no package", nil,
			[]runnertest.Answer{printed(runningRelease + "\n"), printed("")},
			treesOwned,
			append([]ai.Part{ofNoPackage}, newest...),
			[]runnertest.Answer{printed("/var/db/pkg\n")},
		},
		{
			"whose tree is not known", func(run *kernelRun) { delete(run.root, runningBuild) },
			[]runnertest.Answer{printed(runningRelease + "\n")},
			treesOwned,
			append([]ai.Part{
				runningKernelPart("not known: there is no /lib/modules/"+runningRelease+"/build", "not known"),
			}, newest...),
			[]runnertest.Answer{printed("/var/db/pkg\n")},
		},
		{
			"of no package, as the newest tree", nil,
			[]runnertest.Answer{printed(runningRelease + "\n"), printed("")},
			strings.Replace(treesOwned, newestPackage+": /usr/src/"+newestTree+"\n", "", 1),
			[]ai.Part{ofNoPackage, newestTreePart("not known: no package owns it")},
			nil,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := selectAIRun(t, 'e', 'y', 'a')
			if tt.change != nil {
				tt.change(run)
			}

			run.runner = runnertest.Fake{}
			run.runner.Script(tt.found...)
			run.runner.Script(printed(tt.owned))
			run.runner.Script(append(tt.answers, printed(explained))...)

			run.step(t, selectName).Run(t.Context(), run.env())

			assert.Equal(t, []string{ai.ExplainKernel(append(tt.parts, optionsPart(procConfigFile), aProfile())...).Text()},
				askedAI(run))
			assert.NotContains(t, run.out.String(), "not sent", "no package database asked for without a package")
		})
	}
}

// talking is an AI backend that chats, and records the conversation of
// each request and chat.
type talking struct {
	conversations []string
}

// Name implements ai.Backend.
func (*talking) Name() string { return "talking" }

// Explain implements ai.Backend.
func (b *talking) Explain(_ context.Context, conversation *ai.Conversation, _ ai.Request) error {
	b.conversations = append(b.conversations, conversation.ID)
	conversation.Started = true

	return nil
}

// Answer implements ai.Backend.
func (b *talking) Answer(ctx context.Context, conversation *ai.Conversation, request ai.Request) (string, error) {
	return "", b.Explain(ctx, conversation, request)
}

// Chat implements ai.Chatter.
func (b *talking) Chat(_ context.Context, conversation *ai.Conversation) error {
	b.conversations = append(b.conversations, conversation.ID)

	return nil
}

func TestSelectsAIActionsGoOnInTheConversationOfTheUpgrade(t *testing.T) {
	t.Parallel()

	backend := &talking{conversations: nil}

	run := selectAIRun(t, 'e', 'y', 'y', 'c', 'a')
	run.backend = backend
	run.runner.Script(printed("/var/db/pkg\n"), exited(1))

	step := run.step(t, selectName)
	require.Equal(t, pipeline.Fail("eselect exited with status 1"), step.Run(t.Context(), run.env()))

	run.runner.Script(printed(treesOwned), printed("/var/db/pkg\n"))
	assert.Equal(t, pipeline.Abort(aborted), step.Run(t.Context(), run.env()), "run again after its failure")

	require.Len(t, backend.conversations, 2)
	assert.Equal(t, backend.conversations[0], backend.conversations[1], "the chat goes on from the explanation")
	assert.Equal(t, 1, strings.Count(run.out.String(), "==> Send them to talking?"),
		"and sends nothing, the material being the same")
	assert.Contains(t, run.out.String(),
		"==> Select the newest, "+newestTree+"? [Y/o/l/a/e/c/?] chat about what is new in "+newestTree+"\n")
}
