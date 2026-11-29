// SPDX-License-Identifier: GPL-3.0-or-later

//go:build integration

package integration_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The file the fix of the investigation of the tests makes, and where the
// reports of tester's runs are.
const (
	fixMade     = "/var/tmp/emergup-test-fix"
	testerRuns  = "/home/tester/.local/state/emergup/runs/"
	whereReport = "\n## Where the failure report is\n\n" + testerRuns
)

// AI-4, AI-6, PRIV-6: with Claude Code, i investigates the failed update
// within the limits of the configuration, which the screen says and
// Claude Code's command line carries; what the agent does is shown as it
// does it, a refusal among it; then its diagnosis, and its fix, which runs
// elevated once confirmed; then the failed step's question comes back.
func TestAI4_AFailedStepIsInvestigatedAndItsFixRunsOnceConfirmed(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	withBrokenUpdate(ctr)
	withClaudeCode(ctr)
	withPreparedAnswer(ctr, "testdata/claude-script/investigation.jsonl", "claude-investigation.jsonl")

	got := ctr.emergupInput("y\ni\ny\nr\na\n", "run")
	assert.Equal(t, 1, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)

	assertInOrder(t, got.stdout,
		claudePrompt+"investigate the failure\n==> What claude may do while it investigates:\n"+
			"    read the run directories and their failure reports, and the files of /etc/portage, /var/db/repos, "+
			"/var/db/pkg, /var/log/portage, /var/tmp/portage, /usr/src/linux\n"+
			"    run emerge --pretend *, emerge --info, emerge --version, portageq *, qlist *, qfile *, qdepends *, "+
			"quse *, qsize *, equery *, eix *, eselect profile show, eselect profile list, gcc --version, uname -a, "+
			"df -h, free -h\n"+
			"    not run ps, hostname, who, w, last\n"+
			"    spend at most $1\n"+
			"    anything else it tries is refused, not asked\n"+
			"==> To send to claude:\n",
		"==> Send them to claude? [Y/v/p/i/n/?] send them\n"+
			"==> The investigation of claude:\n"+
			"==> claude reads /etc/portage/make.conf\n"+
			"==> claude may not run cat /home/tester/.ssh/id_ed25519\n"+
			"==> The diagnosis of claude:\n"+
			"    The compile phase of emergup-test/upgrade-1.2 dies: this version does not build.\n"+
			"==> The commands of claude:\n"+
			"    1. as root: touch "+fixMade+"\n"+
			"       Marks, as root, that the fix of the integration tests ran.\n"+
			"==> The notes of claude:\n"+
			"    Mask emergup-test/upgrade-1.2 if it keeps failing.\n"+
			"==> Command 1 of 1, as root: touch "+fixMade+"\n"+
			"==> Run it? [r/s/a/?] run it\n",
		claudePrompt+"end the run\n")
	assert.NotContains(t, got.stdout, "A piece of the investigation", "the agent's text is not shown")

	calls := ctr.claudeCallsOf()
	require.Len(t, calls, 1)
	assert.Equal(t, tester, calls[0].user, "the agent runs as the invoking user")
	assert.Equal(t, "/home/tester/.local/state/emergup", calls[0].dir)

	for _, option := range []string{
		"--tools Read,Grep,Glob,Bash --permission-mode dontAsk --max-budget-usd 1",
		"--add-dir /etc/portage /var/db/repos /var/db/pkg /var/log/portage /var/tmp/portage /usr/src/linux",
		"Bash(emerge --pretend *) Bash(emerge --info)",
		"--disallowedTools Bash(ps) Bash(ps *) Bash(hostname) Bash(hostname *)",
	} {
		assert.Contains(t, calls[0].args, option)
	}

	request := ctr.readAsTester(claudeRequests + calls[0].session)
	assertInOrder(t, request, "Investigate the failure.", "\n## The failure report's summary\n\n",
		whereReport, "/failure\n", "\n## The system (emerge --version)\n\nPortage 3.")

	assert.Equal(t, root, ctr.owner(fixMade), "the fix ran elevated, as the agent says it needs root")
	assert.Regexp(t, ranCommand("sudo touch "+fixMade), ctr.runLog(tester, got.stdout), "the fix is in the log")
	assert.NotContains(t, got.stdout, "Run this step again? [r/s/a/e/c/?]", "i is offered")
}
