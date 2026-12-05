// SPDX-License-Identifier: GPL-3.0-or-later

package steps

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/OrbintSoft/emergup/internal/ai"
	"github.com/OrbintSoft/emergup/internal/config"
	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/ui"
)

// keptAlways counts the kernels clean keeps whatever it is set to: the new
// one and the running one.
const keptAlways = 2

// The options of emerge that clean runs with: to keep a slot in the world
// set, to take it out, and to remove the slots taken out while the world
// set keeps the others. Given atoms, emerge --depclean otherwise ignores
// the world set for the packages they match, and would remove the kept
// trees too.
const (
	keepOption     = "--noreplace"
	takeOutOption  = "--deselect"
	depcleanOption = "--depclean"
	worldKept      = "--deselect=n"
)

// placeholderSlots stands for the slots of the sources in what Pretend
// says.
const placeholderSlots = "<package>:<slot>..."

// cleanStep cleans up after the upgrade, keeping Keep kernels: the new
// one, the running one, then the newest older ones. In the world set it
// keeps the slots of their sources, and takes out those of the other trees
// older than the new kernel, which a depclean then removes. What Portage
// does not own of the kernels not kept, the cleaner removes, or else
// emergup lists it.
type cleanStep struct {
	config config.KernelClean
	// listed are the directories where the kernels are installed, in
	// which the files of the kernels not kept are found.
	listed  config.Entries
	upgrade *kernelUpgrade
}

// installedSlot is a tree of the kernels' sources installed: its package,
// with its version, which the version is read from, and its slot.
type installedSlot struct {
	pkg     string
	version packageVersion
	slot    string
}

// atom returns the atom of the slot: "sys-kernel/gentoo-sources:6.12.5".
func (i installedSlot) atom() string { return packageName(i.pkg) + ":" + i.slot }

// sourcesSlots are the installed trees of the packages of the new kernel's
// and the running kernel's sources, newest first, as clean sorts them.
type sourcesSlots struct {
	// kept are kept in the world set; takenOut, older than the new kernel,
	// are taken out of it; newer, not older than the new kernel, such as a
	// tree of another package of the same version, are left as they are.
	kept, takenOut, newer []installedSlot
	// packages are the packages whose trees these are.
	packages []string
}

// Name implements pipeline.Step.
func (cleanStep) Name() string { return "clean" }

// Title implements pipeline.Step.
func (cleanStep) Title() string { return "clean up the older kernels" }

// Enabled implements pipeline.Step.
func (s cleanStep) Enabled() bool { return s.config.Enabled }

// RuledOut implements pipeline.MayBeRuledOut: once install or a later step
// failed, the new kernel may not boot, and the older ones stay.
func (cleanStep) RuledOut(report pipeline.Report) string {
	failed := failedFrom(report, installName)
	if failed == "" {
		return ""
	}

	return failed + " failed: the older kernels stay, as the new one may not boot"
}

// Pretend implements pipeline.Step. Which trees it would keep depends on
// the tree chosen: it says how it would choose them.
func (s cleanStep) Pretend(_ context.Context, env pipeline.Env) ([]string, error) {
	placeholder := []string{placeholderSlots}

	lines := []string{
		s.keeping(),
		"would keep their trees in the world set, as root: " + strings.Join(s.emerge(keepOption, placeholder), " ") +
			", and take out those of the other trees older than the new kernel: " +
			strings.Join(s.emerge(takeOutOption, placeholder), " "),
		"then would show what " + strings.Join(s.depclean(env, true, placeholder), " ") +
			" would remove, and ask; once confirmed, as root: " + strings.Join(s.depclean(env, false, placeholder), " "),
	}

	if len(s.config.Cleaner) > 0 {
		lines = append(lines, "then would ask whether to run, as root: "+runner.CommandLine(s.cleaner()))
	} else {
		lines = append(lines, "then would list what is left of the kernels not kept, in "+
			strings.Join(append([]string{modulesDir}, s.listed...), ", ")+" and their trees, and remove none of it")
	}

	return append(lines, "would not run once install or a later step failed"), nil
}

// Run implements pipeline.Step.
func (s cleanStep) Run(ctx context.Context, env pipeline.Env) pipeline.Outcome {
	tree := s.upgrade.tree
	if tree.name == "" {
		return pipeline.Fail(errNoTree.Error())
	}

	release, err := builtRelease(env.Root, tree)
	if err != nil {
		return pipeline.Fail(err.Error())
	}

	slots, err := s.slots(ctx, env)
	if err != nil {
		return pipeline.Fail(err.Error())
	}

	if outcome := s.cleanSources(ctx, env, slots); outcome.Status != pipeline.Succeeded {
		return outcome
	}

	if len(s.config.Cleaner) > 0 {
		return s.runCleaner(ctx, env)
	}

	return s.listLeftovers(ctx, env, slots, release)
}

