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
	"time"
	"unicode"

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

// cleanName is the name of the clean step.
const cleanName = "clean"

// placeholderSlots stands for the slots of the sources in what Pretend
// says.
const placeholderSlots = "<package>:<slot>..."

// cleanStep cleans up after the upgrade, keeping Keep kernels of those
// installed, with their modules in /lib/modules: the new one, the running
// one, then the newest older ones. In the world set it keeps the slots of
// their sources, and takes out those of the other trees older than the new
// kernel, built or not, which a depclean then removes. What Portage does
// not own of the kernels not kept, the cleaner removes, or else emergup
// lists it.
type cleanStep struct {
	config config.KernelClean
	// listed are the directories where the kernels are installed, in
	// which the files of the kernels not kept are found.
	listed config.Entries
	// bootloader is the bootloader step's configuration, run again once
	// kernels are removed.
	bootloader config.KernelBootloader
	upgrade    *kernelUpgrade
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

// kernelChoice is how clean sorts the kernels installed, by their
// releases, but the new one and the running one, which it always keeps:
// the older ones it keeps, newest first, those it does not keep, and those
// not older than the new kernel, which it leaves as they are.
type kernelChoice struct {
	kept, notKept, newer []string
}

// installedKernel is a kernel installed: its release, the version that
// starts the release, whether it starts with one, and when its modules'
// directory last changed.
type installedKernel struct {
	release   string
	version   packageVersion
	versioned bool
	changed   time.Time
}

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
func (cleanStep) Name() string { return cleanName }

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
			", and take out those of the other trees older than the new kernel, built or not: " +
			strings.Join(s.emerge(takeOutOption, placeholder), " "),
		"then would show what " + strings.Join(s.depclean(env, true, placeholder), " ") +
			" would remove, and ask; once confirmed, as root: " + strings.Join(s.depclean(env, false, placeholder), " "),
	}

	if len(s.config.Cleaner) > 0 {
		lines = append(lines, "then would ask whether to run, as root: "+runner.CommandLine(s.cleaner()))
	} else {
		lines = append(lines, "then would list what is left of the kernels not kept, in "+
			strings.Join(append([]string{modulesDir}, s.listed...), ", ")+" and their trees, but what a package "+
			"owns, and ask; once confirmed, as root: rm --recursive --one-file-system -- <file>...")
	}

	if s.bootloader.Enabled {
		lines = append(lines, s.updating())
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

	s.upgrade.removed, s.upgrade.bootloaderLeft = nil, ""

	choice, err := s.chooseKernels(env.Root, release)
	if err != nil {
		return pipeline.Fail(err.Error())
	}

	slots, err := s.slots(ctx, env, choice)
	if err != nil {
		return pipeline.Fail(err.Error())
	}

	if outcome := s.cleanSources(ctx, env, slots); outcome.Status != pipeline.Succeeded {
		return outcome
	}

	return s.removeKernels(ctx, env, release, choice)
}

// removeKernels removes the kernels of choice not kept, with the cleaner
// when one is set, release being the new kernel's, then updates the
// bootloader's configuration once the removal ran: the kernels removed are
// those emergup removed, or, after the cleaner or a removal that failed,
// those whose modules left /lib/modules. A removal that failed may have
// removed what the configuration names, which is updated even when no
// kernel's modules left.
func (s cleanStep) removeKernels(ctx context.Context, env pipeline.Env, release string, choice kernelChoice,
) pipeline.Outcome {
	installed := installedReleases(env.Root)
	kept := s.keptReleases(release, choice.kept)

	var (
		removed []string
		outcome pipeline.Outcome
		ran     bool
	)

	if len(s.config.Cleaner) > 0 {
		kept = s.keptReleases(release, nil)
		outcome, ran = s.runCleaner(ctx, env)
	} else {
		removed, outcome = s.removeLeftovers(ctx, env, choice)
		ran = len(removed) > 0
	}

	failed := outcome.Status != pipeline.Succeeded
	if failed || len(s.config.Cleaner) > 0 {
		removed = goneReleases(installed, env)
	}

	if ran {
		s.updateBootloader(ctx, env, kept, removed, failed)
	}

	return outcome
}

