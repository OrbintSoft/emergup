// SPDX-License-Identifier: GPL-3.0-or-later

package steps

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/OrbintSoft/emergup/internal/config"
	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/ui"
)

// srcDir holds the installed kernel trees, each in a directory whose name
// starts with treePrefix.
const (
	srcDir     = "/usr/src"
	treePrefix = "linux-"
)

// offerKeys are the keys of the newer trees at the question of the other
// trees, the newest first: there are no more than nine of them.
const offerKeys = "123456789"

// unknownVersion is shown for the version of a tree that is not known.
const unknownVersion = "unknown"

// errNoRunningVersion is the error of a running kernel whose version is
// not known: it cannot be compared with the trees.
var errNoRunningVersion = errors.New("could not tell the version of the running kernel")

// The patterns of a version in a kernel tree's Makefile, the start of a
// kernel release as uname -r says it, and a release candidate.
var (
	makefileLine = regexp.MustCompile(`(?m)^(VERSION|PATCHLEVEL|SUBLEVEL|EXTRAVERSION)[ \t]*=[ \t]*(\S*)[ \t]*$`)
	releaseStart = regexp.MustCompile(`^([0-9]+)\.([0-9]+)(?:\.([0-9]+))?(-rc[0-9]+)?`)
	candidate    = regexp.MustCompile(`^-rc([0-9]+)`)
)

// kernelTree is an installed kernel tree.
type kernelTree struct {
	// name is its directory in srcDir: "linux-6.12.8-gentoo".
	name string
	// pkg is the installed package that owns it, with its version; ""
	// for none.
	pkg string
	// version is its version: its package's, or else its Makefile's; shown
	// is that version as written, "" when it is not known.
	version packageVersion
	shown   string
}

// path returns the tree's directory.
func (t kernelTree) path() string { return path.Join(srcDir, t.name) }

// selectStep chooses the installed tree to build, one newer than the
// running kernel, and makes it the tree of eselect kernel. With no newer
// tree, it leaves the run nothing to do.
type selectStep struct {
	config  config.Step
	running runningKernel
}

// Name implements pipeline.Step.
func (selectStep) Name() string { return "select" }

// Title implements pipeline.Step.
func (selectStep) Title() string { return "choose the tree to build" }

// Enabled implements pipeline.Step.
func (s selectStep) Enabled() bool { return s.config.Enabled }

// ConfirmsItself implements pipeline.SelfConfirming: the step asks which
// tree to select.
func (selectStep) ConfirmsItself() bool { return true }

// Pretend implements pipeline.Step. It looks at the trees installed now:
// sources may install a newer one before the step runs.
func (s selectStep) Pretend(ctx context.Context, env pipeline.Env) ([]string, error) {
	_, newer, err := s.survey(ctx, env)
	if err != nil {
		return nil, err
	}

	if len(newer) == 0 {
		return []string{s.noneNewer() + ": the run would end here"}, nil
	}

	return []string{
		s.newerCount(len(newer)) + ": would offer the newest, " + newer[0].name,
		"then, once chosen: " + strings.Join(s.command(newer[0]), " "),
	}, nil
}

// Run implements pipeline.Step.
func (s selectStep) Run(ctx context.Context, env pipeline.Env) pipeline.Outcome {
	trees, newer, err := s.survey(ctx, env)
	if err != nil {
		return pipeline.Fail(err.Error())
	}

	if len(newer) == 0 {
		return pipeline.NothingLeft(s.noneNewer())
	}

	env.Printer.Info(s.newerCount(len(newer)))

	tree, outcome, chosen := s.choose(ctx, env, trees, newer)
	if !chosen {
		return outcome
	}

	command := s.command(tree)

	return runElevated(ctx, env, command, command[0])
}

// survey returns the installed trees, the oldest first, and those newer
// than the running kernel, the newest first.
func (s selectStep) survey(ctx context.Context, env pipeline.Env) ([]kernelTree, []kernelTree, error) {
	running, err := s.runningVersion(env.Root)
	if err != nil {
		return nil, nil, err
	}

	trees, err := installedTrees(ctx, env)
	if err != nil {
		return nil, nil, err
	}

	var newer []kernelTree

	for _, tree := range trees {
		if tree.shown != "" && compareVersions(tree.version, running) > 0 {
			newer = append(newer, tree)
		}
	}

	slices.SortStableFunc(newer, func(left, right kernelTree) int { return byVersion(right, left) })

	return trees, newer, nil
}

// runningVersion returns the version of the running kernel: that of its
// tree when it is known, as for the installed trees, or else that of its
// release.
func (s selectStep) runningVersion(root fs.FS) (packageVersion, error) {
	if s.running.tree != "" {
		if version, shown := treeVersion(root, s.running.tree, s.running.pkg); shown != "" {
			return version, nil
		}
	}

	if version, known := parseVersion(releaseVersion(s.running.release)); known {
		return version, nil
	}

	return packageVersion{numbers: nil, letter: "", suffixes: nil, revision: ""},
		fmt.Errorf("%w, %s", errNoRunningVersion, s.running.release)
}

