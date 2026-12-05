// SPDX-License-Identifier: GPL-3.0-or-later

package steps

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/OrbintSoft/emergup/internal/config"
	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/ui"
)

// noBase stands for the base of a merge without one: an empty file.
const noBase = "/dev/null"

// conflictMarker starts the line that opens a conflict in diff3's merge.
const conflictMarker = "<<<<<<< "

// mergeState is how a file and its update merge.
type mergeState int

// The merge states.
const (
	// mergeNoBase: there is no base to merge them from.
	mergeNoBase mergeState = iota
	// mergeClean: they merge without conflicts.
	mergeClean
	// mergeConflicts: they merge with conflicts, marked in the merge.
	mergeConflicts
	// mergeFailed: diff3 cannot merge them, such as files that are not
	// text.
	mergeFailed
)

// merge is the merge of a file and its newest update from their base.
type merge struct {
	state mergeState
	// conflicts counts the conflicts of mergeConflicts.
	conflicts int
	// output is diff3's merge, with the conflicts marked.
	output []byte
}

// describe says how the file and its update merge, for the file's row.
func (m merge) describe() string {
	switch m.state {
	case mergeClean:
		return "merges without conflicts"
	case mergeConflicts:
		if m.conflicts == 1 {
			return "1 conflict"
		}

		return strconv.Itoa(m.conflicts) + " conflicts"
	case mergeFailed:
		return "diff3 cannot merge them"
	case mergeNoBase:
	}

	return "no base"
}

// The answers of the question that shows a merge.
//
//nolint:gochecknoglobals // Constant actions, compared by value.
var (
	installMerge = ui.Action{Key: 'y', Name: "install it"}
	goBack       = ui.Action{Key: 'n', Name: "go back to the file"}
)

// candidates returns the paths whose kinds the step needs: each file, and
// where its base may be, in emergup's archive and in dispatch-conf's.
func (s *settler) candidates(pending []pendingFile) []string {
	var paths []string

	for _, file := range pending {
		paths = append(paths, file.path, s.archivePath(file.path))

		if s.config.DispatchConfArchive != "" {
			paths = append(paths, s.distPath(file.path))
		}
	}

	return paths
}

// archivePath is where emergup's archive keeps the base of file.
func (s *settler) archivePath(file string) string {
	return path.Join(s.config.ArchiveDir, file)
}

// distPath is where dispatch-conf's archive keeps the base of file.
func (s *settler) distPath(file string) string {
	return path.Join(s.config.DispatchConfArchive, file) + ".dist"
}

// baseOf returns the base of file, emergup's own when the archive has a
// regular file for it, else dispatch-conf's; "" when neither has one. When
// there is no archive of dispatch-conf's, none of its paths was looked at,
// and kinds has none of them.
func (s *settler) baseOf(file string, kinds map[string]rune) string {
	switch {
	case kinds[s.archivePath(file)] == kindRegular:
		return s.archivePath(file)
	case kinds[s.distPath(file)] == kindRegular:
		return s.distPath(file)
	}

	return ""
}

// mergeOf merges file and its newest update from file's base with diff3,
// as root, which alone can read the archive; diff3 changes nothing, and
// what it writes, the content of files, goes neither to the terminal nor
// to the log.
func (s *settler) mergeOf(ctx context.Context, file fileToSettle) (merge, error) {
	var output bytes.Buffer

	command := []string{
		"diff3", "-mE", "-L", file.path, "-L", file.base, "-L", file.newest(), file.path, file.base, file.newest(),
	}

	result, err := s.env.Runner.Run(ctx, runner.Command{
		Args: command, Mode: runner.Save, Root: true, Env: nil, Watch: nil, Into: &output, Stdin: nil, Dir: "",
	})
	if err != nil {
		return merge{state: mergeFailed, conflicts: 0, output: nil},
			fmt.Errorf("could not merge %s with its update: %w", file.path, err)
	}

	switch result.ExitCode {
	case 0:
		return merge{state: mergeClean, conflicts: 0, output: output.Bytes()}, nil
	case 1:
		return merge{state: mergeConflicts, conflicts: countConflicts(output.Bytes()), output: output.Bytes()}, nil
	}

	return merge{state: mergeFailed, conflicts: 0, output: nil}, nil
}

// countConflicts counts the conflicts diff3 marked in output.
func countConflicts(output []byte) int {
	count := 0

	for line := range strings.Lines(string(output)) {
		if strings.HasPrefix(line, conflictMarker) {
			count++
		}
	}

	return count
}

