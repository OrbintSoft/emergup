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

// The bases of /etc/foo.conf, the files of its merge, and what the step
// asks about it.
const (
	fooArchived     = archiveDir + fooConf
	fooDist         = dispatchConfArchive + fooConf + ".dist"
	userMerge       = runDir + "/config-files/merged/etc/foo.conf"
	userBase        = runDir + "/config-files/bases/etc/foo.conf"
	rootMerge       = backupRun + "/merged/etc/foo.conf"
	cleanQuestion   = "==> What to do with the update of /etc/foo.conf? [M/v/k/t/p/a/?] "
	installQuestion = "==> Install this merge in place of /etc/foo.conf? [Y/n/?] "
	merged          = "merged\n"
	twoConflicts    = "<<<<<<< a\n<x/>\n=======\ny\n>>>>>>> b\nz\n<<<<<<< a\nu\n=======\nv\n>>>>>>> b\n"
	mergedNote      = "1 configuration file merged with its update:"
	baseHolder      = "{base}"
	outputHolder    = "{output}"
	currentHolder   = "{current}"
	newHolder       = "{new}"
	displayVariable = "DISPLAY"
	vimdiff         = "vimdiff"
)

// merge3 is diff3's merge of /etc/foo.conf with its newest update, from
// base, as root, its output saved by emergup.
func merge3(base string) runner.Command {
	return runner.Command{
		Args: []string{
			"diff3", "-mE", "-L", fooConf, "-L", base, "-L", fooNewest, fooConf, base, fooNewest,
		},
		Mode: runner.Save, Root: true,
	}
}

// write writes what it reads to file, as root or as the invoking user.
func write(root bool, file string) runner.Command {
	return runner.Command{
		Args: []string{installProgram, "-D", rootOnlyMode, "/dev/stdin", file}, Mode: runner.Stream, Root: root,
	}
}

// read reads file, as root or as the invoking user, its content saved by
// emergup.
func read(root bool, file string) runner.Command {
	return runner.Command{Args: []string{catProgram, "--", file}, Mode: runner.Save, Root: root}
}

// sdiff is the default merge command, run as root or as the user.
func sdiff(root bool, output string) runner.Command {
	return runner.Command{
		Args: []string{"sdiff", "--suppress-common-lines", "--output=" + output, fooConf, fooNewest},
		Mode: runner.Terminal, Root: root,
	}
}

// putMerge puts the merge it reads in the newest update of /etc/foo.conf,
// whose owner and mode stay.
//
//nolint:gochecknoglobals // A change every merge of /etc/foo.conf makes.
var putMerge = elevated("cp", "--", "/dev/stdin", fooNewest)

// plain returns commands without what they read or write to, which the
// tests look at through the fake runner's inputs and answers.
func plain(commands []runner.Command) []runner.Command {
	for index := range commands {
		commands[index].Stdin, commands[index].Into = nil, nil
	}

	return commands
}

// newMergeRun returns a run where /etc/foo.conf and its updates merge from
// base, a path find finds, diff3 answering with code and output.
func newMergeRun(t *testing.T, base string, code int, output string, keys ...rune) *configFilesRun {
	t.Helper()

	run := newFileUpdatesRun(t, "", "f /etc/foo.conf\nf "+base+"\n", keys...)
	run.runner.Script(answer(code, output))

	return run
}

func TestFileUpdatesInstallsAMergeWithoutConflicts(t *testing.T) {
	t.Parallel()

	run := newMergeRun(t, fooArchived, 0, merged, ui.KeyEnter, ui.KeyEnter)
	run.runner.Script(answer(0, ""), answer(1, ""), answer(0, merged))

	outcome := run.step(t).Run(t.Context(), run.env())
	assert.Equal(t, pipeline.Outcome{Status: pipeline.Succeeded, Reason: "", Notes: []pipeline.Note{
		{Text: mergedNote, Rows: []string{fooConf}},
	}}, outcome)
	assert.Equal(t, "    /etc/foo.conf  2 updates, merges without conflicts\n"+
		cleanQuestion+"merge them\n"+installQuestion+"install it\n"+
		"==> merged /etc/foo.conf with its update; the old file is in "+backupRun+"/etc/foo.conf\n", run.out.String())
	assert.Equal(t, append(searches(fooConf),
		merge3(fooArchived), write(false, userMerge), diff(false, userMerge), read(false, userMerge),
		mkdirBackups, backupFoo, mkdirArchive, archiveFoo, putMerge, takeFoo, removeFooOlder,
	), plain(run.runner.Commands()), "the merge written and read back as the user, installed as root")
	assert.Equal(t, merged, run.runner.Inputs()[5], "the merge written")
	assert.Equal(t, merged, run.runner.Inputs()[12], "the merge put in the update")
}

