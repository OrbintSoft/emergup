// SPDX-License-Identifier: GPL-3.0-or-later

package steps

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/OrbintSoft/emergup/internal/ai"
	"github.com/OrbintSoft/emergup/internal/config"
	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/ui"
)

// allPostponed is the reason of a config-files step that settled no file.
const allPostponed = "every update is postponed"

// backupLayout names the directory of a run's backups after the time the
// step ran, as the run directories are named.
const backupLayout = "2006-01-02T15-04-05"

// The kinds of file find writes with %y.
const (
	kindRegular = 'f'
	kindLink    = 'l'
	kindMissing = 0
)

// fileToSettle is a file with pending updates, as the emergup mode found
// it.
type fileToSettle struct {
	pendingFile

	// unreplaceable says why the file cannot be replaced, such as a
	// symbolic link; it is empty when the file can be.
	unreplaceable string
	// identical is whether the newest update is the file as it is.
	identical bool
	// readable is whether the invoking user can read the file and its
	// newest update.
	readable bool
	// base is the version the file and its update both come from, "" when
	// there is none.
	base string
	// merge is the merge of the file and its newest update from base.
	merge merge
}

// settleEach asks about each pending file in turn, the emergup mode of the
// step: it removes the updates identical to their file without asking, and
// postpones those of a file it cannot replace.
// step is the step, as the configuration and the run set it up.
func settleEach(ctx context.Context, env pipeline.Env, step configFilesStep, pending []pendingFile) pipeline.Outcome {
	settler := &settler{
		config:    step.config,
		env:       env,
		runDir:    step.runDir,
		backupRun: path.Join(step.config.BackupDir, env.Now().Format(backupLayout)),
		madeDirs:  map[string]bool{},
		merged:    nil,
		graphical: graphicalSession(env),
		assistant: step.assistant,
		limits:    step.limits,
		failure:   nil,
	}

	files, err := settler.inspect(ctx, pending)
	if err != nil {
		return pipeline.Fail(err.Error())
	}

	for _, row := range rows(decisionsOf(files)) {
		env.Printer.Row(row.kind, row.text)
	}

	postponed, outcome, goOn := settler.settleUnasked(ctx, files)
	if !goOn {
		return outcome
	}

	for _, file := range files {
		if file.unreplaceable != "" || file.identical {
			continue
		}

		settled, outcome, goOn := settler.ask(ctx, file)
		if !goOn {
			return outcome
		}

		if !settled {
			postponed[file.path] = file.path
		}
	}

	return settledOutcome(files, postponed, settler.merged)
}

// settleUnasked removes the updates identical to their file, and returns
// the files that cannot be replaced, postponed, each with the row of its
// note; when it cannot go on, it returns the step's outcome.
func (s *settler) settleUnasked(ctx context.Context, files []fileToSettle) (map[string]string, pipeline.Outcome, bool) {
	postponed := map[string]string{}

	for _, file := range files {
		switch {
		case file.unreplaceable != "":
			postponed[file.path] = file.path + " (" + file.unreplaceable + ")"
		case file.identical:
			if outcome, done := s.keep(ctx, file); !done {
				return nil, outcome, false
			}
		}
	}

	return postponed, pipeline.Success(), true
}

// settledOutcome is how the step ends once every file is settled or
// postponed: postponed holds the row of the note of each postponed file,
// and merged the files merged with their update.
func settledOutcome(files []fileToSettle, postponed map[string]string, merged []string) pipeline.Outcome {
	var rows []string

	for _, file := range files {
		if row, isPostponed := postponed[file.path]; isPostponed {
			rows = append(rows, row)
		}
	}

	var notes []pipeline.Note

	if len(rows) > 0 {
		text := fmt.Sprintf("%d configuration files have their update postponed:", len(rows))
		if len(rows) == 1 {
			text = "1 configuration file has its update postponed:"
		}

		notes = append(notes, pipeline.Note{Text: text, Rows: rows})
	}

	if len(merged) > 0 {
		text := fmt.Sprintf("%d configuration files merged with their update:", len(merged))
		if len(merged) == 1 {
			text = "1 configuration file merged with its update:"
		}

		notes = append(notes, pipeline.Note{Text: text, Rows: merged})
	}

	if len(rows) == len(files) {
		return pipeline.Outcome{Status: pipeline.Skipped, Reason: allPostponed, Notes: notes, Last: false}
	}

	return pipeline.Outcome{Status: pipeline.Succeeded, Reason: "", Notes: notes, Last: false}
}

