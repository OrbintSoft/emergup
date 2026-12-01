// SPDX-License-Identifier: GPL-3.0-or-later

package steps_test

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/OrbintSoft/emergup/internal/config"
	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/runner/runnertest"
	"github.com/OrbintSoft/emergup/internal/ui"
)

// Where the emergup mode keeps its backups, for a run at now, and its
// archive of the bases.
const (
	backupRun           = "/var/lib/emergup/config-backups/2026-11-24T10-12-00"
	runDir              = "/home/tester/.local/state/emergup/runs/2026-11-24T10-12-00"
	archiveDir          = "/var/lib/emergup/config-archive"
	dispatchConfArchive = "/etc/config-archive"
	fooConf             = "/etc/foo.conf"
	fooOlder            = "/etc/._cfg0000_foo.conf"
	fooNewest           = "/etc/._cfg0001_foo.conf"
	barConf             = "/etc/conf.d/bar"
	barUpdate           = "/etc/conf.d/._cfg0000_bar"
	fooQuestion         = "==> What to do with the update of /etc/foo.conf? [P/v/k/t/m/a/?] "
	fooRow              = "    /etc/foo.conf  2 updates, no base\n"
	postponed           = "every update is postponed"
	onePostponed        = "1 configuration file has its update postponed:"
	missingFile         = "missing"
)

// The changes the emergup mode makes as root.
var (
	//nolint:gochecknoglobals // The run's backup directory, made once.
	mkdirBackups = elevated("mkdir", "--parents", "--mode=0700", backupRun)
	//nolint:gochecknoglobals // The archive, made once.
	mkdirArchive = elevated("mkdir", "--parents", "--mode=0700", archiveDir)
	//nolint:gochecknoglobals // The backup of /etc/foo.conf.
	backupFoo = elevated("cp", "--archive", "--parents", "--", fooConf, backupRun)
	//nolint:gochecknoglobals // The newest update of /etc/foo.conf archived as its base.
	archiveFoo = elevated("install", "-D", "--mode=0600", "--", fooNewest, archiveDir+fooConf)
	//nolint:gochecknoglobals // The newest update put in place of /etc/foo.conf.
	takeFoo = elevated("mv", "--no-target-directory", "--", fooNewest, fooConf)
	//nolint:gochecknoglobals // The older update removed.
	removeFooOlder = elevated("rm", "--", fooOlder)
	//nolint:gochecknoglobals // Both updates removed.
	removeFooUpdates = elevated("rm", "--", fooOlder, fooNewest)
)

// elevated is a change made as root, its output shown and logged.
func elevated(args ...string) runner.Command {
	return runner.Command{Args: args, Mode: runner.Stream, Root: true}
}

// kindsOf is the read-only query, as root, of the kind of each file and of
// its bases in the two archives.
func kindsOf(files ...string) runner.Command {
	args := make([]string, 0, 1+3*len(files)+4)

	args = append(args, findProgram)
	for _, file := range files {
		args = append(args, file, archiveDir+file, dispatchConfArchive+file+".dist")
	}

	args = append(args, "-maxdepth", "0", "-printf", "%y %p\n")

	return runner.Command{Args: args, Mode: runner.Capture, Root: true}
}

// compare is the comparison, as root, of a file with its newest update.
func compare(file, update string) runner.Command {
	return runner.Command{Args: []string{"cmp", "--silent", "--", file, update}, Mode: runner.Capture, Root: true}
}

// diff is the configured diff command on /etc/foo.conf and update, its
// newest update or a merge, attached to the terminal.
func diff(root bool, update string) runner.Command {
	return runner.Command{
		Args: []string{"diff", "--unified", "--color=auto", fooConf, update}, Mode: runner.Terminal, Root: root,
	}
}

// answer is what a command answers: its exit status and output.
func answer(code int, output string) runnertest.Answer {
	return runnertest.Answer{Result: runner.Result{ExitCode: code, Output: []byte(output)}}
}

// newFileUpdatesRun returns a run in the emergup mode where /etc/foo.conf
// has two updates that differ from it, and the user can read both; found
// adds the updates find prints, kinds what the query of their kinds
// answers.
func newFileUpdatesRun(t *testing.T, found, kinds string, keys ...rune) *configFilesRun {
	t.Helper()

	run := newConfigFilesRun(t, keys...)
	run.cfg.Mode = config.FileUpdatesEmergup
	run.runDir = runDir
	run.files = map[string]string{
		"etc/foo.conf":             "old\n",
		"etc/._cfg0000_foo.conf":   "older\n",
		"etc/._cfg0001_foo.conf":   "new\n",
		"etc/conf.d/bar":           "bar\n",
		"etc/conf.d/._cfg0000_bar": "bar\n",
	}
	run.runner = runnertest.Fake{}
	run.runner.Script(protectedAnswers(fooOlder+"\n"+fooNewest+"\n"+found, "")...)
	run.runner.Script(answer(0, kinds))

	return run
}