// keeping says how many kernels clean would keep, and which.
func (s cleanStep) keeping() string {
	kept := fmt.Sprintf("would keep %d kernels: the new one", s.config.Keep)
	running := "the running one, " + s.upgrade.running.release

	switch older := s.config.Keep - keptAlways; older {
	case 0:
		return kept + " and " + running
	case 1:
		return kept + ", " + running + ", and the newest older one"
	default:
		return fmt.Sprintf("%s, %s, and the %d newest older ones", kept, running, older)
	}
}

// slots returns the installed trees of the packages of the new kernel's
// and the running kernel's sources, sorted, by their slots as Portage
// recorded them.
func (s cleanStep) slots(ctx context.Context, env pipeline.Env) (sourcesSlots, error) {
	var sorted sourcesSlots

	for _, pkg := range []string{s.upgrade.tree.pkg, s.upgrade.running.pkg} {
		if name := packageName(pkg); pkg != "" && !slices.Contains(sorted.packages, name) {
			sorted.packages = append(sorted.packages, name)
		}
	}

	if len(sorted.packages) == 0 {
		return sorted, nil
	}

	installed, err := s.installedSlots(ctx, env, sorted.packages)
	if err != nil {
		return sourcesSlots{}, err
	}

	return s.sortSlots(sorted, installed), nil
}

// sortSlots sorts installed, the trees of the packages of sorted, newest
// first, into sorted, which it returns: the new kernel's and the running
// kernel's are kept, then the newest older ones until clean keeps as many
// kernels as it is set to; the other older ones are taken out.
func (s cleanStep) sortSlots(sorted sourcesSlots, installed []installedSlot) sourcesSlots {
	older := s.config.Keep - keptAlways

	for _, each := range installed {
		switch {
		case each.pkg == s.upgrade.tree.pkg, each.pkg == s.upgrade.running.pkg:
			sorted.kept = append(sorted.kept, each)
		case compareVersions(each.version, s.upgrade.tree.version) >= 0:
			sorted.newer = append(sorted.newer, each)
		case older > 0:
			sorted.kept = append(sorted.kept, each)
			older--
		default:
			sorted.takenOut = append(sorted.takenOut, each)
		}
	}

	return sorted
}

// installedSlots returns the installed trees of packages, newest first,
// each with its slot without the subslot.
func (cleanStep) installedSlots(ctx context.Context, env pipeline.Env, packages []string) ([]installedSlot, error) {
	database, err := packageDatabase(ctx, env.Runner)
	if err != nil {
		return nil, err
	}

	entries, err := databaseEntries(env.Root, database)
	if err != nil {
		return nil, err
	}

	var installed []installedSlot

	for _, pkg := range entries {
		name, shown := splitPackage(pkg)
		if !slices.Contains(packages, name) {
			continue
		}

		// The version that ends the name of an entry is one.
		version, _ := parseVersion(shown)

		slot, err := slotOf(env.Root, database, pkg)
		if err != nil {
			return nil, err
		}

		installed = append(installed, installedSlot{pkg: pkg, version: version, slot: slot})
	}

	slices.SortStableFunc(installed, func(left, right installedSlot) int {
		return compareVersions(right.version, left.version)
	})

	return installed, nil
}

// cleanSources keeps the slots of the trees kept in the world set, takes
// out those of the older ones, then asks whether to remove them, once a
// depclean has shown what it would remove. It returns how it went: a
// depclean that removes nothing goes on.
func (s cleanStep) cleanSources(ctx context.Context, env pipeline.Env, slots sourcesSlots) pipeline.Outcome {
	switch installed := len(slots.kept) + len(slots.takenOut) + len(slots.newer); {
	case len(slots.packages) == 0:
		env.Printer.Info("no package owns the new kernel's tree, nor the running one's: nothing to keep in the world set")

		return pipeline.Success()
	case installed < keptAlways:
		env.Printer.Info(strings.Join(slots.packages, " and ") +
			" has a single tree installed: nothing to keep in the world set")

		return pipeline.Success()
	}

	kept, takenOut := atoms(slots.kept), atoms(slots.takenOut)

	env.Printer.Info("the trees kept in the world set: " + strings.Join(kept, ", "))

	if len(takenOut) > 0 {
		env.Printer.Info("the trees older than the new kernel taken out of it: " + strings.Join(takenOut, ", "))
	}

	if len(slots.newer) > 0 {
		env.Printer.Info("left as they are, not older than the new kernel: " + strings.Join(atoms(slots.newer), ", "))
	}

	if outcome := s.runEmerge(ctx, env, s.emerge(keepOption, kept)); outcome.Status != pipeline.Succeeded {
		return outcome
	}

	if len(takenOut) == 0 {
		env.Printer.Info("no other tree is older than the new kernel: nothing to take out of the world set")

		return pipeline.Success()
	}

	if outcome := s.runEmerge(ctx, env, s.emerge(takeOutOption, takenOut)); outcome.Status != pipeline.Succeeded {
		return outcome
	}

	return s.removeTakenOut(ctx, env, takenOut)
}