// inspect finds, for each pending file, whether it can be replaced, whether
// its newest update is identical to it, whether the invoking user can read
// them, and how they merge. The kinds of the files and of their bases are
// read as root, as some directories can be traversed by root alone.
func (s *settler) inspect(ctx context.Context, pending []pendingFile) ([]fileToSettle, error) {
	kinds, err := kindsOf(ctx, s.env.Runner, s.candidates(pending))
	if err != nil {
		return nil, fmt.Errorf("could not look at the configuration files to update: %w", err)
	}

	files := make([]fileToSettle, 0, len(pending))

	for _, file := range pending {
		settle := fileToSettle{
			pendingFile:   file,
			unreplaceable: unreplaceable(kinds[file.path]),
			identical:     false,
			readable:      s.env.CanRead(file.path) && s.env.CanRead(file.newest()),
			base:          "",
			merge:         merge{state: mergeNoBase, conflicts: 0, output: nil},
		}

		if settle.unreplaceable == "" {
			settle.identical, err = identical(ctx, s.env, settle)
			if err != nil {
				return nil, err
			}
		}

		if settle.unreplaceable == "" && !settle.identical {
			settle.base = s.baseOf(file.path, kinds)
			if settle.base != "" {
				settle.merge, err = s.mergeOf(ctx, settle)
				if err != nil {
					return nil, err
				}
			}
		}

		files = append(files, settle)
	}

	return files, nil
}

// kindsOf returns the kind of each of paths, as find's %y writes it, with
// one find run as root that changes nothing; a path that does not exist has
// none, and find's exit status, which says so, is not a failure.
func kindsOf(ctx context.Context, run runner.Runner, paths []string) (map[string]rune, error) {
	command := slices.Concat([]string{findProgram}, paths, []string{maxDepthOption, "0", printfOption, "%y %p\n"})

	result, err := run.Run(ctx, runner.Command{
		Args: command, Mode: runner.Capture, Root: true, Env: nil, Watch: nil, Into: nil, Stdin: nil, Dir: "",
	})
	if err != nil {
		return nil, err //nolint:wrapcheck // The caller says what failed.
	}

	kinds := map[string]rune{}

	for line := range strings.Lines(string(result.Output)) {
		kind, name, found := strings.Cut(strings.TrimSuffix(line, "\n"), " ")
		if found && len(kind) == 1 {
			kinds[name] = rune(kind[0])
		}
	}

	return kinds, nil
}

// unreplaceable says why a file of kind cannot be replaced, or "" when it
// can.
func unreplaceable(kind rune) string {
	switch kind {
	case kindRegular:
		return ""
	case kindLink:
		return "a symbolic link"
	case kindMissing:
		return "missing"
	}

	return "not a regular file"
}