// mergeWork is where the merge of a file is made.
type mergeWork struct {
	// output is the file the merge is written to.
	output string
	// root is whether the merge is made as root, in a directory only root
	// can read, or as the invoking user, in the run's directory.
	root bool
}

// workOf returns where file is merged: in the run's directory when the
// invoking user can read the file and its update, in the run's directory
// of backups, which only root can read, otherwise.
func (s *settler) workOf(file fileToSettle) mergeWork {
	if file.readable && s.runDir != "" {
		return mergeWork{output: path.Join(s.runDir, "config-files", "merged", file.path), root: false}
	}

	return mergeWork{output: path.Join(s.backupRun, "merged", file.path), root: true}
}

// mergeAndInstall merges file with its update: a merge without conflicts
// as diff3 made it, any other with command, which always runs when always
// is true; it shows the merge's differences from the file and installs it
// once the user confirms it. Under --yes nobody is there to see it, and a
// merge without conflicts is installed. It reports whether the merge was
// installed and whether to go on; when not, it returns the step's outcome.
// A merge not installed, or a command that fails, brings the question
// about the file back.
func (s *settler) mergeAndInstall(ctx context.Context, file fileToSettle, command []string,
	always bool,
) (bool, pipeline.Outcome, bool) {
	work := s.workOf(file)

	if outcome, done := s.startMerge(ctx, file, work); !done {
		return false, outcome, false
	}

	if file.merge.state != mergeClean || always {
		merged, outcome, goOn := s.runTool(ctx, file, work, command)
		if !merged {
			return false, outcome, goOn
		}
	}

	return s.confirmAndInstall(ctx, file, work)
}

// confirmAndInstall shows the merge in work as its differences from file,
// and installs it once the user confirms it; under --yes nobody is there
// to see it, and it is installed. It reports whether it was installed and
// whether to go on; when not, it returns the step's outcome. A merge not
// installed brings the question about the file back.
func (s *settler) confirmAndInstall(ctx context.Context, file fileToSettle, work mergeWork,
) (bool, pipeline.Outcome, bool) {
	if !s.env.Menu.Yes {
		s.show(ctx, file.path, work.output, work.root)

		action, err := s.env.Menu.Ask(ctx, "Install this merge in place of "+file.path+"?", installMerge, goBack)

		switch {
		case errors.Is(err, ui.ErrAborted):
			return false, pipeline.Abort(abortedRun), false
		case err != nil:
			return false, pipeline.Fail(err.Error()), false
		case action == goBack:
			return false, pipeline.Success(), true
		}
	}

	outcome, done := s.install(ctx, file, work)

	return done, outcome, done
}

// startMerge writes the merge file: diff3's merge, its conflicts marked,
// or the current file without one, for the merge command to start from.
func (s *settler) startMerge(ctx context.Context, file fileToSettle, work mergeWork) (pipeline.Outcome, bool) {
	if work.root {
		if outcome, done := s.makeDir(ctx, s.backupRun); !done {
			return outcome, false
		}
	}

	if file.merge.state == mergeClean || file.merge.state == mergeConflicts {
		return s.runAs(ctx, work.root, file.merge.output, "install", "-D", "--mode=0600", "/dev/stdin", work.output)
	}

	return s.runAs(ctx, work.root, nil, "install", "-D", "--mode=0600", "--", file.path, work.output)
}

// runTool runs tool, a merge or a graphical command, on file, attached to
// the terminal, as root or as the invoking user as work says, its
// placeholders replaced by the files' paths. It reports whether the tool
// ended well; one that cannot start or exits with 2 or more is said, and
// the question comes back; when the step cannot go on, it returns its
// outcome.
func (s *settler) runTool(ctx context.Context, file fileToSettle, work mergeWork, tool []string,
) (bool, pipeline.Outcome, bool) {
	base, outcome, done := s.baseFor(ctx, file, work, tool)
	if !done {
		return false, outcome, false
	}

	names := strings.NewReplacer(
		config.PlaceholderCurrent, file.path,
		config.PlaceholderNew, file.newest(),
		config.PlaceholderBase, base,
		config.PlaceholderOutput, work.output,
	)

	command := make([]string, 0, len(tool))
	for _, arg := range tool {
		command = append(command, names.Replace(arg))
	}

	result, err := s.env.Runner.Run(ctx, runner.Command{
		Args: command, Mode: runner.Terminal, Root: work.root, Env: nil, Watch: nil, Into: nil, Stdin: nil, Dir: "",
	})

	switch {
	case err != nil:
		s.env.Printer.Notice(err.Error())
	case result.ExitCode >= 2 || result.ExitCode < 0:
		s.env.Printer.Notice(fmt.Sprintf("%s exited with status %d", filepath.Base(command[0]), result.ExitCode))
	default:
		return true, pipeline.Success(), true
	}

	return false, pipeline.Success(), true
}