// searches are the commands that find the updates of /etc/foo.conf and
// the kinds of files.
func searches(files ...string) []runner.Command {
	return []runner.Command{queryProtected, findInDirs, findNextToFiles, kindsOf(files...)}
}

func TestFileUpdatesTakesTheNewVersion(t *testing.T) {
	t.Parallel()

	run := newFileUpdatesRun(t, "", "f /etc/foo.conf\n", 't')

	outcome := run.step(t).Run(t.Context(), run.env())
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, fooRow+fooQuestion+"take the new one\n"+
		"==> took the update of /etc/foo.conf; the old file is in "+backupRun+"/etc/foo.conf\n", run.out.String())
	assert.Equal(t, append(searches(fooConf),
		mkdirBackups, backupFoo, mkdirArchive, archiveFoo, takeFoo, removeFooOlder,
	), run.runner.Commands(), "backed up, archived, replaced, the older update removed, all as root")
}

func TestFileUpdatesKeepsTheCurrentFile(t *testing.T) {
	t.Parallel()

	run := newFileUpdatesRun(t, "", "f /etc/foo.conf\n", 'k')

	outcome := run.step(t).Run(t.Context(), run.env())
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, fooRow+fooQuestion+"keep the current file\n"+
		"==> kept /etc/foo.conf and removed its updates\n", run.out.String())
	assert.Equal(t, append(searches(fooConf), mkdirArchive, archiveFoo, removeFooUpdates), run.runner.Commands(),
		"the newest update archived as the base, then every update removed")
}

func TestFileUpdatesPostpones(t *testing.T) {
	t.Parallel()

	for _, key := range []rune{ui.KeyEnter, 'p'} {
		t.Run(string(key), func(t *testing.T) {
			t.Parallel()

			run := newFileUpdatesRun(t, "", "f /etc/foo.conf\n", key)

			outcome := run.step(t).Run(t.Context(), run.env())
			assert.Equal(t, pipeline.Outcome{Status: pipeline.Skipped, Reason: postponed, Notes: []pipeline.Note{
				{Text: onePostponed, Rows: []string{fooConf}},
			}}, outcome)
			assert.Equal(t, fooRow+fooQuestion+"postpone it\n", run.out.String())
			assert.Equal(t, searches(fooConf), run.runner.Commands(), "nothing changes")
		})
	}
}

func TestFileUpdatesShowsTheDifferences(t *testing.T) {
	t.Parallel()

	run := newFileUpdatesRun(t, "", "f /etc/foo.conf\n", 'v', 'p')
	run.runner.Script(answer(1, ""))

	outcome := run.step(t).Run(t.Context(), run.env())
	assert.Equal(t, pipeline.Skipped, outcome.Status)
	assert.Equal(t, fooRow+fooQuestion+"view the differences\n"+fooQuestion+"postpone it\n", run.out.String(),
		"diff's status 1, files that differ, is no failure")
	assert.Equal(t, append(searches(fooConf), diff(false, fooNewest)), run.runner.Commands(),
		"as the user, who can read both files")
}

func TestFileUpdatesSaysWhenTheDiffFails(t *testing.T) {
	t.Parallel()

	run := newFileUpdatesRun(t, "", "f /etc/foo.conf\n", 'v', 'p')
	run.runner.Script(answer(2, ""))

	run.step(t).Run(t.Context(), run.env())
	assert.Equal(t, fooRow+fooQuestion+"view the differences\n==> diff exited with status 2\n"+
		fooQuestion+"postpone it\n", run.out.String())
}

func TestFileUpdatesSaysWhenTheDiffCannotStart(t *testing.T) {
	t.Parallel()

	run := newFileUpdatesRun(t, "", "f /etc/foo.conf\n", 'v', 'p')
	run.runner.Script(runnertest.Answer{Err: errCannotStart})

	run.step(t).Run(t.Context(), run.env())
	assert.Equal(t, fooRow+fooQuestion+"view the differences\n==> exec: no such file\n"+fooQuestion+"postpone it\n",
		run.out.String())
}

func TestFileUpdatesUsesRootForAFileTheUserCannotRead(t *testing.T) {
	t.Parallel()

	run := newFileUpdatesRun(t, "", "f /etc/foo.conf\n", 'v', 'p')
	run.unreadable = []string{fooNewest}
	run.runner.Script(answer(1, ""), answer(1, ""))

	run.step(t).Run(t.Context(), run.env())
	assert.Equal(t, append(searches(fooConf), compare(fooConf, fooNewest), diff(true, fooNewest)),
		run.runner.Commands(), "compared and shown as root")
}

