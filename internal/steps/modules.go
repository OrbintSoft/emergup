// SPDX-License-Identifier: GPL-3.0-or-later

package steps

import (
	"context"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/OrbintSoft/emergup/internal/config"
	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/runner"
)

// modulesStep installs the modules of the kernel built, then rebuilds for
// it the external modules of the packages that have modules for the
// running kernel, and checks that each of them has modules for it; then
// it rebuilds the running kernel's modules that no package installed, and
// checks that the new kernel has a module of the same name for each.
type modulesStep struct {
	config  config.KernelModules
	upgrade *kernelUpgrade
}

// Name implements pipeline.Step.
func (modulesStep) Name() string { return modulesName }

// modulesName names the modules step, of the upgrade and of the revert.
const modulesName = "modules"

// Title implements pipeline.Step.
func (modulesStep) Title() string { return "install the new kernel's modules" }

// Enabled implements pipeline.Step.
func (s modulesStep) Enabled() bool { return s.config.Enabled }

// Pretend implements pipeline.Step. It asks Portage which packages have
// modules for the running kernel, and installs nothing.
func (s modulesStep) Pretend(ctx context.Context, env pipeline.Env) ([]string, error) {
	running := s.upgrade.running.release

	found, err := findExternalModules(ctx, env, running)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", runningModulesUnknown, err)
	}

	lines := []string{"would run in the chosen tree, as root: " + runner.CommandLine(s.config.Command)}
	if found.note != "" {
		lines = append(lines, found.note)
	}

	if found.none() {
		return append(lines, noExternalModules(running)), nil
	}

	if len(found.packages) > 0 {
		lines = append(lines, "then would rebuild the external modules of "+strings.Join(found.packages, ", ")+
			" for the new kernel, as root: "+runner.CommandLine(s.config.RebuildCommand)+
			", and check that each has modules for it")
	}

	if len(found.unpackaged) > 0 {
		lines = append(lines, s.pretendUnpackaged(env, found.unpackaged))
	}

	return lines, nil
}

// Run implements pipeline.Step. Run again, it goes on from what failed:
// what an earlier attempt of the run did does not run again, since make
// modules_install removes the modules under the new release's kernel/,
// where a vendor's installer may have rebuilt its own.
func (s modulesStep) Run(ctx context.Context, env pipeline.Env) pipeline.Outcome {
	tree := s.upgrade.tree
	if tree.name == "" {
		return pipeline.Fail(errNoTree.Error())
	}

	release, err := builtRelease(env.Root, tree)
	if err != nil {
		return pipeline.Fail(err.Error())
	}

	found, err := s.upgrade.externalModules(ctx, env)
	if err != nil {
		return pipeline.Fail(err.Error())
	}

	if outcome := s.install(ctx, env, tree, release); outcome.Status != pipeline.Succeeded {
		return outcome
	}

	if found.none() {
		env.Printer.Info(noExternalModules(s.upgrade.running.release))

		return pipeline.Success()
	}

	if len(found.packages) > 0 {
		if outcome := s.rebuildPackages(ctx, env, found.packages, release); outcome.Status != pipeline.Succeeded {
			return outcome
		}
	}

	if len(found.unpackaged) == 0 {
		return pipeline.Success()
	}

	return s.rebuildUnpackaged(ctx, env, found.unpackaged, release)
}

// pretendUnpackaged returns what the step would do with the modules of
// files, which no package installed.
func (s modulesStep) pretendUnpackaged(env pipeline.Env, files []string) string {
	names := strings.Join(moduleNames(files), ", ")
	check := "check that the new kernel has a module of the same name for each"

	command, how := s.unpackagedCommand(env)
	if how == rebuildNone {
		return "then would " + check + " of the modules that no package installed, " + names +
			": nothing would rebuild them, with no " + unpackagedSetting + " and DKMS not installed"
	}

	return "then, for the modules that no package installed, " + names + ", would run, as root, with the new " +
		"kernel's release in place of " + config.PlaceholderRelease + ": " + runner.CommandLine(command) +
		", and " + check
}

