// SPDX-License-Identifier: GPL-3.0-or-later

//go:build integration

package integration_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The lines of a command run as root whose sudo -v fails: the check of
// check-as-root among them.
const (
	notAuthentic    = " did not run: sudo could not authenticate you (sudo -v exited with status 1)"
	typeAgainAsk    = "==> Type the sudo password again to go on? [Y/n/?] "
	checkProgram    = "/usr/local/bin/emergup-test-hook"
	rootCheckLine   = "==> hook backup (before the run), as root: " + checkProgram + " need:" + backupFile + "\n"
	checkNotRun     = "==> " + checkProgram + notAuthentic + "\n"
	rootCheckFailed = "==> hook backup (before the run) failed: " + checkProgram + notAuthentic + "\n"
	noRemedy        = "==> the remedy of hook backup is not offered: the check did not run\n"
	abortAsk        = "==> Abort the run? [A/g/?] "
)

// withSudoPassword makes sudo ask tester for a password, which no terminal
// reads in a test: sudo fails at once, as when nobody types it in time.
func withSudoPassword(ctr *container) {
	ctr.t.Helper()

	const rule = "/etc/sudoers.d/tester"

	ctr.install("testdata/sudo-password/tester.sudoers", rule)
	ctr.root("chmod", "0440", rule)
	ctr.root("visudo", "--check", "--strict")
}

// withRootCheck sets up the check of the check drop-in run as root, its
// remedy only for exit status 1, before the sync alone, with sudo asking
// for a password.
func withRootCheck(ctr *container) {
	ctr.t.Helper()

	ctr.installHook()
	ctr.dropIns("sync-only")
	ctr.dropIns("check")
	ctr.dropIns("check-as-root")
	withSudoPassword(ctr)
}

// PRIV-6, HOOK-2: when sudo -v fails, a check run as root has not run:
// emergup says so and asks whether to type the password again, which
// Enter does; given up, the check offers no remedy, although sudo exits
// with the status its remedy is for, and Enter aborts the run.
func TestPRIV6_ACheckThatSudoCouldNotRunOffersNoRemedy(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	withRootCheck(ctr)

	got := ctr.emergupInput("\nn\n\n", "run")
	require.Equal(t, 1, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
	assertInOrder(t, got.stdout,
		rootCheckLine+checkNotRun+typeAgainAsk+"type it again\n"+checkNotRun+typeAgainAsk+"give up\n"+
			rootCheckFailed+noRemedy+abortAsk+"abort the run\n",
		"==> The run failed after ")
	assert.Contains(t, got.stderr, "sudo: a password is required\n", "sudo says why, as it would on a terminal")
	assert.False(t, ctr.exists(backupFile), "no remedy")
	assert.Equal(t, []string{ranLast}, places(ctr.hooksRan()), "the check never ran; the hook after the run did")
}

// PRIV-6: --yes does not ask for the password again; the end of the input
// at the question stops the run.
func TestPRIV6_WithYesOrNoAnswerSudoIsNotTriedAgain(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	withRootCheck(ctr)

	yes := ctr.emergup("run", "--yes")
	require.Equal(t, 1, yes.code, "the exit status, with the output:\n%s%s", yes.stdout, yes.stderr)
	assert.Contains(t, yes.stdout, rootCheckLine+rootCheckFailed+noRemedy+abortAsk+"abort the run (--yes)\n")
	assert.NotContains(t, yes.stdout, typeAgainAsk)

	stopped := ctr.emergupInput("", "run")
	require.Equal(t, stoppedRun, stopped.code, "the exit status, with the output:\n%s%s", stopped.stdout, stopped.stderr)
	assert.Contains(t, stopped.stdout, checkNotRun+typeAgainAsk)
	assert.Contains(t, stopped.stdout, "==> The run was stopped after ")
	assert.NotContains(t, stopped.stdout, rootCheckFailed, "stopped, not failed")
}

// PRIV-6: with validate = false, sudo's own failure is taken for the
// check's, exit status 1, for which the check offers its remedy.
func TestPRIV6_WithoutValidateSudoFailsAsTheCommand(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	withRootCheck(ctr)
	ctr.dropIns("no-validate")

	got := ctr.emergupInput("a\n", "run")
	require.Equal(t, 1, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
	assert.Contains(t, got.stdout, rootCheckLine+"==> hook backup (before the run) failed: exit status 1\n"+
		remedyAsk+"abort the run\n")
	assert.NotContains(t, got.stdout, typeAgainAsk)
}

// PRIV-6: `emergup news` reads the items as root only once sudo -v has
// authenticated the user; given up, they stay unread, and the end of the
// input at the question stops it.
func TestPRIV6_NewsReadsThemOnlyOnceSudoAuthenticates(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	withNews(ctr)
	withSudoPassword(ctr)

	gaveUp := ctr.emergupInput("r\nn\n", "news")
	require.Equal(t, 1, gaveUp.code, "the exit status, with the output:\n%s%s", gaveUp.stdout, gaveUp.stderr)
	assert.Contains(t, gaveUp.stdout, "==> eselect"+notAuthentic+"\n"+typeAgainAsk+"give up\n")
	assert.Equal(t, newsItem, ctr.newsList("unread"), "still unread")

	stopped := ctr.emergupInput("r\n", "news")
	assert.Equal(t, stoppedRun, stopped.code, "the exit status, with the output:\n%s%s", stopped.stdout, stopped.stderr)
	assert.Equal(t, newsItem, ctr.newsList("unread"))
}

// PRIV-6, AI-11: `config ai` writes the drop-in only once sudo -v has
// authenticated the user; given up, nothing is written and the temporary
// file is removed.
func TestPRIV6_ConfigAIWritesOnlyOnceSudoAuthenticates(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	installClaudeCode(ctr)
	withSudoPassword(ctr)

	got := ctr.emergupInput("y\nn\n", "config", "ai")
	require.Equal(t, 1, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
	assert.Contains(t, got.stdout, "==> Write it? [Y/n/?] write it\n==> install"+notAuthentic+"\n"+
		typeAgainAsk+"give up\n==> could not write "+aiDropIn+": install"+notAuthentic+"\n")
	assert.False(t, ctr.exists(aiDropIn), "nothing written")

	left := ctr.exec(root, "", "find", "/tmp", "-maxdepth", "1", "-regex", `/tmp/emergup-[0-9]+`)
	require.Equal(t, 0, left.code, left.stderr)
	assert.Empty(t, left.stdout, "the temporary file is removed")
}