// identical reports whether the newest update of file is identical to the
// file: read by the invoking user when they can read both, compared by cmp
// as root otherwise.
func identical(ctx context.Context, env pipeline.Env, file fileToSettle) (bool, error) {
	failed := "could not compare " + file.path + " with its update"

	if file.readable {
		current, err := fs.ReadFile(env.Root, strings.TrimPrefix(file.path, "/"))
		if err != nil {
			return false, fmt.Errorf("%s: %w", failed, err)
		}

		update, err := fs.ReadFile(env.Root, strings.TrimPrefix(file.newest(), "/"))
		if err != nil {
			return false, fmt.Errorf("%s: %w", failed, err)
		}

		return bytes.Equal(current, update), nil
	}

	command := []string{"cmp", "--silent", "--", file.path, file.newest()}

	result, err := env.Runner.Run(ctx, runner.Command{
		Args: command, Mode: runner.Capture, Root: true, Env: nil, Watch: nil, Into: nil, Stdin: nil, Dir: "",
	})
	if err != nil {
		return false, fmt.Errorf("%s: %w", failed, err)
	}

	switch result.ExitCode {
	case 0:
		return true, nil
	case 1:
		return false, nil
	}

	return false, fmt.Errorf("%s: %w", failed, exitError{command: command[0], code: result.ExitCode})
}

// decisionsOf says what the step does with each file: asks about it,
// removes its identical update, or postpones it.
func decisionsOf(files []fileToSettle) []decision {
	decisions := make([]decision, 0, len(files))

	for _, file := range files {
		switch {
		case file.unreplaceable != "":
			decisions = append(decisions, decision{name: file.path, act: false, reason: file.unreplaceable + ": postponed"})
		case file.identical:
			decisions = append(decisions, decision{name: file.path, act: true, reason: "identical to its update: removed"})
		default:
			decisions = append(decisions, decision{
				name: file.path, act: true, reason: updatesCount(len(file.updates)) + ", " + file.merge.describe(),
			})
		}
	}

	return decisions
}

// updatesCount says how many updates a file has.
func updatesCount(count int) string {
	if count == 1 {
		return "1 update"
	}

	return strconv.Itoa(count) + " updates"
}

// settler makes the changes of the emergup mode, each with one command run
// as root, and makes the backup and archive directories the first time it
// needs them.
type settler struct {
	config config.FileUpdates
	env    pipeline.Env
	// backupRun is the directory of this run's backups.
	backupRun string
	// madeDirs holds the directories made already.
	madeDirs map[string]bool
	// runDir is the run's directory, where the merge of a file the invoking
	// user can read is kept; "" for none.
	runDir string
	// merged lists the files merged with their update, in order.
	merged []string
	// graphical is whether the invoking user's session is graphical.
	graphical bool
	// assistant does the AI actions of the question about each file, within
	// limits for an investigation; nil for none.
	assistant *ai.Assistant
	limits    ai.Limits
	// failure is how the step ends when an AI action failed it.
	failure *pipeline.Outcome
}

// The answers of the question about a file.
//
//nolint:gochecknoglobals // Constant actions, compared by value.
var (
	postponeFile  = ui.Action{Key: 'p', Name: "postpone it"}
	viewFile      = ui.Action{Key: 'v', Name: "view the differences"}
	keepFile      = ui.Action{Key: 'k', Name: "keep the current file"}
	takeFile      = ui.Action{Key: 't', Name: "take the new one"}
	mergeFile     = ui.Action{Key: 'm', Name: "merge them"}
	viewInWindow  = ui.Action{Key: 'w', Name: "view them in the graphical tool"}
	mergeInWindow = ui.Action{Key: 'g', Name: "merge them in the graphical tool"}
	abortRun      = ui.Action{Key: 'a', Name: abortAction}
)