// removeTakenOut shows what the depclean of the trees taken out of the
// world set would remove, asks, then removes them. Kept, they stay until
// a depclean.
func (s cleanStep) removeTakenOut(ctx context.Context, env pipeline.Env, takenOut []string) pipeline.Outcome {
	outcome := pretended{
		command:     func(env pipeline.Env, pretend bool) []string { return s.depclean(env, pretend, takenOut) },
		nothing:     nothingToUnmerge,
		nothingDone: "the depclean would remove none of the trees taken out of the world set",
		question:    "Remove these kernel sources?",
		goOn:        removeThem,
		skip:        ui.Action{Key: 's', Name: "keep them"},
		skipped: "the trees taken out of the world set stay installed: you chose to keep them, and the next " +
			"depclean removes them",
		assistant: nil,
		explain:   ai.ExplainDepclean,
	}.run(ctx, env)

	if outcome.Status == pipeline.Skipped {
		env.Printer.Info(outcome.Reason)

		return pipeline.Success()
	}

	return outcome
}

// atoms returns the atoms of slots.
func atoms(slots []installedSlot) []string {
	all := make([]string, 0, len(slots))
	for _, each := range slots {
		all = append(all, each.atom())
	}

	return all
}

// emerge returns the command of clean with option, then atoms.
func (s cleanStep) emerge(option string, atoms []string) []string {
	return slices.Concat(s.config.Command, []string{option}, atoms)
}

// depclean returns the depclean of atoms alone, which keeps what the world
// set holds, with --pretend or not.
func (s cleanStep) depclean(env pipeline.Env, pretend bool, atoms []string) []string {
	command := slices.Concat(s.config.Command, []string{depcleanOption, worldKept})
	if pretend {
		command = append(command, pretendOption)
	}

	return slices.Concat(command, []string{colorOption(env)}, atoms)
}

// runEmerge runs command, one of emerge, as root.
func (s cleanStep) runEmerge(ctx context.Context, env pipeline.Env, command []string) pipeline.Outcome {
	return runElevated(ctx, env, command, path.Base(s.config.Command[0]))
}

// cleaner returns the cleaner's command, with how many kernels clean
// keeps in place of its placeholder.
func (s cleanStep) cleaner() []string {
	command := make([]string, 0, len(s.config.Cleaner))
	for _, arg := range s.config.Cleaner {
		command = append(command, strings.ReplaceAll(arg, config.PlaceholderKeep, strconv.Itoa(s.config.Keep)))
	}

	return command
}

// runCleaner asks whether to run the cleaner, then runs it as root.
func (s cleanStep) runCleaner(ctx context.Context, env pipeline.Env) pipeline.Outcome {
	command := s.cleaner()

	env.Printer.Info("the cleaner removes, as root, what Portage does not own of the kernels not kept: " +
		runner.CommandLine(command))

	outcome, goOn := confirm(ctx, env, "Run the cleaner?", ui.Action{Key: 'y', Name: "run it"},
		ui.Action{Key: 's', Name: "skip it"}, "the cleaner did not run: you chose to skip it", nil)
	if goOn {
		return runElevated(ctx, env, command, path.Base(command[0]))
	}

	if outcome.Status == pipeline.Skipped {
		env.Printer.Info(outcome.Reason)

		return pipeline.Success()
	}

	return outcome
}

// leftover is what is left of a kernel not kept: its release, and its
// files, its modules first.
type leftover struct {
	release string
	files   []string
}

