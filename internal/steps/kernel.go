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

	"github.com/OrbintSoft/emergup/internal/ai"
	"github.com/OrbintSoft/emergup/internal/config"
	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/runner"
)

// ErrDistributionKernel is the error of `emergup kernel` on a distribution
// kernel, which the update of the other packages builds or installs.
var ErrDistributionKernel = errors.New("a distribution kernel")

// errNoRelease is the error of a uname that printed no release.
var errNoRelease = errors.New("uname -r printed nothing")

// modulesDir holds the modules of each kernel release; the build link of a
// release names the tree it was built from.
const modulesDir = "/lib/modules"

// distributionEclass is the eclass of every distribution kernel, those its
// package builds and those it installs from a binary.
const distributionEclass = "kernel-install"

// versionEnd matches the version, revision included, that ends the full
// name of a package: "-6.12.5-r1" in "gentoo-sources-6.12.5-r1".
var versionEnd = regexp.MustCompile(`-[0-9]+(\.[0-9]+)*[a-z]?(_(alpha|beta|pre|rc|p)[0-9]*)*(-r[0-9]+)?$`)

// Kernel finds the running kernel and returns the plan of `emergup
// kernel`: the steps that cfg sets up for it, in the order of its
// [kernel.steps] section, whose AI actions after a failure go on in the
// conversation of the upgrade. It fails on a distribution kernel (ErrDistributionKernel), on
// a bootloader step that cannot run (ErrBootloaderNotSetUp), on an
// initramfs that nothing would make (ErrInitramfsNotSetUp), and when it
// cannot find the running kernel's release, ask Portage about its tree, or
// find the packages of its modules when nothing would rebuild those that
// no package installed. It says those, when there are any.
func Kernel(ctx context.Context, env pipeline.Env, cfg config.Config, options Options) (Plan, error) {
	running, err := findRunningKernel(ctx, env)
	if err != nil {
		return Plan{}, err
	}

	if err := checkBootloader(env, cfg.Kernel.Steps.Bootloader); err != nil {
		return Plan{}, err
	}

	if err := checkInitramfs(ctx, env, cfg.Kernel.Steps.Initramfs, running.release); err != nil {
		return Plan{}, err
	}

	var chosen kernelTree

	upgrade := &kernelUpgrade{
		running: running, tree: chosen, backup: "", record: nil,
		modules: externalModules{packages: nil, unpackaged: nil, note: ""}, modulesFound: false,
		modulesInstalled: false, packagesRebuilt: false, saved: false,
		bootloaderSaved: nil, listing: nil, installed: "", initramfs: "", conversation: ai.NewConversation(),
		menu:              menuChanges{kernelsAdded: nil, kernelsRemoved: nil, othersAdded: nil, othersRemoved: nil},
		bootloaderUpdated: false, removed: nil, bootloaderLeft: "",
	}

	modules := modulesStep{config: cfg.Kernel.Steps.Modules, upgrade: upgrade}
	if err := modules.sayNothingRebuilds(ctx, env); err != nil {
		return Plan{}, err
	}

	all := []pipeline.Step{
		sourcesStep{config: cfg.Kernel.Steps.Sources, running: running},
		selectStep{config: cfg.Kernel.Steps.Select, upgrade: upgrade, assistant: options.Assistant},
		backupStep{config: cfg.Kernel.Steps.Backup, upgrade: upgrade},
		configureStep{
			config: cfg.Kernel.Steps.Configure, upgrade: upgrade, runDir: options.RunDir, assistant: options.Assistant,
			limits: options.Limits,
		},
		buildStep{config: cfg.Kernel.Steps.Build, upgrade: upgrade},
		modules,
		installStep{
			config: cfg.Kernel.Steps.Install, backup: cfg.Kernel.Steps.Backup, bootloader: cfg.Kernel.Steps.Bootloader,
			upgrade: upgrade,
		},
		initramfsStep{config: cfg.Kernel.Steps.Initramfs, upgrade: upgrade},
		bootloaderStep{
			config: cfg.Kernel.Steps.Bootloader, upgrade: upgrade, compares: cfg.Kernel.Steps.Install.Enabled,
		},
		cleanStep{
			config: cfg.Kernel.Steps.Clean, listed: cfg.Kernel.Steps.Install.ListedDirs,
			bootloader: cfg.Kernel.Steps.Bootloader, upgrade: upgrade,
		},
	}

	return Plan{Steps: all, Failures: FailureScope{
		Conversation: upgrade.conversation,
		Directories:  func() []string { return upgrade.installedTrees(env.Root) },
	}}, nil
}

