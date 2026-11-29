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
		aiReadQuestion+"read them\n", newsTitle, aiGoOnQuestion+"go on with the run\n")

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

// Where the prepared answers of the tests go in the container, the files their
// commands make, and the questions and lines about them.
const (
	proposals          = "/usr/local/share/emergup-test"
	rootAction         = "/var/tmp/emergup-test-news-root"
	userAction         = "/tmp/emergup-test-news-user"
	claudeAction       = "/tmp/emergup-test-claude-action"
	proposingLine      = "Answer with one JSON object and nothing else"
	aiGoOnQuestion     = "==> Go on with the run? [Y/a/e/d/?] "
	claudeGoOnQuestion = "==> Go on with the run? [Y/a/e/c/d/?] "
	proposeCommands    = "propose the commands the news items ask for\n"
	runItPrompt        = "==> Run it? [r/s/a/?] "
)

// withPreparedAnswer installs source, a file of testdata, as name among
// the prepared answers, which the AI of the tests or its Claude Code gives
// a request for commands, or an investigation, with.
func withPreparedAnswer(ctr *container, source, name string) {
	ctr.t.Helper()

	ctr.root("mkdir", "-p", proposals)
	ctr.install(source, proposals+"/"+name)
}

// AI-7, AI-6, PRIV-6: once the news are read, d asks the AI for the
// commands they need; emergup shows the list and the notes, then asks
// about each command with no usual answer: Enter runs nothing; the one the
// AI says needs root runs elevated, the other as the invoking user; then
// the question comes back, and the run goes on.
func TestAI7_TheCommandsTheNewsAskForRunOnlyOnceConfirmed(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	withNews(ctr)
	withTheAI(ctr)
	withPreparedAnswer(ctr, "testdata/ai-script/proposal.json", "proposal.json")

	// Read them, ask for the commands, send the request, Enter at the first
	// command, run both, go on with the run.
	got := ctr.emergupRun(strings.Join([]string{"r", "d", "y", "", "r", "r", "y"}, "\n") + "\n")
	assertInOrder(t, got,
		aiReadQuestion+"read them\n",
		aiGoOnQuestion+proposeCommands+"==> To send to emergup-test-ai:\n    emergup's instructions ",
		sendPrompt+"send them\n==> Waiting for the commands of emergup-test-ai.\n"+
			"==> The commands of emergup-test-ai:\n"+
			"    1. as root: touch "+rootAction+"\n"+
			"       Marks, as root, that the news item of the test repository was acted on.\n"+
			"    2. touch "+userAction+"\n"+
			"       Marks, as the invoking user, that the news item was acted on.\n"+
			"==> The notes of emergup-test-ai:\n"+
			"    Nothing to do after the update: the news item of the test repository asks for nothing.\n"+
			"==> Command 1 of 2, as root: touch "+rootAction+"\n"+
			runItPrompt+"\n==> Not an answer: press one of the keys in brackets, or ? for the list.\n"+
			runItPrompt+"run it\n"+
			"==> Command 2 of 2: touch "+userAction+"\n"+
			runItPrompt+"run it\n"+
			aiGoOnQuestion+"go on with the run\n",
		"==> news succeeded in ")

	request := ctr.requestSent()
	assertInOrder(t, request, "user=tester\n", proposingLine, newsItemPart, newsItemBody,
		"\n## The system (emerge --version)\n\nPortage 3.")

	assert.Equal(t, root, ctr.owner(rootAction), "run elevated, as the AI says it needs root")
	assert.Equal(t, tester, ctr.owner(userAction), "run as the invoking user")
	assert.Regexp(t, ranCommand("sudo touch "+rootAction), ctr.runLog(tester, got), "the commands are in the log")
}

// AI-7, AI-9: with Claude Code, d goes on with the session of the
// explanation at the same question; the pieces of its answer are not
// shown, its proposal is; a command skipped does not run.
func TestAI7_ClaudeCodeProposesInTheSessionOfTheQuestion(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	withNews(ctr)
	withClaudeCode(ctr)
	withPreparedAnswer(ctr, "testdata/claude-script/proposal.jsonl", "claude-proposal.jsonl")

	got := ctr.emergupRun("r\ne\ny\nd\ny\ns\ny\n")
	assertInOrder(t, got,
		claudeGoOnQuestion+"explain the news items\n",
		claudeGoOnQuestion+proposeCommands,
		"==> Waiting for the commands of claude.\n==> The commands of claude:\n"+
			"    1. touch "+claudeAction+"\n"+
			"       Marks that the command Claude Code proposed ran.\n"+
			"==> Command 1 of 1: touch "+claudeAction+"\n"+
			runItPrompt+"skip it\n"+
			claudeGoOnQuestion+"go on with the run\n")
	assert.NotContains(t, got, "A piece of the proposal", "the answer is read, not shown")
	assert.NotContains(t, got, "The notes of claude", "no notes")
	assert.False(t, ctr.exists(claudeAction), "skipped")

	calls := ctr.claudeCallsOf()
	require.Len(t, calls, 2, "the explanation, then the request for commands")
	assert.Equal(t, "--session-id", calls[0].option)
	assert.Equal(t, "--resume", calls[1].option)
	assert.Equal(t, calls[0].session, calls[1].session, "one conversation for the question")

	request := ctr.readAsTester(claudeRequests + calls[1].session)
	assertInOrder(t, request, proposingLine, newsItemPart)
}
