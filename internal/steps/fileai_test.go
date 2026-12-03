// SPDX-License-Identifier: GPL-3.0-or-later

package steps_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/OrbintSoft/emergup/internal/ai"
	"github.com/OrbintSoft/emergup/internal/config"
	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/runner/runnertest"
	"github.com/OrbintSoft/emergup/internal/ui"
)

// What the step asks about /etc/foo.conf with AI on, and what it sends.
const (
	aiQuestion  = "==> What to do with the update of /etc/foo.conf? [P/v/k/t/m/a/e/d/?] "
	sendIt      = "y"
	theOwner    = "app-misc/foo-1.1\n\t/etc/foo.conf\n"
	aMergeOfAI  = `{"file": "ai merged\n", "notes": "Kept yours."}`
	mergedByAI  = "ai merged\n"
	noAIActions = "==> only root can read /etc/foo.conf or its update: the AI actions are not offered for it\n"
)

// owners is the query of the package that owns /etc/foo.conf.
//
//nolint:gochecknoglobals // The query every request makes.
var owners = runner.Command{
	Args: []string{portageq, ownersQuery, "/", fooConf}, Mode: runner.Query, Root: false,
}

// newAIRun returns a run of the emergup mode with the command backend of
// the tests, ask-ai, answering answer.
func newAIRun(t *testing.T, answer string, keys ...rune) *configFilesRun {
	t.Helper()

	run := newFileUpdatesRun(t, "", "f /etc/foo.conf\n", keys...)
	run.backend = ai.Command{Runner: &run.ai, Args: []string{askAI}}
	run.ai.Script(runnertest.Answer{Result: runner.Result{Output: []byte(answer)}})

	return run
}

func TestFileUpdatesOffersTheAIActions(t *testing.T) {
	t.Parallel()

	run := newAIRun(t, "", 'p')

	run.step(t).Run(t.Context(), run.env())
	assert.Equal(t, fooRow+aiQuestion+"postpone it\n", run.out.String())
}

func TestFileUpdatesExplainsTheUpdate(t *testing.T) {
	t.Parallel()

	run := newAIRun(t, "It renames an option.\n", 'e', 'y', 'p')
	run.runner.Script(answer(0, theOwner))

	run.step(t).Run(t.Context(), run.env())
	assert.Contains(t, run.out.String(), aiQuestion+"explain the update\n")
	assert.Contains(t, run.out.String(), aiQuestion+"postpone it\n", "the question comes back")
	assert.Equal(t, append(searches(fooConf), owners), plain(run.runner.Commands()))

	require.Len(t, run.ai.Inputs(), 1)
	sent := run.ai.Inputs()[0]
	assert.Contains(t, sent, "what the package changed")
	assert.Contains(t, sent, "\n## The file\n\n/etc/foo.conf, of app-misc/foo-1.1\n")
	assert.Contains(t, sent, "\n## The file as it is\n\nold\n")
	assert.Contains(t, sent, "\n## The new version\n\nnew\n")
	assert.NotContains(t, sent, "## The base", "there is none")
	assert.True(t, strings.HasSuffix(sent, "\n## "+aProfile().Title+"\n\n"+aProfile().Text))
}

func TestFileUpdatesSendsTheBaseAndTheMerge(t *testing.T) {
	t.Parallel()

	run := newMergeRun(t, fooArchived, 1, twoConflicts, 'e', 'y', 'p')
	run.backend = ai.Command{Runner: &run.ai, Args: []string{askAI}}
	run.runner.Script(answer(1, ""), answer(0, "the base\n"))

	run.step(t).Run(t.Context(), run.env())
	assert.Equal(t, append(searches(fooConf), merge3(fooArchived), owners, read(true, fooArchived)),
		plain(run.runner.Commands()), "the base read as root")

	require.Len(t, run.ai.Inputs(), 1)
	sent := run.ai.Inputs()[0]
	assert.Contains(t, sent, "\n## The file\n\n/etc/foo.conf, of a package emergup could not tell\n")
	assert.Contains(t, sent, "\n## The base\n\nthe base\n")
	assert.Contains(t, sent, "\n## Their merge from the base, its conflicts marked\n\n"+twoConflicts)
}

func TestFileUpdatesSaysWhenTheBaseCannotBeRead(t *testing.T) {
	t.Parallel()

	run := newMergeRun(t, fooArchived, 0, merged, 'e', 'y', 'p')
	run.backend = ai.Command{Runner: &run.ai, Args: []string{askAI}}
	run.runner.Script(answer(0, theOwner), answer(1, ""))

	run.step(t).Run(t.Context(), run.env())
	require.Len(t, run.ai.Inputs(), 1)
	assert.Contains(t, run.ai.Inputs()[0], "\n## The base\n\n(emergup could not read it)\n")
	assert.Contains(t, run.ai.Inputs()[0], "\n## Their merge from the base, without conflicts\n\n"+merged)
}

func TestFileUpdatesGathersTheMaterialOnce(t *testing.T) {
	t.Parallel()

	run := newAIRun(t, "First.\n", 'e', 'y', 'e', 'y', 'p')
	run.runner.Script(answer(0, theOwner))

	run.step(t).Run(t.Context(), run.env())
	assert.Len(t, run.ai.Inputs(), 2)
	assert.Equal(t, append(searches(fooConf), owners), plain(run.runner.Commands()), "the owner asked once")
}

