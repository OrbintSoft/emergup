// SPDX-License-Identifier: GPL-3.0-or-later

package steps

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"

	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/ui"
)

// revertUninstallStep removes, as root, what is installed of the kernel
// undone: its modules, unless a package still owns files there, and the
// files under the listed directories with the release undone in their
// names, whether they were there before the install or not, such as the
// build of an earlier attempt and its .old copy. What was added since the
// listing that install saved without the release is listed and left. It
// asks itself, once it knows what it would remove.
type revertUninstallStep struct {
	listed []string
	revert *kernelRevert
}

// Name implements pipeline.Step.
func (revertUninstallStep) Name() string { return "uninstall" }

// Title implements pipeline.Step.
func (revertUninstallStep) Title() string { return "remove the kernel undone" }

// Enabled implements pipeline.Step: the step is always on, as it asks
// before it removes anything.
func (revertUninstallStep) Enabled() bool { return true }

// ConfirmsItself implements pipeline.SelfConfirming: the step asks once it
// knows what it would remove.
func (revertUninstallStep) ConfirmsItself() bool { return true }

// Pretend implements pipeline.Step. The kernel undone is not known in a
// pretend, which reads no record: it looks at nothing.
func (s revertUninstallStep) Pretend(context.Context, pipeline.Env) ([]string, error) {
	modules := "would remove, as root, once asked: the modules of the kernel undone, unless a package still owns " +
		"files there"
	if len(s.listed) == 0 {
		return []string{modules}, nil
	}

	return []string{
		modules + ", and the files under " + s.listedDirs() + " with the release undone in their names, " +
			"there before the install or not",
		"would list what was added there since the listing that install saved without it, and leave it",
	}, nil
}

// Run implements pipeline.Step.
func (s revertUninstallStep) Run(ctx context.Context, env pipeline.Env) pipeline.Outcome {
	undone := s.revert.record.New.Release

	remove, outcome := s.undoneModules(ctx, env, undone)
	if outcome.Status != pipeline.Succeeded {
		return outcome
	}

	listed, left, outcome := s.listedOf(ctx, env, undone)
	if outcome.Status != pipeline.Succeeded {
		return outcome
	}

	remove = append(remove, listed...)

	if len(remove) > 0 {
		env.Printer.Info("what is installed of the kernel undone, " + undone + ", to remove as root:")
		pathRows(env.Printer, remove)
	}

	if len(left) > 0 {
		env.Printer.Info("added under " + s.listedDirs() + " since the install, without " + undone +
			" in their names, left as they are:")
		pathRows(env.Printer, left)
	}

	if len(remove) == 0 {
		env.Printer.Info("nothing of the kernel undone, " + undone + ", is left to remove")

		return pipeline.Success()
	}

	outcome, goOn := confirm(ctx, env, "Remove them?", removeThem, keepThem,
		"the kernel undone stays installed: you chose to keep it", nil)
	if !goOn {
		return outcome
	}

	removed := runElevated(ctx, env, slices.Concat([]string{"rm", recursiveOption, "--one-file-system", "--"}, remove),
		"rm")
	if removed.Status == pipeline.Succeeded {
		env.Printer.Info("the kernel undone, " + undone + ", is removed")
	}

	return removed
}

// undoneModules returns the modules of the kernel undone, of release, to
// remove: none when they are gone, or when a package still owns files
// there, which it says.
func (s revertUninstallStep) undoneModules(ctx context.Context, env pipeline.Env, release string,
) ([]string, pipeline.Outcome) {
	dir := path.Join(modulesDir, release)

	owners, err := packagesWithModules(ctx, env, release)
	if err != nil {
		return nil, pipeline.Fail(fmt.Sprintf("could not find the packages with modules for %s: %v", release, err))
	}

	if len(owners) > 0 {
		env.Printer.Notice(stillOwn(owners) + " files in " + dir + ", which stay: " +
			"rebuild their modules for the running kernel with modules first")

		return nil, pipeline.Success()
	}

	if _, err := fs.Lstat(env.Root, relative(dir)); errors.Is(err, fs.ErrNotExist) {
		return nil, pipeline.Success()
	}

	return []string{dir}, pipeline.Success()
}

// listedOf returns, from the files under the listed directories and the
// listing that install saved, in order, those with release in their names,
// to remove, and what was added since without it, left; see sortListed.
// Without the listing it returns nothing, and says so.
func (s revertUninstallStep) listedOf(ctx context.Context, env pipeline.Env, release string,
) ([]string, []string, pipeline.Outcome) {
	if len(s.listed) == 0 {
		return nil, nil, pipeline.Success()
	}

	if !s.revert.listed {
		env.Printer.Notice("the upgrade's backup has no listing of the files under " + s.listedDirs() +
			", which install saves: nothing there is removed")

		return nil, nil, pipeline.Success()
	}

	before, outcome := s.listingBefore(ctx, env)
	if outcome.Status != pipeline.Succeeded {
		return nil, nil, outcome
	}

	now, outcome := listUnder(ctx, env, s.listed)
	if outcome.Status != pipeline.Succeeded {
		return nil, nil, outcome
	}

	remove, left := sortListed(listedPaths(before), listedPaths(now), release)

	return remove, left, pipeline.Success()
}

// sortListed returns, in order, the files of now with release in their
// names, to remove, whether before has them or not, a directory without
// what is in it, and those of the others that before does not have, left,
// but for what is in a directory removed or left.
func sortListed(before, now []string, release string) ([]string, []string) {
	var remove, left []string

	for _, file := range slices.Sorted(slices.Values(now)) {
		if isInOneOf(file, remove) {
			continue
		}

		name := path.Base(file)

		switch {
		case name == release || holdsRelease(name, release):
			remove = append(remove, file)
		case !slices.Contains(before, file) && !isInOneOf(file, left):
			left = append(left, file)
		}
	}

	return remove, left
}

// listingBefore returns the listing that install saved in the upgrade's
// backup, read as root, neither shown nor logged.
func (s revertUninstallStep) listingBefore(ctx context.Context, env pipeline.Env) ([]byte, pipeline.Outcome) {
	file := path.Join(s.revert.backup, filesBeforeInstall)

	var listing bytes.Buffer

	outcome := runCommand(ctx, env, runner.Command{
		Args: []string{catProgram, "--", file}, Mode: runner.Save, Root: true, Env: nil, Watch: nil,
		Into: &listing, Stdin: nil, Dir: "",
	}, catProgram)
	if outcome.Status != pipeline.Succeeded {
		return nil, pipeline.Fail("could not read " + file + ": " + outcome.Reason)
	}

	return listing.Bytes(), outcome
}

// listedDirs names the listed directories.
func (s revertUninstallStep) listedDirs() string {
	return strings.Join(s.listed, ", ")
}

// listedPaths returns the paths of a listing of find, a line each.
func listedPaths(listing []byte) []string {
	return strings.FieldsFunc(string(listing), func(char rune) bool { return char == '\n' })
}

// isInOneOf reports whether file is one of dirs or is in one of them.
func isInOneOf(file string, dirs []string) bool {
	return slices.ContainsFunc(dirs, func(dir string) bool { return isUnder(file, dir) })
}

// stillOwn says that packages still own something: "a still owns", "a, b
// still own".
func stillOwn(packages []string) string {
	if len(packages) > 1 {
		return strings.Join(packages, ", ") + " still own"
	}

	return strings.Join(packages, ", ") + " still owns"
}

// pathRows writes each of paths in a row of its own.
func pathRows(printer ui.Printer, paths []string) {
	for _, each := range paths {
		printer.Row(ui.KindPlain, each)
	}
}