// kernelUpgrade is the upgrade that the steps of `emergup kernel` share:
// the running kernel, the tree to build, once select has chosen it, the
// upgrade's backup, once backup or install has made it, the packages with
// external modules, once modules has found them, whether install has
// saved what the revert needs, and the new kernel's initramfs, once
// initramfs has found it, and the conversation that the AI actions of its
// questions share.
type kernelUpgrade struct {
	running runningKernel
	// tree is the tree to build; its name is "" until it is chosen.
	tree kernelTree
	// backup is the directory of the upgrade's backup, "" until there is
	// one, and record the record of the upgrade that it keeps, nil unless
	// backup made it.
	backup string
	record *upgradeRecordFile
	// modules are the running kernel's external modules, once
	// modulesFound; modulesInstalled and packagesRebuilt say that an
	// earlier attempt of the modules step installed the new kernel's
	// modules, and rebuilt those of the packages.
	modules          externalModules
	modulesFound     bool
	modulesInstalled bool
	packagesRebuilt  bool
	// saved says that install has saved into the backup, before the
	// install, the listing of the files under the directories where the
	// kernel is installed and the bootloader's files, and bootloaderSaved
	// are those bootloader's files, nil when there were none.
	saved           bool
	bootloaderSaved []string
	// listing are the paths of that listing, nil when there is none.
	listing []string
	// installed is the release of the new kernel once install has
	// installed it, "" until then.
	installed string
	// initramfs is the new kernel's initramfs, "" until the initramfs
	// step has found it there.
	initramfs string
	// conversation is the one the AI actions of the upgrade's questions
	// share, so that each goes on from what was said before.
	conversation *ai.Conversation
	// menu is how GRUB's menu changed since install saved it, once the
	// bootloader step compared it, for the end of the run; and
	// bootloaderUpdated says that the bootloader step updated and checked
	// the bootloader's configuration for the new kernel.
	menu              menuChanges
	bootloaderUpdated bool
	// removed are the releases of the kernels that clean removed, and
	// bootloaderLeft why the bootloader's configuration may still name
	// them, and how to update it, "" when it need not be said.
	removed        []string
	bootloaderLeft string
}

// installedTrees returns the trees of the upgrade that are on root: the one
// to build, once it is chosen, and the running kernel's.
func (u *kernelUpgrade) installedTrees(root fs.FS) []string {
	if u.tree.name == "" {
		return treesOn(root, u.running.tree)
	}

	return treesOn(root, u.tree.path(), u.running.tree)
}

// treesOn returns those of trees that are on root, each once; one that is
// not known, "", is not there.
func treesOn(root fs.FS, trees ...string) []string {
	var there []string

	for _, tree := range trees {
		if _, err := fs.Stat(root, relative(tree)); err == nil && !slices.Contains(there, tree) {
			there = append(there, tree)
		}
	}

	return there
}

// runningKernel is the kernel emergup runs on.
type runningKernel struct {
	// release is what uname -r says, such as "6.12.5-gentoo".
	release string
	// tree is the directory of its sources; "" when it is not found.
	tree string
	// pkg is the installed package that owns tree, with its version, such
	// as "sys-kernel/gentoo-sources-6.12.5"; "" when there is none, and
	// unknown then says why.
	pkg     string
	unknown string
}