func TestFileUpdatesRemovesAnUpdateIdenticalToItsFile(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		unreadable []string
		compared   []runner.Command
	}{
		{"read by the user", nil, nil},
		{"compared as root", []string{barConf}, []runner.Command{compare(barConf, barUpdate)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := newFileUpdatesRun(t, barUpdate+"\n", "f /etc/conf.d/bar\nf /etc/foo.conf\n", 'p')
			run.unreadable = tt.unreadable
			run.runner.Script(answer(0, ""))

			outcome := run.step(t).Run(t.Context(), run.env())
			assert.Equal(t, pipeline.Succeeded, outcome.Status, "a file is settled")
			assert.Equal(t, "    /etc/conf.d/bar  identical to its update: removed\n"+
				"    /etc/foo.conf    2 updates, no base\n"+fooQuestion+"postpone it\n", run.out.String(),
				"no question about it")

			want := append(searches(barConf, fooConf), tt.compared...)
			want = append(want, mkdirArchive,
				elevated("install", "-D", "--mode=0600", "--", barUpdate, archiveDir+barConf),
				elevated("rm", "--", barUpdate))
			assert.Equal(t, want, run.runner.Commands())
		})
	}
}

func TestFileUpdatesPostponesWhatItCannotReplace(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		kinds string
		row   string
	}{
		{"a symbolic link", "l /etc/foo.conf\n", "a symbolic link"},
		{"a directory", "d /etc/foo.conf\n", "not a regular file"},
		{"a missing file", "", missingFile},
		{"an answer of find it cannot read", "fx /etc/foo.conf\n", missingFile},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := newFileUpdatesRun(t, "", tt.kinds)
			run.keys.silent = true

			outcome := run.step(t).Run(t.Context(), run.env())
			assert.Equal(t, pipeline.Outcome{Status: pipeline.Skipped, Reason: postponed, Notes: []pipeline.Note{
				{Text: onePostponed, Rows: []string{fooConf + " (" + tt.row + ")"}},
			}}, outcome)
			assert.Equal(t, "    /etc/foo.conf  "+tt.row+": postponed\n", run.out.String(), "no question")
			assert.Equal(t, searches(fooConf), run.runner.Commands(), "nothing changes")
		})
	}
}

func TestFileUpdatesShowsAFilePostponedInTheColourOfASkip(t *testing.T) {
	t.Parallel()

	run := newFileUpdatesRun(t, "", "l /etc/foo.conf\n")
	run.keys.silent = true
	run.color = true

	var want bytes.Buffer

	ui.Printer{Out: &want, Colors: config.Default().Colors, Color: true, Log: nil}.
		Row(ui.KindSkip, "/etc/foo.conf  a symbolic link: postponed")

	run.step(t).Run(t.Context(), run.env())
	assert.Equal(t, want.String(), run.out.String())
}

func TestFileUpdatesSettlesEachFileInTurn(t *testing.T) {
	t.Parallel()

	run := newFileUpdatesRun(t, barUpdate+"\n", "f /etc/conf.d/bar\nf /etc/foo.conf\n", 'k', 't', 't')
	run.files["etc/conf.d/._cfg0000_bar"] = "new bar\n"

	outcome := run.step(t).Run(t.Context(), run.env())
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, "    /etc/conf.d/bar  1 update, no base\n    /etc/foo.conf    2 updates, no base\n"+
		"==> What to do with the update of /etc/conf.d/bar? [P/v/k/t/m/a/?] keep the current file\n"+
		"==> kept /etc/conf.d/bar and removed its update\n"+
		fooQuestion+"take the new one\n"+
		"==> took the update of /etc/foo.conf; the old file is in "+backupRun+"/etc/foo.conf\n", run.out.String())
	assert.Equal(t, append(searches(barConf, fooConf),
		mkdirArchive, elevated("install", "-D", "--mode=0600", "--", barUpdate, archiveDir+barConf),
		elevated("rm", "--", barUpdate),
		mkdirBackups, backupFoo, archiveFoo, takeFoo, removeFooOlder,
	), run.runner.Commands(), "each directory made once")
}

func TestFileUpdatesTakesTheOnlyUpdate(t *testing.T) {
	t.Parallel()

	run := newFileUpdatesRun(t, barUpdate+"\n", "f /etc/conf.d/bar\nf /etc/foo.conf\n", 't', 'p')
	run.files["etc/conf.d/._cfg0000_bar"] = "new bar\n"

	run.step(t).Run(t.Context(), run.env())
	assert.Equal(t, append(searches(barConf, fooConf),
		elevated("mkdir", "--parents", "--mode=0700", backupRun),
		elevated("cp", "--archive", "--parents", "--", barConf, backupRun),
		mkdirArchive, elevated("install", "-D", "--mode=0600", "--", barUpdate, archiveDir+barConf),
		elevated("mv", "--no-target-directory", "--", barUpdate, barConf),
	), run.runner.Commands(), "no other update to remove")
}