// ask asks what to do with the update of file until the answer settles it
// or postpones it, and reports whether it was settled and whether to go
// on; when not, it returns the step's outcome.
func (s *settler) ask(ctx context.Context, file fileToSettle) (bool, pipeline.Outcome, bool) {
	question := "What to do with the update of " + file.path + "?"

	s.sayWithheld(file)

	diffTool, mergeTool := s.graphicalTools(file)
	helps := s.helpsFor(file)

	actions := []ui.Action{postponeFile, viewFile, diffTool, keepFile, takeFile, mergeFile, mergeTool, abortRun}
	if file.merge.state == mergeClean {
		actions = []ui.Action{mergeFile, mergeTool, viewFile, diffTool, keepFile, takeFile, postponeFile, abortRun}
	}

	actions = slices.DeleteFunc(actions, func(action ui.Action) bool { return action.Key == 0 })

	for {
		action, err := ai.Offer(ctx, s.env.Printer, s.env.Menu.Ask, question, actions, helps)

		switch {
		case errors.Is(err, ui.ErrAborted), err == nil && action == abortRun:
			return false, pipeline.Abort(abortedRun), false
		case err != nil:
			return false, pipeline.Fail(err.Error()), false
		case s.failure != nil:
			return false, *s.failure, false
		case slices.ContainsFunc(helps, func(help ai.Help) bool { return help.Action == action }):
			// An AI action that answers the question installed a merge.
			return true, pipeline.Success(), true
		}

		if answer := s.answer(ctx, file, action); !answer.again {
			return answer.settled, answer.outcome, answer.goOn
		}
	}
}

// answered is what an answer about a file did.
type answered struct {
	// settled is whether the update is settled, goOn whether the step goes
	// on, with outcome when it does not, and again whether to ask about the
	// file again.
	settled bool
	outcome pipeline.Outcome
	goOn    bool
	again   bool
}

// answer does what action says to the update of file; postponing does
// nothing.
func (s *settler) answer(ctx context.Context, file fileToSettle, action ui.Action) answered {
	backupNote := "; the old file is in " + path.Join(s.backupRun, file.path)

	switch action {
	case viewFile:
		s.show(ctx, file.path, file.newest(), !file.readable)

		return answered{settled: false, outcome: pipeline.Success(), goOn: true, again: true}
	case viewInWindow:
		return s.viewGraphically(ctx, file)
	case mergeFile, mergeInWindow:
		return s.mergeAnswer(ctx, file, action)
	case keepFile:
		outcome, done := s.keep(ctx, file)
		if done {
			s.env.Printer.Success("kept " + file.path + " and removed " + its(len(file.updates)))
		}

		return answered{settled: done, outcome: outcome, goOn: done, again: false}
	case takeFile:
		outcome, done := s.take(ctx, file)
		if done {
			s.env.Printer.Success("took the update of " + file.path + backupNote)
		}

		return answered{settled: done, outcome: outcome, goOn: done, again: false}
	}

	return answered{settled: false, outcome: pipeline.Success(), goOn: true, again: false}
}

// mergeAnswer merges file with its update, with the merge command, or the
// graphical one when action says so, which then opens the merge even when
// it has no conflicts.
func (s *settler) mergeAnswer(ctx context.Context, file fileToSettle, action ui.Action) answered {
	tool, always := s.config.MergeCommand, false
	if action == mergeInWindow {
		tool, always = s.config.VisualMergeCommand, true
	}

	installed, outcome, goOn := s.mergeAndInstall(ctx, file, tool, always)
	if installed {
		s.mergedOne(file)
	}

	return answered{settled: installed, outcome: outcome, goOn: goOn, again: !installed && goOn}
}

// mergedOne records that file was merged with its update, and says so.
func (s *settler) mergedOne(file fileToSettle) {
	s.merged = append(s.merged, file.path)
	s.env.Printer.Success("merged " + file.path + " with its update; the old file is in " +
		path.Join(s.backupRun, file.path))
}

// its names the updates of a file, as many as count.
func its(count int) string {
	if count == 1 {
		return "its update"
	}

	return "its updates"
}

// show shows the differences between current and other with the diff
// command, attached to the terminal, as root or as the invoking user. A
// diff that fails is said, and the question comes back all the same.
func (s *settler) show(ctx context.Context, current, other string, root bool) {
	command := slices.Concat(s.config.DiffCommand, []string{current, other})

	result, err := s.env.Runner.Run(ctx, runner.Command{
		Args: command, Mode: runner.Terminal, Root: root, Env: nil, Watch: nil, Into: nil, Stdin: nil, Dir: "",
	})

	switch {
	case err != nil:
		s.env.Printer.Notice(err.Error())
	case result.ExitCode != 0 && result.ExitCode != 1:
		s.env.Printer.Notice(fmt.Sprintf("%s exited with status %d", filepath.Base(command[0]), result.ExitCode))
	}
}