// findRunningKernel finds the running kernel: its release, its tree, and
// the package of the tree, which must not be a distribution kernel. Its
// queries change nothing, so they run unprivileged.
func findRunningKernel(ctx context.Context, env pipeline.Env) (runningKernel, error) {
	release, err := runningRelease(ctx, env.Runner)
	if err != nil {
		return runningKernel{}, err
	}

	running := runningKernel{release: release, tree: "", pkg: "", unknown: ""}

	running.tree, running.unknown = builtFrom(env.Root, release)
	if running.tree == "" {
		return running, nil
	}

	owners, err := ownersOf(ctx, env, "the package of the running kernel's tree, "+running.tree, running.tree)
	if err != nil {
		return runningKernel{}, fmt.Errorf("could not find the package of %s: %w", running.tree, err)
	}

	if len(owners) == 0 {
		running.unknown = "no package owns " + running.tree

		return running, nil
	}

	running.pkg = owners[0].pkg

	distribution, err := isDistributionKernel(ctx, env, running.pkg)
	if err != nil {
		return runningKernel{}, err
	}

	if distribution {
		return runningKernel{}, fmt.Errorf("the running kernel, %s, comes from %s, %w, which emergup run updates "+
			"with the other packages: emergup kernel upgrades a kernel built from sources",
			release, running.pkg, ErrDistributionKernel)
	}

	return running, nil
}

// runningRelease returns the release of the running kernel, as uname -r
// says it.
func runningRelease(ctx context.Context, run runner.Runner) (string, error) {
	command := []string{"uname", "-r"}

	result, err := run.Run(ctx, runner.Command{
		Args: command, Mode: runner.Capture, Root: false, Env: nil, Watch: nil, Into: nil, Stdin: nil, Dir: "",
	})
	if err != nil {
		return "", fmt.Errorf("could not find the running kernel's release: %w", err)
	}

	if result.ExitCode != 0 {
		return "", fmt.Errorf("could not find the running kernel's release: %w",
			exitError{command: command[0], code: result.ExitCode})
	}

	release := strings.TrimSpace(string(result.Output))
	if release == "" {
		return "", fmt.Errorf("could not find the running kernel's release: %w", errNoRelease)
	}

	return release, nil
}

// builtFrom returns the tree that the kernel release was built from, as
// the build link of its modules names it, or "" and why it is not found.
func builtFrom(root fs.FS, release string) (string, string) {
	return linkTarget(root, path.Join(modulesDir, release, "build"), "the tree")
}

// linkTarget returns the clean, absolute path that link names, or "" and
// why it names none: there is no link, or no link to what.
func linkTarget(root fs.FS, link, what string) (string, string) {
	name := strings.TrimPrefix(link, "/")

	info, err := fs.Lstat(root, name)

	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "", "there is no " + link
	case err != nil:
		return "", fmt.Sprintf("could not read %s: %v", link, err)
	case info.Mode()&fs.ModeSymlink == 0:
		return "", link + " is not a link to " + what
	}

	target, err := fs.ReadLink(root, name)
	if err != nil {
		return "", fmt.Sprintf("could not read %s: %v", link, err)
	}

	if !path.IsAbs(target) {
		target = path.Join(path.Dir(link), target)
	}

	return path.Clean(target), ""
}

// isDistributionKernel reports whether the installed package pkg is a
// distribution kernel, as the eclasses Portage recorded for it say. A
// package that inherits none has no record of them.
func isDistributionKernel(ctx context.Context, env pipeline.Env, pkg string) (bool, error) {
	database, err := packageDatabase(ctx, env.Runner)
	if err != nil {
		return false, err
	}

	inherited := path.Join(strings.TrimPrefix(path.Clean(database), "/"), pkg, "INHERITED")

	eclasses, err := fs.ReadFile(env.Root, inherited)

	switch {
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("could not read the eclasses of %s: %w", pkg, err)
	}

	return slices.Contains(strings.Fields(string(eclasses)), distributionEclass), nil
}

// packageName returns the category and name of pkg, an installed package
// with its version: "sys-kernel/gentoo-sources" for
// "sys-kernel/gentoo-sources-6.12.5".
func packageName(pkg string) string {
	name, _ := splitPackage(pkg)

	return name
}

// splitPackage returns the category and name of pkg, an installed package
// with its version, and that version: "sys-kernel/gentoo-sources" and
// "6.12.5" for "sys-kernel/gentoo-sources-6.12.5"; pkg and "" when it ends
// with no version.
func splitPackage(pkg string) (string, string) {
	if loc := versionEnd.FindStringIndex(pkg); loc != nil {
		return pkg[:loc[0]], pkg[loc[0]+1:]
	}

	return pkg, ""
}