func TestFileUpdatesTakesTheBaseOfDispatchConf(t *testing.T) {
	t.Parallel()

	run := newMergeRun(t, fooDist, 0, merged, 'p')

	run.step(t).Run(t.Context(), run.env())
	assert.Equal(t, append(searches(fooConf), merge3(fooDist)), plain(run.runner.Commands()))
}

func TestFileUpdatesPrefersItsOwnArchive(t *testing.T) {
	t.Parallel()

	run := newFileUpdatesRun(t, "", "f /etc/foo.conf\nf "+fooDist+"\nf "+fooArchived+"\n", 'p')

	run.step(t).Run(t.Context(), run.env())
	assert.Equal(t, append(searches(fooConf), merge3(fooArchived)), plain(run.runner.Commands()))
}

func TestFileUpdatesTakesNoBaseThatIsNotAFile(t *testing.T) {
	t.Parallel()

	run := newFileUpdatesRun(t, "", "f /etc/foo.conf\nd "+fooArchived+"\n", 'p')

	run.step(t).Run(t.Context(), run.env())
	assert.Equal(t, fooRow+fooQuestion+"postpone it\n", run.out.String())
}

func TestFileUpdatesLooksForNoBaseOfDispatchConfWithoutItsArchive(t *testing.T) {
	t.Parallel()

	run := newFileUpdatesRun(t, "", "f /etc/foo.conf\n", 'p')
	run.cfg.DispatchConfArchive = ""

	run.step(t).Run(t.Context(), run.env())
	assert.Equal(t, []string{findProgram, fooConf, fooArchived, maxdepthFlag, "0", printfFlag, "%y %p\n"},
		run.runner.Commands()[3].Args)
}

func TestFileUpdatesCountsTheConflicts(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		code   int
		output string
		row    string
	}{
		{"two", 1, twoConflicts, "2 conflicts"},
		{"one", 1, "<<<<<<< a\nx\n=======\ny\n>>>>>>> b\n", "1 conflict"},
		{"none diff3 can tell", 2, "", "diff3 cannot merge them"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := newMergeRun(t, fooArchived, tt.code, tt.output, 'p')

			outcome := run.step(t).Run(t.Context(), run.env())
			assert.Equal(t, pipeline.Skipped, outcome.Status)
			assert.Equal(t, "    /etc/foo.conf  2 updates, "+tt.row+"\n"+fooQuestion+"postpone it\n", run.out.String(),
				"postponing is the usual action")
		})
	}
}

func TestFileUpdatesMergesConflictsWithTheTool(t *testing.T) {
	t.Parallel()

	run := newMergeRun(t, fooArchived, 1, twoConflicts, 'm', 'y')
	run.runner.Script(answer(0, ""), answer(1, ""), answer(1, ""), answer(0, merged))

	outcome := run.step(t).Run(t.Context(), run.env())
	assert.Equal(t, pipeline.Succeeded, outcome.Status)
	assert.Equal(t, append(searches(fooConf),
		merge3(fooArchived), write(false, userMerge), sdiff(false, userMerge), diff(false, userMerge),
		read(false, userMerge), mkdirBackups, backupFoo, mkdirArchive, archiveFoo, putMerge, takeFoo, removeFooOlder,
	), plain(run.runner.Commands()), "the tool, as the user, edits the merge with its conflicts marked")
	assert.Equal(t, twoConflicts, run.runner.Inputs()[5])
	assert.Equal(t, merged, run.runner.Inputs()[13], "what the tool wrote is installed")
}