// updating says how clean would update the bootloader's configuration
// once kernels are removed.
func (s cleanStep) updating() string {
	update := "then, once kernels are removed or a removal failed, would "
	if len(s.bootloader.Command) > 0 {
		update += "run again, as root: " + runner.CommandLine(s.bootloader.Command) + ", say how GRUB's menu " +
			"changed, and "
	}

	return update + "check, as root, that one of " + strings.Join(s.bootloader.CheckFiles, ", ") +
		" names the kernels kept and none of those removed"
}

// keeping says how many kernels clean would keep, and which.
func (s cleanStep) keeping() string {
	kept := fmt.Sprintf("would keep %d of the kernels installed in %s: the new one", s.config.Keep, modulesDir)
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

// chooseKernels sorts the kernels installed on root, whose modules are in
// /lib/modules, but the new one, of release, and the running one: those
// not older than the new kernel, by the versions that start their
// releases, are left as they are; of the older ones, sorted by those
// versions, then by when their modules' directories last changed, newest
// first, it keeps as many as clean keeps beside the new and the running
// one.
func (s cleanStep) chooseKernels(root fs.FS, release string) (kernelChoice, error) {
	kernels, err := s.otherKernels(root, release)
	if err != nil {
		return kernelChoice{}, err
	}

	newVersion, newVersioned := parseVersion(releaseVersion(release))

	var (
		choice kernelChoice
		older  []installedKernel
	)

	for _, kernel := range kernels {
		if kernel.versioned && newVersioned && compareVersions(kernel.version, newVersion) > 0 {
			choice.newer = append(choice.newer, kernel.release)
		} else {
			older = append(older, kernel)
		}
	}

	slices.SortStableFunc(older, newestKernelFirst)

	for index, kernel := range older {
		if index < s.config.Keep-keptAlways {
			choice.kept = append(choice.kept, kernel.release)
		} else {
			choice.notKept = append(choice.notKept, kernel.release)
		}
	}

	return choice, nil
}

// otherKernels returns the kernels installed on root, whose modules are
// in /lib/modules, but the new one, of release, and the running one.
func (s cleanStep) otherKernels(root fs.FS, release string) ([]installedKernel, error) {
	entries, err := fs.ReadDir(root, relative(modulesDir))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("could not list the kernels' modules: %w", err)
	}

	var kernels []installedKernel

	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() || name == release || name == s.upgrade.running.release {
			continue
		}

		version, versioned := parseVersion(releaseVersion(name))
		kernel := installedKernel{release: name, version: version, versioned: versioned, changed: time.Time{}}

		// A directory whose information cannot be read sorts as the
		// oldest of its version.
		if info, err := entry.Info(); err == nil {
			kernel.changed = info.ModTime()
		}

		kernels = append(kernels, kernel)
	}

	return kernels, nil
}

// newestKernelFirst orders two kernels newest first: by the versions that
// start their releases, a release without one last, then by when their
// modules' directories last changed.
func newestKernelFirst(left, right installedKernel) int {
	switch {
	case left.versioned != right.versioned && left.versioned:
		return -1
	case left.versioned != right.versioned:
		return 1
	case left.versioned:
		if order := compareVersions(right.version, left.version); order != 0 {
			return order
		}
	}

	return right.changed.Compare(left.changed)
}

// slots returns the installed trees of the packages of the new kernel's
// and the running kernel's sources, sorted, by their slots as Portage
// recorded them, those of the kernels of choice kept among them.
func (s cleanStep) slots(ctx context.Context, env pipeline.Env, choice kernelChoice) (sourcesSlots, error) {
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

	kept := []string{s.upgrade.tree.pkg, s.upgrade.running.pkg}

	// With a single tree installed, there is nothing to keep, nor to ask.
	if len(installed) >= keptAlways {
		owners, err := s.keptOwners(ctx, env, choice)
		if err != nil {
			return sourcesSlots{}, err
		}

		kept = append(kept, owners...)
	}

	return s.sortSlots(sorted, installed, kept), nil
}

