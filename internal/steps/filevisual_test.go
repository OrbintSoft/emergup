// SPDX-License-Identifier: GPL-3.0-or-later

package steps_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/runner/runnertest"
	"github.com/OrbintSoft/emergup/internal/ui"
)

// What the step asks about /etc/foo.conf with the graphical tools, and
// says when it cannot offer them.
const (
	graphicalQuestion = "==> What to do with the update of /etc/foo.conf? [P/v/w/k/t/m/g/a/?] "
	noGraphicalTools  = "==> only root can read /etc/foo.conf or its update: the graphical tools are not offered for it\n"
	gview             = "gview"
	gmerge            = "gmerge"
)

// newGraphicalRun returns a run in a graphical session, its graphical
// tools set, where /etc/foo.conf has no base, or merges without conflicts
// when clean.
func newGraphicalRun(t *testing.T, clean bool, keys ...rune) *configFilesRun {
	t.Helper()

	run := newFileUpdatesRun(t, "", "f /etc/foo.conf\n", keys...)
	if clean {
		run = newMergeRun(t, fooArchived, 0, merged, keys...)
	}

	run.environ = map[string]string{displayVariable: ":0"}
	run.cfg.VisualDiffCommand = []string{gview, currentHolder, newHolder}
	run.cfg.VisualMergeCommand = []string{gmerge, outputHolder, currentHolder, newHolder, baseHolder}

	return run
}

// graphical is a graphical tool run as the invoking user, attached to the
// terminal.
func graphical(args ...string) runner.Command {
	return runner.Command{Args: args, Mode: runner.Terminal, Root: false}
}

func TestFileUpdatesOffersTheGraphicalToolsInAGraphicalSession(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		clean    bool
		environ  map[string]string
		diff     bool
		merge    bool
		question string
	}{
		{"both", false, map[string]string{displayVariable: ":0"}, true, true, graphicalQuestion},
		{"wayland", false, map[string]string{"WAYLAND_DISPLAY": "wayland-0"}, true, true, graphicalQuestion},
		{
			"a merge without conflicts", true,
			map[string]string{displayVariable: ":0"},
			true, true,
			"==> What to do with the update of /etc/foo.conf? [M/g/v/w/k/t/p/a/?] ",
		},
		{
			"only the diff", false,
			map[string]string{displayVariable: ":0"},
			true, false,
			"==> What to do with the update of /etc/foo.conf? [P/v/w/k/t/m/a/?] ",
		},
		{
			"only the merge", false,
			map[string]string{displayVariable: ":0"},
			false, true,
			"==> What to do with the update of /etc/foo.conf? [P/v/k/t/m/g/a/?] ",
		},
		{"no graphical session", false, nil, true, true, fooQuestion},
		{"an empty display", false, map[string]string{displayVariable: "", "WAYLAND_DISPLAY": ""}, true, true, fooQuestion},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := newGraphicalRun(t, tt.clean, 'p')
			run.environ = tt.environ

			if !tt.diff {
				run.cfg.VisualDiffCommand = []string{}
			}

			if !tt.merge {
				run.cfg.VisualMergeCommand = []string{}
			}

			run.step(t).Run(t.Context(), run.env())
			assert.Contains(t, run.out.String(), tt.question+"postpone it\n")
			assert.NotContains(t, run.out.String(), noGraphicalTools)
		})
	}
}

func TestFileUpdatesShowsTheDifferencesInTheGraphicalTool(t *testing.T) {
	t.Parallel()

	run := newGraphicalRun(t, false, 'w', 'p')

	run.step(t).Run(t.Context(), run.env())
	assert.Equal(t, fooRow+graphicalQuestion+"view them in the graphical tool\n"+graphicalQuestion+"postpone it\n",
		run.out.String())
	assert.Equal(t, append(searches(fooConf), graphical(gview, fooConf, fooNewest)), plain(run.runner.Commands()),
		"as the user")
}

func TestFileUpdatesGivesTheGraphicalDiffACopyOfTheBase(t *testing.T) {
	t.Parallel()

	run := newGraphicalRun(t, true, 'w', 'p')
	run.cfg.VisualDiffCommand = []string{gview, "{base}", newHolder}
	run.runner.Script(answer(0, "base\n"))

	run.step(t).Run(t.Context(), run.env())
	assert.Equal(t, []runner.Command{
		read(true, fooArchived), write(false, userBase), graphical(gview, userBase, fooNewest),
	}, plain(run.runner.Commands())[5:])
}