// install installs the modules of the kernel of release, built in tree,
// with the step's command, as root, unless an earlier attempt did.
func (s modulesStep) install(ctx context.Context, env pipeline.Env, tree kernelTree, release string) pipeline.Outcome {
	if s.upgrade.modulesInstalled {
		env.Printer.Info("an earlier attempt installed the new kernel's modules: " +
			runner.CommandLine(s.config.Command) + " does not run again, as it removes those under " +
			path.Join(modulesDir, release, "kernel"))

		return pipeline.Success()
	}

	outcome := runCommand(ctx, env, runner.Command{
		Args: s.config.Command, Mode: runner.Stream, Root: true, Env: nil, Watch: nil, Into: nil, Stdin: nil,
		Dir: tree.path(),
	}, path.Base(s.config.Command[0]))
	s.upgrade.modulesInstalled = outcome.Status == pipeline.Succeeded

	return outcome
}

// rebuildPackages rebuilds for the kernel of release the external modules
// of packages, as rebuildModules does, unless an earlier attempt did.
func (s modulesStep) rebuildPackages(ctx context.Context, env pipeline.Env, packages []string, release string,
) pipeline.Outcome {
	if s.upgrade.packagesRebuilt {
		env.Printer.Info("an earlier attempt built the external modules of " + strings.Join(packages, ", ") +
			" for " + release)

		return pipeline.Success()
	}

	outcome := rebuildModules(ctx, env, s.config.RebuildCommand, packages, release)
	s.upgrade.packagesRebuilt = outcome.Status == pipeline.Succeeded

	return outcome
}

// rebuildModules rebuilds the external modules of packages for the kernel
// of release, running command as root, and checks that each of them has
// modules for it.
func rebuildModules(ctx context.Context, env pipeline.Env, command, packages []string, release string,
) pipeline.Outcome {
	outcome := runCommand(ctx, env, runner.Command{
		Args: command, Mode: runner.Stream, Root: true, Env: nil, Watch: nil, Into: nil, Stdin: nil, Dir: "",
	}, path.Base(command[0]))
	if outcome.Status != pipeline.Succeeded {
		return outcome
	}

	rebuilt, err := packagesWithModules(ctx, env, release)
	if err != nil {
		return pipeline.Fail(fmt.Sprintf("could not find the packages with modules for %s: %v", release, err))
	}

	var missing []string

	for _, pkg := range packages {
		if !slices.Contains(rebuilt, pkg) {
			missing = append(missing, pkg)
		}
	}

	if len(missing) > 0 {
		return pipeline.Fail("the rebuild left " + strings.Join(missing, ", ") + " without modules for " + release)
	}

	env.Printer.Info(fmt.Sprintf("the external modules of %s are built for %s: %s",
		count(len(packages), "package"), release, strings.Join(packages, ", ")))

	return pipeline.Success()
}

// externalModules returns the external modules of the running kernel,
// found once for the upgrade, saying the note that comes with them: once
// their modules are rebuilt for the new kernel, Portage has taken those of
// the running kernel away from the packages.
func (u *kernelUpgrade) externalModules(ctx context.Context, env pipeline.Env) (externalModules, error) {
	if u.modulesFound {
		return u.modules, nil
	}

	found, err := findExternalModules(ctx, env, u.running.release)
	if err != nil {
		return externalModules{}, fmt.Errorf("%s: %w", runningModulesUnknown, err)
	}

	if found.note != "" {
		env.Printer.Info(found.note)
	}

	u.modules, u.modulesFound = found, true

	return found, nil
}

// runningModulesUnknown says that the packages with modules for the
// running kernel could not be found.
const runningModulesUnknown = "could not find the packages with modules for the running kernel"

// packagesWithModules returns the packages, by category and name, that own
// files under the modules of release, in order.
func packagesWithModules(ctx context.Context, env pipeline.Env, release string) ([]string, error) {
	owners, err := ownersOf(ctx, env, "the packages with modules for "+release, path.Join(modulesDir, release))
	if err != nil {
		return nil, err
	}

	packages := make([]string, 0, len(owners))
	for _, each := range owners {
		name, _ := splitPackage(each.pkg)
		packages = append(packages, name)
	}

	slices.Sort(packages)

	return slices.Compact(packages), nil
}

// noExternalModules says that no package has modules for the running
// kernel, of release.
func noExternalModules(release string) string {
	return "no package has modules for the running kernel, " + release + ": nothing to rebuild"
}
