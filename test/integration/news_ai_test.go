// SPDX-License-Identifier: GPL-3.0-or-later

//go:build integration

package integration_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The questions about the unread news with AI, and the part of a request
// that holds the news item of the test repository.
const (
	aiReadQuestion      = "==> Read them? [R/s/a/e/?] "
	claudeNewsQuestion  = "==> Read them? [R/q/e/c/?] "
	newsItemPart        = "\n## The news item " + newsItem + " of emergup-test\n\nTitle: " + newsTitle + "\n"
	newsItemBody        = "\nA news item of the test repository, which the news tests of emergup\nread.\n"
	explainNews         = "explain the news items\n"
	testerStateDir      = "/home/tester/.local/state/emergup"
	newsInstructionLine = "Portage has news items for this\nsystem that the user has not read yet"
)

// AI-3, AI-2, AI-8: with the command backend, the news step of a run
// offers to explain the unread items; the AI, run as the invoking user, is
// sent each item as Portage has it and the profile of the system, its
// answer is shown and logged, and the same question comes again, at which
// the items are read. Under --yes nothing is asked, and nothing sent.
func TestAI3_TheNewsOfARunAreExplained(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	withNews(ctr)
	withTheAI(ctr)

	yes := ctr.emergupRun("", "--yes")
	assert.NotContains(t, yes, "explain")
	assert.False(t, ctr.exists(aiRequest), "nothing sent under --yes")

	read := ctr.emergupRun("e\ny\n" + readAndGoOn)
	assertInOrder(t, read,
		newsRow, aiReadQuestion+explainNews+"==> To send to emergup-test-ai:\n    emergup's instructions ",
		"\n    The news item "+newsItem+" of emergup-test ",
		"\n    The system (emerge --version) ",
		sendPrompt+"send them\n==> The answer of emergup-test-ai:\n"+aiAnswer,
		aiReadQuestion+"read them\n", newsTitle, goOnQuestion+"go on with the run\n")

	request := ctr.requestSent()
	assert.True(t, strings.HasPrefix(request, "user=tester\n"), "the AI runs as the invoking user: %q",
		request[:min(len(request), 40)])
	assertInOrder(t, request, newsInstructionLine, newsItemPart, newsItemBody,
		"\n## The system (emerge --version)\n\nPortage 3.")

	assert.Contains(t, ctr.runLog(tester, read), aiAnswer, "the answer is in the log")
	assert.Equal(t, newsItem, ctr.newsList("read"), "read at the same question, once explained")
}

// AI-3, AI-9, AI-10: in `emergup news` with Claude Code, e explains the
// unread items and c goes on with the same session in a chat, both as the
// invoking user in the state directory, which news makes; then the items
// can still be left unread.
func TestAI3_TheNewsCommandExplainsThemWithClaudeCode(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	withNewsForTheCommand(ctr)
	withClaudeCode(ctr)

	got := ctr.emergupInput("e\ny\nc\nq\n", "news")
	assert.Equal(t, 0, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
	assertInOrder(t, got.stdout,
		newsRow, claudeNewsQuestion+explainNews+"==> To send to claude:\n",
		"==> Send them to claude? [Y/v/p/i/n/?] send them\n==> The answer of claude:\n"+
			"The compile phase of emergup-test/upgrade-1.2 dies.\n"+
			claudeNewsQuestion+"chat about the news items\n",
		"The chat of the integration tests, in session ",
		claudeNewsQuestion+"quit, leaving them unread\n==> you chose to leave them unread\n")

	calls := ctr.claudeCallsOf()
	require.Len(t, calls, 2, "the request, then the chat")
	assert.Equal(t, "--session-id", calls[0].option)
	assert.Equal(t, "--resume", calls[1].option)
	assert.Equal(t, calls[0].session, calls[1].session, "the chat goes on from the explanation")

	for _, each := range calls {
		assert.Equal(t, tester, each.user)
		assert.Equal(t, testerStateDir, each.dir)
	}

	request := ctr.readAsTester(claudeRequests + calls[0].session)
	assertInOrder(t, request, newsInstructionLine, newsItemPart, newsItemBody)
	assert.Equal(t, newsItem, ctr.newsList("unread"), "left unread")
}