func TestFileUpdatesInstallsTheMergeOfTheAI(t *testing.T) {
	t.Parallel()

	run := newAIRun(t, aMergeOfAI, 'd', 'y', 'y')
	run.runner.Script(answer(0, theOwner), answer(0, ""), answer(1, ""), answer(0, mergedByAI))

	outcome := run.step(t).Run(t.Context(), run.env())
	assert.Equal(t, pipeline.Outcome{Status: pipeline.Succeeded, Reason: "", Notes: []pipeline.Note{
		{Text: mergedNote, Rows: []string{fooConf}},
	}}, outcome)
	assert.Contains(t, run.ai.Inputs()[0], `{"file": "the whole merged file`)
	assert.True(t, strings.HasSuffix(run.out.String(), "==> How ask-ai merged them:\n    Kept yours.\n"+
		installQuestion+"install it\n"+
		"==> merged /etc/foo.conf with its update; the old file is in "+backupRun+"/etc/foo.conf\n"), run.out.String())
	assert.Equal(t, append(searches(fooConf),
		owners, write(false, userMerge), diff(false, userMerge), read(false, userMerge),
		mkdirBackups, backupFoo, mkdirArchive, archiveFoo, putMerge, takeFoo, removeFooOlder,
	), plain(run.runner.Commands()), "the question is answered")
	assert.Equal(t, mergedByAI, run.runner.Inputs()[5], "the AI's merge written")
	assert.Equal(t, mergedByAI, run.runner.Inputs()[12], "and installed")
}

func TestFileUpdatesGoesBackWhenTheMergeOfTheAIIsNotInstalled(t *testing.T) {
	t.Parallel()

	run := newAIRun(t, aMergeOfAI, 'd', 'y', 'n', 'p')

	outcome := run.step(t).Run(t.Context(), run.env())
	assert.Equal(t, pipeline.Skipped, outcome.Status)
	assert.True(t, strings.HasSuffix(run.out.String(), installQuestion+"go back to the file\n"+
		aiQuestion+"postpone it\n"), run.out.String())
}

func TestFileUpdatesStopsAtTheInstallQuestionOfTheAI(t *testing.T) {
	t.Parallel()

	run := newAIRun(t, aMergeOfAI, 'd', 'y')

	outcome := run.step(t).Run(t.Context(), run.env())
	assert.Equal(t, pipeline.Abort("you aborted the run"), outcome)
}

func TestFileUpdatesFailsWhenTheMergeOfTheAICannotBeInstalled(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		keys    []rune
		answers []runnertest.Answer
		want    string
	}{
		{
			"written",
			[]rune{'d', 'y'},
			[]runnertest.Answer{answer(0, theOwner), answer(1, "")},
			"install exited with status 1",
		},
		{"installed", []rune{'d', 'y', 'y'}, []runnertest.Answer{
			answer(0, theOwner), answer(0, ""), answer(1, ""), answer(0, mergedByAI), answer(0, ""), answer(0, ""),
			answer(0, ""), answer(0, ""), answer(0, ""), answer(1, ""),
		}, "mv exited with status 1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := newAIRun(t, aMergeOfAI, tt.keys...)
			run.runner.Script(tt.answers...)

			outcome := run.step(t).Run(t.Context(), run.env())
			assert.Equal(t, pipeline.Fail(tt.want), outcome)
		})
	}
}

func TestFileUpdatesInvestigatesTheUpdate(t *testing.T) {
	t.Parallel()

	run := newFileUpdatesRun(t, "", "f /etc/foo.conf\n", 'i', 'y', 'p')
	run.backend = ai.ClaudeCode{
		Runner: &run.ai, Args: []string{"claude"}, Dir: "/home/tester/.local/state/emergup",
		Printer: ui.Printer{Out: &run.out, Colors: config.Default().Colors, Color: false, Log: nil},
	}
	run.limits = ai.Limits{
		Directories: []string{"/var/db/repos"}, Commands: nil, DeniedCommands: nil, Budget: 1, Tokens: 0,
	}

	run.step(t).Run(t.Context(), run.env())
	assert.Contains(t, run.out.String(),
		"==> What to do with the update of /etc/foo.conf? [P/v/k/t/m/a/e/i/c/d/?] investigate the update\n")

	require.Len(t, run.ai.Commands(), 1)
	assert.Contains(t, run.ai.Commands()[0].Args, "--add-dir")
	assert.Contains(t, run.ai.Commands()[0].Args, "/var/db/repos", "within the limits of the configuration")
	assert.Contains(t, run.ai.Inputs()[0], "Investigate why the package changed the file")
}

func TestFileUpdatesOffersNoAIActionForAFileOnlyRootCanRead(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		graphical bool
		yes       bool
		notice    string
	}{
		{"the AI alone", false, false, noAIActions},
		{
			"with the graphical tools", true, false,
			"==> only root can read /etc/foo.conf or its update: the graphical tools and the AI actions are not " +
				"offered for it\n",
		},
		{"under --yes", false, true, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := newAIRun(t, "", 'p')
			run.unreadable = []string{fooConf}
			run.yes = tt.yes
			run.keys.silent = tt.yes
			run.runner.Script(answer(1, ""))

			if tt.graphical {
				run.environ = map[string]string{displayVariable: ":0"}
				run.cfg.VisualDiffCommand = []string{gview, currentHolder, newHolder}
			}

			run.step(t).Run(t.Context(), run.env())

			want := fooRow + tt.notice + fooQuestion + "postpone it\n"
			if tt.yes {
				want = fooRow + fooQuestion + "postpone it (--yes)\n"
			}

			assert.Equal(t, want, run.out.String())
			assert.Empty(t, run.ai.Commands(), "nothing sent")
		})
	}
}