// choose asks which newer tree to select, the newest being the usual
// answer, and returns it; or, when the user chose none, the step's
// outcome. Ctrl-C and the end of the input stop the run, as the abort
// does.
func (s selectStep) choose(ctx context.Context, env pipeline.Env, trees, newer []kernelTree,
) (kernelTree, pipeline.Outcome, bool) {
	var none kernelTree

	selectIt := ui.Action{Key: 'y', Name: "select it"}
	other := ui.Action{Key: 'o', Name: "choose another newer tree"}
	list := ui.Action{Key: 'l', Name: "list the installed trees"}
	abort := ui.Action{Key: 'a', Name: abortAction}

	actions := []ui.Action{selectIt}
	if len(newer) > 1 {
		actions = append(actions, other)
	}

	actions = append(actions, list, abort)

	for {
		action, err := env.Menu.Ask(ctx, "Select the newest, "+newer[0].name+"?", actions...)

		switch {
		case err != nil:
			return none, unanswered(err), false
		case action == abort:
			return none, pipeline.Abort(abortedRun), false
		case action == list:
			s.list(env.Printer, trees, newer)
		case action == other:
			tree, chosen, err := chooseOther(ctx, env, newer)

			switch {
			case err != nil:
				return none, unanswered(err), false
			case chosen:
				return tree, pipeline.Success(), true
			}
		default:
			return newer[0], pipeline.Success(), true
		}
	}
}

// unanswered returns the outcome of a step whose question was not
// answered, as err says: the user stopped the run, or the question failed.
func unanswered(err error) pipeline.Outcome {
	if errors.Is(err, ui.ErrAborted) {
		return pipeline.Abort(abortedRun)
	}

	return pipeline.Fail(err.Error())
}

// chooseOther asks which of the newer trees to select, with a key for
// each of the newest, and returns it; or reports that the user went back
// to the question before.
func chooseOther(ctx context.Context, env pipeline.Env, newer []kernelTree) (kernelTree, bool, error) {
	var none kernelTree

	offered := newer[:min(len(newer), len(offerKeys))]
	actions := make([]ui.Action, 0, len(offered)+1)

	for index, row := range treeRows(offered, func(kernelTree) string { return "" }) {
		key := rune(offerKeys[index])
		env.Printer.Row(ui.KindPlain, string(key)+"  "+row)
		actions = append(actions, ui.Action{Key: key, Name: offered[index].name})
	}

	if len(newer) > len(offered) {
		env.Printer.Notice(fmt.Sprintf("only the %d newest are offered: l lists them all", len(offered)))
	}

	back := ui.Action{Key: 'b', Name: "back to the question"}

	action, err := env.Menu.Choose(ctx, "Which newer tree to select?", append(actions, back)...)
	if err != nil {
		return none, false, err //nolint:wrapcheck // ui.ErrAborted, which the caller looks for.
	}

	index := slices.Index(actions, action)
	if index < 0 {
		return none, false, nil
	}

	return offered[index], true, nil
}

// list writes the installed trees, marking the running kernel's and the
// newer ones.
func (s selectStep) list(printer ui.Printer, trees, newer []kernelTree) {
	mark := func(tree kernelTree) string {
		switch {
		case tree.path() == s.running.tree:
			return "running"
		case slices.ContainsFunc(newer, func(other kernelTree) bool { return other.name == tree.name }):
			return "newer"
		}

		return ""
	}

	for _, row := range treeRows(trees, mark) {
		printer.Row(ui.KindPlain, row)
	}
}

// treeRows returns a row for each of trees, in columns: its name, its
// version and its package, followed by what mark says of it, if anything.
func treeRows(trees []kernelTree, mark func(kernelTree) string) []string {
	shown := func(tree kernelTree) string {
		if tree.shown == "" {
			return unknownVersion
		}

		return tree.shown
	}

	nameWidth, versionWidth := 0, 0
	for _, tree := range trees {
		nameWidth, versionWidth = max(nameWidth, len(tree.name)), max(versionWidth, len(shown(tree)))
	}

	rows := make([]string, 0, len(trees))

	for _, tree := range trees {
		description := tree.pkg
		if description == "" {
			description = "no package"
		}

		if marked := mark(tree); marked != "" {
			description += ", " + marked
		}

		rows = append(rows, fmt.Sprintf("%-*s  %-*s  %s", nameWidth, tree.name, versionWidth, shown(tree), description))
	}

	return rows
}

// command returns the command line that makes tree the one of eselect
// kernel.
func (s selectStep) command(tree kernelTree) []string {
	return slices.Concat(s.config.Command, []string{tree.name})
}