func TestFileUpdatesSaysWhenTheGraphicalDiffFails(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		answer runnertest.Answer
		notice string
	}{
		{"exits with 2", answer(2, ""), "gview exited with status 2"},
		{"cannot start", runnertest.Answer{Err: errCannotStart}, errCannotStart.Error()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := newGraphicalRun(t, false, 'w', 'p')
			run.runner.Script(tt.answer)

			run.step(t).Run(t.Context(), run.env())
			assert.Contains(t, run.out.String(),
				graphicalQuestion+"view them in the graphical tool\n==> "+tt.notice+"\n"+graphicalQuestion+"postpone it\n")
		})
	}
}

func TestFileUpdatesFailsWhenTheBaseOfTheGraphicalDiffCannotBeRead(t *testing.T) {
	t.Parallel()

	run := newGraphicalRun(t, true, 'w')
	run.cfg.VisualDiffCommand = []string{gview, "{base}", newHolder}
	run.runner.Script(answer(1, ""))

	outcome := run.step(t).Run(t.Context(), run.env())
	assert.Equal(t, pipeline.Fail("cat exited with status 1"), outcome)
}

func TestFileUpdatesMergesInTheGraphicalTool(t *testing.T) {
	t.Parallel()

	run := newGraphicalRun(t, true, 'g', 'y')
	run.runner.Script(answer(0, ""), answer(0, "base\n"), answer(0, ""), answer(0, ""), answer(1, ""),
		answer(0, merged))

	outcome := run.step(t).Run(t.Context(), run.env())
	assert.Equal(t, pipeline.Succeeded, outcome.Status)
	assert.Contains(t, run.out.String(), "==> What to do with the update of /etc/foo.conf? [M/g/v/w/k/t/p/a/?] "+
		"merge them in the graphical tool\n"+installQuestion+"install it\n")
	assert.Equal(t, append(searches(fooConf),
		merge3(fooArchived), write(false, userMerge), read(true, fooArchived), write(false, userBase),
		graphical(gmerge, userMerge, fooConf, fooNewest, userBase), diff(false, userMerge), read(false, userMerge),
		mkdirBackups, backupFoo, mkdirArchive, archiveFoo, putMerge, takeFoo, removeFooOlder,
	), plain(run.runner.Commands()), "the graphical tool opens even a merge without conflicts")
	assert.Equal(t, []pipeline.Note{{Text: mergedNote, Rows: []string{fooConf}}}, outcome.Notes)
}

func TestFileUpdatesGoesBackWhenTheGraphicalMergeFails(t *testing.T) {
	t.Parallel()

	run := newGraphicalRun(t, false, 'g', 'p')
	run.runner.Script(answer(0, ""), answer(2, ""))

	outcome := run.step(t).Run(t.Context(), run.env())
	assert.Equal(t, pipeline.Skipped, outcome.Status)
	assert.Contains(t, run.out.String(),
		graphicalQuestion+"merge them in the graphical tool\n==> gmerge exited with status 2\n"+graphicalQuestion)
}

func TestFileUpdatesSaysWhyAFileOnlyRootCanReadHasNoGraphicalTool(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		environ map[string]string
		set     bool
		notice  bool
	}{
		{"in a graphical session", map[string]string{displayVariable: ":0"}, true, true},
		{"without a graphical session", nil, true, false},
		{"without graphical tools", map[string]string{displayVariable: ":0"}, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := newGraphicalRun(t, false, 'p')
			run.environ = tt.environ
			run.unreadable = []string{fooConf}
			run.runner.Script(answer(1, ""))

			if !tt.set {
				run.cfg.VisualDiffCommand, run.cfg.VisualMergeCommand = []string{}, []string{}
			}

			run.step(t).Run(t.Context(), run.env())

			want := fooRow + fooQuestion + "postpone it\n"
			if tt.notice {
				want = fooRow + noGraphicalTools + fooQuestion + "postpone it\n"
			}

			assert.Equal(t, want, run.out.String())
		})
	}
}

func TestFileUpdatesOffersNoGraphicalToolWithoutARunDirectory(t *testing.T) {
	t.Parallel()

	run := newGraphicalRun(t, false, ui.KeyEnter)
	run.runDir = ""

	run.step(t).Run(t.Context(), run.env())
	assert.Contains(t, run.out.String(), fooQuestion)
}