func TestFileUpdatesMergesWithoutABase(t *testing.T) {
	t.Parallel()

	run := newFileUpdatesRun(t, "", "f /etc/foo.conf\n", 'm', 'y')
	run.cfg.MergeCommand = []string{meldProgram, "--output=" + outputHolder, currentHolder, baseHolder, newHolder}

	run.step(t).Run(t.Context(), run.env())
	assert.Equal(t, append(searches(fooConf),
		runner.Command{
			Args: []string{installProgram, "-D", rootOnlyMode, "--", fooConf, userMerge}, Mode: runner.Stream, Root: false,
		},
		runner.Command{
			Args: []string{meldProgram, "--output=" + userMerge, fooConf, "/dev/null", fooNewest},
			Mode: runner.Terminal, Root: false,
		},
	), plain(run.runner.Commands())[:6], "the current file to start from, and an empty base")
}

func TestFileUpdatesGivesTheToolACopyOfTheBase(t *testing.T) {
	t.Parallel()

	run := newMergeRun(t, fooArchived, 1, twoConflicts, 'm', 'n', 'p')
	run.cfg.MergeCommand = []string{vimdiff, outputHolder, baseHolder}
	run.runner.Script(answer(0, ""), answer(0, "base\n"))

	run.step(t).Run(t.Context(), run.env())
	assert.Equal(t, []runner.Command{
		read(true, fooArchived), write(false, userBase),
		{Args: []string{vimdiff, userMerge, userBase}, Mode: runner.Terminal, Root: false},
	}, plain(run.runner.Commands())[6:9], "the base read as root, copied as the user")
	assert.Equal(t, "base\n", run.runner.Inputs()[7])
}

func TestFileUpdatesMergesAsRootAFileTheUserCannotRead(t *testing.T) {
	t.Parallel()

	run := newFileUpdatesRun(t, "", "f /etc/foo.conf\nf "+fooArchived+"\n", 'm', 'y')
	run.unreadable = []string{fooNewest}
	run.cfg.MergeCommand = []string{vimdiff, outputHolder, baseHolder}
	run.runner.Script(answer(1, ""), answer(1, twoConflicts))

	run.step(t).Run(t.Context(), run.env())
	assert.Equal(t, append(searches(fooConf),
		compare(fooConf, fooNewest), merge3(fooArchived), mkdirBackups, write(true, rootMerge),
		runner.Command{Args: []string{vimdiff, rootMerge, fooArchived}, Mode: runner.Terminal, Root: true},
		diff(true, rootMerge),
		backupFoo, mkdirArchive, archiveFoo, elevated("cp", "--", rootMerge, fooNewest), takeFoo, removeFooOlder,
	), plain(run.runner.Commands()), "every file of the merge only root can read, the base the archive's own")
	assert.Equal(t, twoConflicts, run.runner.Inputs()[7])
}

func TestFileUpdatesMergesAsRootWithoutARunDirectory(t *testing.T) {
	t.Parallel()

	run := newMergeRun(t, fooArchived, 0, merged, ui.KeyEnter, 'n', 'p')
	run.runDir = ""

	run.step(t).Run(t.Context(), run.env())
	assert.Equal(t, []runner.Command{mkdirBackups, write(true, rootMerge), diff(true, rootMerge)},
		plain(run.runner.Commands())[5:])
}

func TestFileUpdatesFailsWhenTheMergeCannotBeRead(t *testing.T) {
	t.Parallel()

	run := newMergeRun(t, fooArchived, 0, merged, ui.KeyEnter, ui.KeyEnter)
	run.runner.Script(answer(0, ""), answer(1, ""), answer(1, ""))

	outcome := run.step(t).Run(t.Context(), run.env())
	assert.Equal(t, pipeline.Fail("cat exited with status 1"), outcome)
	assert.Len(t, run.runner.Commands(), 8, "nothing installed")
}