// listLeftovers lists what is left of the kernels not kept: those of
// /lib/modules but the running one and the new one, release, whose trees
// no package kept, or newer than the new kernel, owns.
func (s cleanStep) listLeftovers(ctx context.Context, env pipeline.Env, slots sourcesSlots, release string,
) pipeline.Outcome {
	leftovers, err := s.leftovers(ctx, env, slots, release)
	if err != nil {
		return pipeline.Fail(err.Error())
	}

	if len(leftovers) == 0 {
		env.Printer.Info("nothing is left of the kernels not kept")
	} else {
		env.Printer.Info("what is left of the kernels not kept, for a cleaner set in [kernel.steps.clean] to " +
			"remove: emergup removes none of it")

		for _, each := range leftovers {
			env.Printer.Row(ui.KindPlain, each.release+": "+strings.Join(each.files, ", "))
		}
	}

	for _, dir := range s.listed {
		if _, err := fs.ReadDir(env.Root, relative(dir)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			env.Printer.Info(fmt.Sprintf("could not look in %s for the kernels not kept: %v", dir, err))
		}
	}

	return pipeline.Success()
}

// leftovers returns what is left of the kernels not kept, by release.
func (s cleanStep) leftovers(ctx context.Context, env pipeline.Env, slots sourcesSlots, release string,
) ([]leftover, error) {
	releases, err := s.otherReleases(env.Root, release)
	if err != nil {
		return nil, err
	}

	trees := map[string]string{}

	var left []string

	for _, name := range releases {
		if tree := s.leftTree(env.Root, name); tree != "" {
			trees[name] = tree
			left = append(left, tree)
		}
	}

	kept, err := keptTrees(ctx, env, slots, left)
	if err != nil {
		return nil, err
	}

	leftovers := make([]leftover, 0, len(releases))

	for _, name := range releases {
		tree := trees[name]
		if slices.Contains(kept, tree) {
			continue
		}

		files := append([]string{path.Join(modulesDir, name)}, s.installedFiles(env.Root, name)...)
		if tree != "" {
			files = append(files, tree)
		}

		leftovers = append(leftovers, leftover{release: name, files: files})
	}

	return leftovers, nil
}

// otherReleases returns the releases whose modules are in /lib/modules on
// root, but the running kernel's and the new kernel's, release.
func (s cleanStep) otherReleases(root fs.FS, release string) ([]string, error) {
	entries, err := fs.ReadDir(root, relative(modulesDir))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("could not list the kernels' modules: %w", err)
	}

	var releases []string

	for _, entry := range entries {
		if name := entry.Name(); entry.IsDir() && name != release && name != s.upgrade.running.release {
			releases = append(releases, name)
		}
	}

	return releases, nil
}

// leftTree returns the tree of the kernel of release, as its build link
// names it, when it is still there; "" when it is not.
func (cleanStep) leftTree(root fs.FS, release string) string {
	tree, _ := builtFrom(root, release)
	if tree == "" {
		return ""
	}

	if _, err := fs.Stat(root, relative(tree)); err != nil {
		return ""
	}

	return tree
}

// keptTrees returns those of trees that a package kept, or newer than the
// new kernel, owns.
func keptTrees(ctx context.Context, env pipeline.Env, slots sourcesSlots, trees []string) ([]string, error) {
	if len(trees) == 0 {
		return nil, nil
	}

	owners, err := ownersOf(ctx, env, "the packages of the kernels' trees", trees...)
	if err != nil {
		return nil, fmt.Errorf("could not find the packages of the kernels' trees: %w", err)
	}

	kept := slices.Concat(slots.kept, slots.newer)

	var owned []string

	for _, owner := range owners {
		if slices.ContainsFunc(kept, func(each installedSlot) bool { return each.pkg == owner.pkg }) {
			owned = append(owned, owner.files...)
		}
	}

	return owned, nil
}

// installedFiles returns the files of the kernel of release in the listed
// directories, those named for it, such as vmlinuz-<release> and
// initramfs-<release>.img in /boot.
func (s cleanStep) installedFiles(root fs.FS, release string) []string {
	var files []string

	for _, dir := range s.listed {
		// A directory that cannot be read, which listLeftovers says, has
		// those of its files that were read.
		entries, _ := fs.ReadDir(root, relative(dir))

		for _, entry := range entries {
			name := entry.Name()
			if holdsRelease(name, release) {
				files = append(files, path.Join(dir, name))
			}
		}
	}

	return files
}

// holdsRelease reports whether the file name holds the kernel release
// after a dash, at its end or before a dot, as vmlinuz-<release> and
// initramfs-<release>.img do; not a longer release that starts with it,
// such as <release>-r1.
func holdsRelease(name, release string) bool {
	return strings.HasSuffix(name, "-"+release) || strings.Contains(name, "-"+release+".")
}