// keptOwners returns the installed packages, with their versions, that own
// the trees of the older kernels of choice kept, as their build links name
// them, built or gone.
func (cleanStep) keptOwners(ctx context.Context, env pipeline.Env, choice kernelChoice) ([]string, error) {
	var trees []string

	for _, release := range choice.kept {
		if tree, _ := builtFrom(env.Root, release); tree != "" {
			trees = append(trees, tree)
		}
	}

	if len(trees) == 0 {
		return nil, nil
	}

	owners, err := ownersOf(ctx, env, "the packages of the trees of the kernels kept", trees...)
	if err != nil {
		return nil, fmt.Errorf("could not find the packages of the trees of the kernels kept: %w", err)
	}

	packages := make([]string, 0, len(owners))
	for _, owner := range owners {
		packages = append(packages, owner.pkg)
	}

	return packages, nil
}

// sortSlots sorts installed, the trees of the packages of sorted, newest
// first, into sorted, which it returns: those of the packages kept, the
// new kernel's and the running kernel's, and those of the older kernels
// kept, are kept; those not older than the new kernel are left as they
// are; the other ones are taken out.
func (s cleanStep) sortSlots(sorted sourcesSlots, installed []installedSlot, kept []string) sourcesSlots {
	for _, each := range installed {
		switch {
		case slices.Contains(kept, each.pkg):
			sorted.kept = append(sorted.kept, each)
		case compareVersions(each.version, s.upgrade.tree.version) >= 0:
			sorted.newer = append(sorted.newer, each)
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
		skip:        keepThem,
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

// runCleaner asks whether to run the cleaner, then runs it as root. It
// returns whether the cleaner ran.
func (s cleanStep) runCleaner(ctx context.Context, env pipeline.Env) (pipeline.Outcome, bool) {
	command := s.cleaner()

	env.Printer.Info("the cleaner removes, as root, what Portage does not own of the kernels not kept: " +
		runner.CommandLine(command))

	outcome, goOn := confirm(ctx, env, "Run the cleaner?", ui.Action{Key: 'y', Name: "run it"},
		ui.Action{Key: 's', Name: "skip it"}, "the cleaner did not run: you chose to skip it", nil)
	if goOn {
		return runElevated(ctx, env, command, path.Base(command[0])), true
	}

	if outcome.Status == pipeline.Skipped {
		env.Printer.Info(outcome.Reason)

		return pipeline.Success(), false
	}

	return outcome, false
}

// leftover is what is left of a kernel not kept: its release, and its
// files, its modules first.
type leftover struct {
	release string
	files   []string
}

// removeLeftovers lists what is left of the kernels of choice not kept,
// and asks, then removes it as root. It returns the releases whose files
// rm removed, or tried to, once it ran, none when it did not.
func (s cleanStep) removeLeftovers(ctx context.Context, env pipeline.Env, choice kernelChoice,
) ([]string, pipeline.Outcome) {
	leftovers, err := s.leftovers(ctx, env, choice)
	if err != nil {
		return nil, pipeline.Fail(err.Error())
	}

	if len(leftovers) > 0 {
		env.Printer.Info("what is left of the kernels not kept, to remove as root:")
	}

	var releases, files []string

	for _, each := range leftovers {
		env.Printer.Row(ui.KindPlain, each.release+": "+strings.Join(each.files, ", "))

		releases = append(releases, each.release)
		files = append(files, each.files...)
	}

	s.sayUnread(env)

	if len(leftovers) == 0 {
		env.Printer.Info("nothing is left of the kernels not kept")

		return nil, pipeline.Success()
	}

	outcome, goOn := confirm(ctx, env, "Remove these kernels?", removeThem, keepThem,
		"the kernels not kept stay installed: you chose to keep them", nil)
	if !goOn {
		if outcome.Status == pipeline.Skipped {
			env.Printer.Info(outcome.Reason)

			return nil, pipeline.Success()
		}

		return nil, outcome
	}

	removed := runElevated(ctx, env, slices.Concat([]string{"rm", recursiveOption, "--one-file-system", "--"}, files),
		"rm")
	if removed.Status != pipeline.Succeeded {
		return releases, removed
	}

	env.Printer.Info("the kernels not kept are removed: " + strings.Join(releases, ", "))

	return releases, removed
}

// leftovers returns what is left of the kernels of choice not kept,
// newest first: their modules, their files in the listed directories, and
// their trees, when they are still there and no package owns them; a file
// once, with the first kernel that has it, as two kernels can be built
// from a tree. A kernel whose modules a package still owns stays, which
// it says.
func (s cleanStep) leftovers(ctx context.Context, env pipeline.Env, choice kernelChoice) ([]leftover, error) {
	if len(choice.notKept) == 0 {
		return nil, nil
	}

	trees, owning, err := s.notKeptOwners(ctx, env, choice.notKept)
	if err != nil {
		return nil, err
	}

	var (
		leftovers []leftover
		taken     []string
	)

	for _, name := range choice.notKept {
		dir := path.Join(modulesDir, name)
		if packages := owning[dir]; len(packages) > 0 {
			env.Printer.Notice(stillOwn(packages) + " files in " + dir + ": the kernel " + name + " stays")

			continue
		}

		var files []string

		for _, file := range slices.Concat([]string{dir}, releaseFiles(env.Root, s.listed, name), []string{trees[name]}) {
			if file != "" && len(owning[file]) == 0 && !slices.Contains(taken, file) {
				files = append(files, file)
				taken = append(taken, file)
			}
		}

		leftovers = append(leftovers, leftover{release: name, files: files})
	}

	return leftovers, nil
}

// notKeptOwners returns the trees of the kernels of releases, not kept,
// that are still there, by release, and, by file, the packages that own
// their modules and those trees, asked of in one query, each once.
func (s cleanStep) notKeptOwners(ctx context.Context, env pipeline.Env, releases []string) (
	map[string]string, map[string][]string, error,
) {
	asked := make([]string, 0, len(releases))
	for _, name := range releases {
		asked = append(asked, path.Join(modulesDir, name))
	}

	trees := map[string]string{}

	for _, name := range releases {
		tree := s.leftTree(env.Root, name)
		if tree != "" {
			trees[name] = tree
		}

		if tree != "" && !slices.Contains(asked, tree) {
			asked = append(asked, tree)
		}
	}

	owners, err := ownersOf(ctx, env, "the packages of the kernels not kept", asked...)
	if err != nil {
		return nil, nil, fmt.Errorf("could not find the packages of the kernels not kept: %w", err)
	}

	owning := map[string][]string{}

	for _, owner := range owners {
		for _, file := range owner.files {
			owning[file] = append(owning[file], packageName(owner.pkg))
		}
	}

	return trees, owning, nil
}

// sayUnread says which of the listed directories could not be read, in
// which no file of the kernels not kept was found.
func (s cleanStep) sayUnread(env pipeline.Env) {
	for _, dir := range s.listed {
		if _, err := fs.ReadDir(env.Root, relative(dir)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			env.Printer.Info(fmt.Sprintf("could not look in %s for the kernels not kept: %v", dir, err))
		}
	}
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

// releaseFiles returns the files of the kernel of release in dirs, as the
// invoking user finds them on root: those named for it, such as
// vmlinuz-<release>, initramfs-<release>.img and vmlinuz-<release>.old in
// /boot.
func releaseFiles(root fs.FS, dirs []string, release string) []string {
	var files []string

	for _, dir := range dirs {
		// A directory that cannot be read has none, or those of its files
		// that were read.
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
// after a dash, at its end or before a dot and what is not a digit, as
// vmlinuz-<release>, initramfs-<release>.img and vmlinuz-<release>.old
// do; not a longer release that starts with it, such as <release>-r1 or,
// for a release 6.12, 6.12.3.
func holdsRelease(name, release string) bool {
	if strings.HasSuffix(name, "-"+release) {
		return true
	}

	_, after, found := strings.Cut(name, "-"+release+".")

	return found && after != "" && !unicode.IsDigit(rune(after[0]))
}