// keep keeps file as it is: its newest update becomes the base of the next
// merge, and every update is removed. It reports whether it did, and when
// not the step's outcome.
func (s *settler) keep(ctx context.Context, file fileToSettle) (pipeline.Outcome, bool) {
	if outcome, done := s.archive(ctx, file); !done {
		return outcome, false
	}

	return s.change(ctx, slices.Concat([]string{"rm", "--"}, file.updates)...)
}

// take replaces file with its newest update.
func (s *settler) take(ctx context.Context, file fileToSettle) (pipeline.Outcome, bool) {
	return s.replace(ctx, file, nil)
}

// replace replaces file with its newest update, the file backed up first
// and the update archived as the next merge's base; put, when not nil,
// then writes what replaces the file into the update, and the rename keeps
// the owner and mode the package gave the update. The older updates are
// removed.
func (s *settler) replace(ctx context.Context, file fileToSettle,
	put func(context.Context) (pipeline.Outcome, bool),
) (pipeline.Outcome, bool) {
	if outcome, done := s.makeDir(ctx, s.backupRun); !done {
		return outcome, false
	}

	if outcome, done := s.change(ctx, "cp", "--archive", "--parents", "--", file.path, s.backupRun); !done {
		return outcome, false
	}

	if outcome, done := s.archive(ctx, file); !done {
		return outcome, false
	}

	if put != nil {
		if outcome, done := put(ctx); !done {
			return outcome, false
		}
	}

	if outcome, done := s.change(ctx, "mv", "--no-target-directory", "--", file.newest(), file.path); !done {
		return outcome, false
	}

	older := file.updates[:len(file.updates)-1]
	if len(older) == 0 {
		return pipeline.Success(), true
	}

	return s.change(ctx, slices.Concat([]string{"rm", "--"}, older)...)
}

// archive keeps the newest update of file in the archive, readable by root
// only, as the base of the file's next merge.
func (s *settler) archive(ctx context.Context, file fileToSettle) (pipeline.Outcome, bool) {
	if outcome, done := s.makeDir(ctx, s.config.ArchiveDir); !done {
		return outcome, false
	}

	return s.change(ctx, "install", "-D", "--mode=0600", "--", file.newest(), path.Join(s.config.ArchiveDir, file.path))
}

// makeDir makes dir, and the directories above it, the first time only;
// dir itself only root can open.
func (s *settler) makeDir(ctx context.Context, dir string) (pipeline.Outcome, bool) {
	if s.madeDirs[dir] {
		return pipeline.Success(), true
	}

	outcome, done := s.change(ctx, "mkdir", "--parents", "--mode=0700", dir)
	s.madeDirs[dir] = done

	return outcome, done
}

// change runs args as root, its output shown and logged, and reports
// whether it succeeded; when not, it returns the step's outcome.
func (s *settler) change(ctx context.Context, args ...string) (pipeline.Outcome, bool) {
	return s.runAs(ctx, true, nil, args...)
}

// runAs runs args as root or as the invoking user, reading input when it is
// not nil, its output shown and logged, and reports whether it succeeded;
// when not, it returns the step's outcome.
func (s *settler) runAs(ctx context.Context, root bool, input []byte, args ...string) (pipeline.Outcome, bool) {
	var stdin io.Reader
	if input != nil {
		stdin = bytes.NewReader(input)
	}

	outcome := runCommand(ctx, s.env, runner.Command{
		Args: args, Mode: runner.Stream, Root: root, Env: nil, Watch: nil, Into: nil, Stdin: stdin, Dir: "",
	}, args[0])

	return outcome, outcome.Status == pipeline.Succeeded
}