// noneNewer says that no installed tree is newer than the running kernel.
func (s selectStep) noneNewer() string {
	return "no installed tree is newer than the running kernel, " + s.running.release
}

// newerCount says how many installed trees are newer than the running
// kernel.
func (s selectStep) newerCount(count int) string {
	if count == 1 {
		return "1 installed tree is newer than the running kernel, " + s.running.release
	}

	return fmt.Sprintf("%d installed trees are newer than the running kernel, %s", count, s.running.release)
}

// installedTrees returns the kernel trees installed in srcDir, the oldest
// first, those of an unknown version before the others. The query of their
// packages changes nothing, so it runs unprivileged.
func installedTrees(ctx context.Context, env pipeline.Env) ([]kernelTree, error) {
	trees, err := treeDirs(env.Root)
	if err != nil || len(trees) == 0 {
		return nil, err
	}

	paths := make([]string, 0, len(trees))
	for _, tree := range trees {
		paths = append(paths, tree.path())
	}

	owners, err := ownersOf(ctx, env.Runner, paths...)
	if err != nil {
		return nil, fmt.Errorf("could not find the packages of the kernel trees: %w", err)
	}

	packages := map[string]string{}

	for _, owner := range owners {
		for _, file := range owner.files {
			packages[file] = owner.pkg
		}
	}

	for index := range trees {
		tree := &trees[index]
		tree.pkg = packages[tree.path()]
		tree.version, tree.shown = treeVersion(env.Root, tree.path(), tree.pkg)
	}

	slices.SortStableFunc(trees, byVersion)

	return trees, nil
}

// treeDirs returns the trees whose directories are in srcDir on root, by
// name, without their package and version; none when there is no srcDir.
func treeDirs(root fs.FS) ([]kernelTree, error) {
	entries, err := fs.ReadDir(root, strings.TrimPrefix(srcDir, "/"))

	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("could not list the kernel trees: %w", err)
	}

	var trees []kernelTree

	for _, entry := range entries {
		if entry.IsDir() && strings.HasPrefix(entry.Name(), treePrefix) {
			var tree kernelTree

			tree.name = entry.Name()
			trees = append(trees, tree)
		}
	}

	return trees, nil
}

// byVersion orders left and right by their versions, the oldest first,
// those not known before the others.
func byVersion(left, right kernelTree) int {
	switch {
	case left.shown == "" && right.shown == "":
		return 0
	case left.shown == "":
		return -1
	case right.shown == "":
		return 1
	}

	return compareVersions(left.version, right.version)
}

// treeVersion returns the version of the tree at dir, owned by the
// installed package pkg, "" for none: the package's version, or else that
// of its Makefile; and that version as written, "" when it is not known.
func treeVersion(root fs.FS, dir, pkg string) (packageVersion, string) {
	_, shown := splitPackage(pkg)
	if shown == "" {
		shown = makefileVersion(root, dir)
	}

	version, known := parseVersion(shown)
	if !known {
		return version, ""
	}

	return version, shown
}

// makefileVersion returns the version that the Makefile of the tree at
// dir sets, written as a package's: "6.13_rc3" for the version 6, the
// patch level 13, the sublevel 0 and the extra version -rc3. It is ""
// when the Makefile cannot be read.
func makefileVersion(root fs.FS, dir string) string {
	data, err := fs.ReadFile(root, strings.TrimPrefix(path.Join(dir, "Makefile"), "/"))
	if err != nil {
		return ""
	}

	parts := map[string]string{}
	for _, match := range makefileLine.FindAllStringSubmatch(string(data), -1) {
		parts[match[1]] = match[2]
	}

	// Without a version or a patch level, the version written is not one.
	return kernelVersion(parts["VERSION"], parts["PATCHLEVEL"], parts["SUBLEVEL"], parts["EXTRAVERSION"])
}

// releaseVersion returns the version of a kernel release, as uname -r
// says it, written as a package's: "6.12.5" for "6.12.5-gentoo"; "" when
// the release does not start with a version.
func releaseVersion(release string) string {
	match := releaseStart.FindStringSubmatch(release)
	if match == nil {
		return ""
	}

	return kernelVersion(match[1], match[2], match[3], match[4])
}

// kernelVersion writes the parts of a kernel's version as a package's
// version: a sublevel of 0 is left out, as the release candidates are
// numbered, and an extra version -rcN becomes _rcN; any other extra
// version is not part of it.
func kernelVersion(version, patchlevel, sublevel, extra string) string {
	text := version + "." + patchlevel
	if sublevel != "" && sublevel != "0" {
		text += "." + sublevel
	}

	if match := candidate.FindStringSubmatch(extra); match != nil {
		text += "_rc" + match[1]
	}

	return text
}