// baseFor returns the base that tool gets: /dev/null without one; the
// archive's own copy for a tool run as root; for one run as the invoking
// user, a copy of it in the run's directory, made only when the tool names
// the base, the archive being root's alone.
func (s *settler) baseFor(ctx context.Context, file fileToSettle, work mergeWork,
	tool []string,
) (string, pipeline.Outcome, bool) {
	switch {
	case file.base == "":
		return noBase, pipeline.Success(), true
	case work.root:
		return file.base, pipeline.Success(), true
	case !slices.ContainsFunc(tool, func(arg string) bool {
		return strings.Contains(arg, config.PlaceholderBase)
	}):
		return file.base, pipeline.Success(), true
	}

	content, outcome, done := s.read(ctx, true, file.base)
	if !done {
		return "", outcome, false
	}

	copied := path.Join(s.runDir, "config-files", "bases", file.path)

	outcome, done = s.runAs(ctx, false, content, "install", "-D", "--mode=0600", "/dev/stdin", copied)

	return copied, outcome, done
}

// install installs the merge in work as file, keeping the owner and mode
// the package gave the update: the merge is written into the update, which
// then replaces the file. A merge the invoking user made is read as the
// user and handed to root, which never opens a file of the user's.
func (s *settler) install(ctx context.Context, file fileToSettle, work mergeWork) (pipeline.Outcome, bool) {
	if work.root {
		return s.replace(ctx, file, func(ctx context.Context) (pipeline.Outcome, bool) {
			return s.change(ctx, "cp", "--", work.output, file.newest())
		})
	}

	content, outcome, done := s.read(ctx, false, work.output)
	if !done {
		return outcome, false
	}

	return s.replace(ctx, file, func(ctx context.Context) (pipeline.Outcome, bool) {
		return s.runAs(ctx, true, content, "cp", "--", "/dev/stdin", file.newest())
	})
}

// read returns the content of file, read as root or as the invoking user;
// it goes neither to the terminal nor to the log.
func (s *settler) read(ctx context.Context, root bool, file string) ([]byte, pipeline.Outcome, bool) {
	var content bytes.Buffer

	command := []string{catProgram, "--", file}

	outcome := runCommand(ctx, s.env, runner.Command{
		Args: command, Mode: runner.Save, Root: root, Env: nil, Watch: nil, Into: &content, Stdin: nil, Dir: "",
	}, command[0])

	return content.Bytes(), outcome, outcome.Status == pipeline.Succeeded
}

// graphicalSession reports whether the invoking user's session is
// graphical, a display named in DISPLAY or WAYLAND_DISPLAY.
func graphicalSession(env pipeline.Env) bool {
	for _, name := range []string{"DISPLAY", "WAYLAND_DISPLAY"} {
		if value, set := env.LookupEnv(name); set && value != "" {
			return true
		}
	}

	return false
}

// graphicalTools returns the actions of the graphical tools set up for
// file: in a graphical session, for a file merged as the invoking user.
func (s *settler) graphicalTools(file fileToSettle) (ui.Action, ui.Action) {
	diffTool, mergeTool := ui.Action{Key: 0, Name: ""}, ui.Action{Key: 0, Name: ""}

	if !s.graphical || len(s.config.VisualDiffCommand)+len(s.config.VisualMergeCommand) == 0 {
		return diffTool, mergeTool
	}

	if s.workOf(file).root {
		return diffTool, mergeTool
	}

	if len(s.config.VisualDiffCommand) > 0 {
		diffTool = viewInWindow
	}

	if len(s.config.VisualMergeCommand) > 0 {
		mergeTool = mergeInWindow
	}

	return diffTool, mergeTool
}

// viewGraphically shows the differences between file and its newest update
// with the graphical diff command, as the invoking user; the question comes
// back, unless the step cannot go on.
func (s *settler) viewGraphically(ctx context.Context, file fileToSettle) answered {
	_, outcome, goOn := s.runTool(ctx, file, s.workOf(file), s.config.VisualDiffCommand)

	return answered{settled: false, outcome: outcome, goOn: goOn, again: goOn}
}