func TestFileUpdatesDoesNotMergeAnIdenticalUpdate(t *testing.T) {
	t.Parallel()

	run := newFileUpdatesRun(t, barUpdate+"\n",
		"f /etc/conf.d/bar\nf "+archiveDir+barConf+"\nf /etc/foo.conf\n", 'p')

	run.step(t).Run(t.Context(), run.env())
	assert.Contains(t, run.out.String(), "    /etc/conf.d/bar  identical to its update: removed\n")
	assert.Len(t, run.runner.Commands(), 7, "archived and removed, without diff3")
}

func TestFileUpdatesGoesBackWhenTheMergeIsNotInstalled(t *testing.T) {
	t.Parallel()

	run := newMergeRun(t, fooArchived, 0, merged, ui.KeyEnter, 'n', 'p')

	outcome := run.step(t).Run(t.Context(), run.env())
	assert.Equal(t, pipeline.Skipped, outcome.Status)
	assert.Equal(t, "    /etc/foo.conf  2 updates, merges without conflicts\n"+
		cleanQuestion+"merge them\n"+installQuestion+"go back to the file\n"+cleanQuestion+"postpone it\n",
		run.out.String())
	assert.Len(t, run.runner.Commands(), 7, "nothing installed")
}

func TestFileUpdatesSaysWhenTheMergeToolFails(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		answer runnertest.Answer
		notice string
	}{
		{"exits with 2", answer(2, ""), "sdiff exited with status 2"},
		{"cannot start", runnertest.Answer{Err: errCannotStart}, errCannotStart.Error()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := newMergeRun(t, fooArchived, 1, twoConflicts, 'm', 'p')
			run.runner.Script(answer(0, ""), tt.answer)

			outcome := run.step(t).Run(t.Context(), run.env())
			assert.Equal(t, pipeline.Skipped, outcome.Status)
			assert.Contains(t, run.out.String(), fooQuestion+"merge them\n==> "+tt.notice+"\n"+fooQuestion+"postpone it\n",
				"asked again")
		})
	}
}

func TestFileUpdatesWithYesInstallsTheMergesWithoutConflicts(t *testing.T) {
	t.Parallel()

	run := newMergeRun(t, fooArchived, 0, merged)
	run.yes = true
	run.keys.silent = true
	run.runner.Script(answer(0, ""), answer(0, merged))

	outcome := run.step(t).Run(t.Context(), run.env())
	assert.Equal(t, []pipeline.Note{{Text: mergedNote, Rows: []string{fooConf}}}, outcome.Notes)
	assert.Contains(t, run.out.String(), cleanQuestion+"merge them (--yes)\n")
	assert.NotContains(t, run.out.String(), installQuestion, "nobody to show it to")
	assert.Equal(t, append(searches(fooConf),
		merge3(fooArchived), write(false, userMerge), read(false, userMerge),
		mkdirBackups, backupFoo, mkdirArchive, archiveFoo, putMerge, takeFoo, removeFooOlder,
	), plain(run.runner.Commands()))
}

func TestFileUpdatesWithYesPostponesAMergeWithConflicts(t *testing.T) {
	t.Parallel()

	run := newMergeRun(t, fooArchived, 1, twoConflicts)
	run.yes = true
	run.keys.silent = true

	outcome := run.step(t).Run(t.Context(), run.env())
	assert.Equal(t, pipeline.Skipped, outcome.Status)
	assert.Len(t, run.runner.Commands(), 5, "nothing changes")
}

func TestFileUpdatesStopsAtTheInstallQuestion(t *testing.T) {
	t.Parallel()

	run := newMergeRun(t, fooArchived, 0, merged, ui.KeyEnter)

	outcome := run.step(t).Run(t.Context(), run.env())
	assert.Equal(t, pipeline.Abort("you aborted the run"), outcome)
	assert.Len(t, run.runner.Commands(), 7, "nothing installed")
}

func TestFileUpdatesFailsWhenTheMergeCannotRun(t *testing.T) {
	t.Parallel()

	run := newFileUpdatesRun(t, "", "f /etc/foo.conf\nf "+fooArchived+"\n")
	run.keys.silent = true
	run.runner.Script(runnertest.Answer{Err: errCannotStart})

	outcome := run.step(t).Run(t.Context(), run.env())
	assert.Equal(t, pipeline.Fail("could not merge /etc/foo.conf with its update: "+errCannotStart.Error()), outcome)
}
