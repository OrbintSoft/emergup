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
// running kernel, and checks that each of them has modules for it.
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

	packages, err := packagesWithModules(ctx, env, running)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", runningModulesUnknown, err)
	}

	lines := []string{"would run in the chosen tree, as root: " + runner.CommandLine(s.config.Command)}
	if len(packages) == 0 {
		return append(lines, noExternalModules(running)), nil
	}

	return append(lines, "then would rebuild the external modules of "+strings.Join(packages, ", ")+
		" for the new kernel, as root: "+runner.CommandLine(s.config.RebuildCommand)+
		", and check that each has modules for it"), nil
}

// Run implements pipeline.Step.
func (s modulesStep) Run(ctx context.Context, env pipeline.Env) pipeline.Outcome {
	tree := s.upgrade.tree
	if tree.name == "" {
		return pipeline.Fail(errNoTree.Error())
	}

	release, err := builtRelease(env.Root, tree)
	if err != nil {
		return pipeline.Fail(err.Error())
	}

	packages, err := s.upgrade.externalModules(ctx, env)
	if err != nil {
		return pipeline.Fail(err.Error())
	}

	outcome := runCommand(ctx, env, runner.Command{
		Args: s.config.Command, Mode: runner.Stream, Root: true, Env: nil, Watch: nil, Into: nil, Stdin: nil,
		Dir: tree.path(),
	}, path.Base(s.config.Command[0]))
	if outcome.Status != pipeline.Succeeded {
		return outcome
	}

	if len(packages) == 0 {
		env.Printer.Info(noExternalModules(s.upgrade.running.release))

		return pipeline.Success()
	}

	return rebuildModules(ctx, env, s.config.RebuildCommand, packages, release)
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

// externalModules returns the packages, by category and name, that have
// modules for the running kernel, found once for the upgrade: once their
// modules are rebuilt for the new kernel, Portage has taken those of the
// running kernel away.
func (u *kernelUpgrade) externalModules(ctx context.Context, env pipeline.Env) ([]string, error) {
	if u.modulesFound {
		return u.modules, nil
	}

	packages, err := packagesWithModules(ctx, env, u.running.release)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", runningModulesUnknown, err)
	}

	u.modules, u.modulesFound = packages, true

	return packages, nil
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