func TestFileUpdatesAsksAboutTheNewestUpdate(t *testing.T) {
	t.Parallel()

	run := newFileUpdatesRun(t, "", "", 'k')
	run.runner = runnertest.Fake{}
	run.runner.Script(protectedAnswers(fooNewest+"\n"+fooOlder+"\n"+fooNewest+"\n", "")...)
	run.runner.Script(answer(0, "f /etc/foo.conf\n"))

	run.step(t).Run(t.Context(), run.env())
	assert.Equal(t, append(searches(fooConf), mkdirArchive, archiveFoo, removeFooUpdates), run.runner.Commands(),
		"the updates in the order of their numbers, each once")
}

func TestFileUpdatesWithYesPostponesAllButTheIdenticalUpdates(t *testing.T) {
	t.Parallel()

	run := newFileUpdatesRun(t, barUpdate+"\n", "f /etc/conf.d/bar\nf /etc/foo.conf\n")
	run.yes = true
	run.keys.silent = true

	outcome := run.step(t).Run(t.Context(), run.env())
	assert.Equal(t, pipeline.Outcome{Status: pipeline.Succeeded, Reason: "", Notes: []pipeline.Note{
		{Text: onePostponed, Rows: []string{fooConf}},
	}}, outcome)
	assert.Contains(t, run.out.String(), fooQuestion+"postpone it (--yes)\n")
	assert.Len(t, run.runner.Commands(), 7, "the identical update archived and removed, nothing else")
}

func TestFileUpdatesNamesEveryFilePostponed(t *testing.T) {
	t.Parallel()

	run := newFileUpdatesRun(t, "/etc/._cfg0000_qux\n", "f /etc/foo.conf\nl /etc/qux\n", 'p')

	outcome := run.step(t).Run(t.Context(), run.env())
	assert.Equal(t, []pipeline.Note{
		{Text: "2 configuration files have their update postponed:", Rows: []string{fooConf, "/etc/qux (a symbolic link)"}},
	}, outcome.Notes)
}

func TestFileUpdatesAbort(t *testing.T) {
	t.Parallel()

	for _, keys := range [][]rune{{'a'}, nil} {
		run := newFileUpdatesRun(t, "", "f /etc/foo.conf\n", keys...)

		outcome := run.step(t).Run(t.Context(), run.env())
		assert.Equal(t, pipeline.Abort("you aborted the run"), outcome)
		assert.Equal(t, searches(fooConf), run.runner.Commands(), "nothing changes")
	}
}

func TestFileUpdatesFails(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		keys    []rune
		answers []runnertest.Answer
		want    string
	}{
		{
			"when a change fails",
			[]rune{'t'},
			[]runnertest.Answer{answer(0, ""), answer(0, ""), answer(0, ""), answer(0, ""), answer(1, "")},
			"mv exited with status 1",
		},
		{
			"when a change cannot start",
			[]rune{'k'},
			[]runnertest.Answer{{Err: errCannotStart}},
			errCannotStart.Error(),
		},
		{
			"when the comparison fails", nil,
			[]runnertest.Answer{answer(2, "")},
			"could not compare /etc/foo.conf with its update: cmp exited with status 2",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := newFileUpdatesRun(t, "", "f /etc/foo.conf\n", tt.keys...)
			if tt.keys == nil {
				run.unreadable = []string{fooConf}
			}

			run.runner.Script(tt.answers...)

			outcome := run.step(t).Run(t.Context(), run.env())
			assert.Equal(t, pipeline.Fail(tt.want), outcome)
		})
	}
}

func TestFileUpdatesFailsWhenTheKindsAreUnknown(t *testing.T) {
	t.Parallel()

	run := newFileUpdatesRun(t, "", "")
	run.runner = runnertest.Fake{}
	run.runner.Script(protectedAnswers(fooNewest+"\n", "")...)
	run.runner.Script(runnertest.Answer{Err: errCannotStart})

	outcome := run.step(t).Run(t.Context(), run.env())
	assert.Equal(t, pipeline.Fail("could not look at the configuration files to update: exec: no such file"), outcome)
}

func TestFileUpdatesPretend(t *testing.T) {
	t.Parallel()

	run := newFileUpdatesRun(t, "", "")
	run.keys.silent = true

	lines, err := run.step(t).Pretend(t.Context(), run.env())
	require.NoError(t, err)
	assert.Equal(t, []string{"would look for the pending configuration files, as root, then ask about each"}, lines)
	assert.Empty(t, run.runner.Commands())
}
