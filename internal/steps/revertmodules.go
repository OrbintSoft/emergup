// SPDX-License-Identifier: GPL-3.0-or-later

package steps

import (
	"context"
	"fmt"

	"github.com/OrbintSoft/emergup/internal/config"
	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/runner"
)

// revertModulesStep rebuilds for the running kernel the external modules
// of the packages that have modules for the kernel undone, with the
// rebuild of the upgrade's modules, so that Portage owns the running
// kernel's again, and checks that each of them has modules for it. The
// rebuild builds them for the tree of eselect kernel, which must be the
// running kernel's.
type revertModulesStep struct {
	config config.KernelModules
	revert *kernelRevert
}

// Name implements pipeline.Step.
func (revertModulesStep) Name() string { return modulesName }

// Title implements pipeline.Step.
func (revertModulesStep) Title() string { return "rebuild the external modules for the running kernel" }

// Enabled implements pipeline.Step: the step is on when the upgrade's
// modules is.
func (s revertModulesStep) Enabled() bool { return s.config.Enabled }

// Pretend implements pipeline.Step. The kernel undone is not known in a
// pretend, which reads no record: it asks Portage nothing.
func (s revertModulesStep) Pretend(context.Context, pipeline.Env) ([]string, error) {
	return []string{
		"would find the packages with modules for the kernel undone, and rebuild their external modules for the " +
			"running kernel, " + s.revert.running.release + ", as root: " +
			runner.CommandLine(s.config.RebuildCommand) + ", then check that each has modules for it",
	}, nil
}

// Run implements pipeline.Step.
func (s revertModulesStep) Run(ctx context.Context, env pipeline.Env) pipeline.Outcome {
	undone := s.revert.record.New.Release

	packages, err := packagesWithModules(ctx, env.Runner, undone)
	if err != nil {
		return pipeline.Fail(fmt.Sprintf("could not find the packages with modules for %s: %v", undone, err))
	}

	if len(packages) == 0 {
		env.Printer.Info("no package has modules for the kernel undone, " + undone + ": nothing to rebuild")

		return pipeline.Success()
	}

	tree, why := s.revert.runningTree()
	if tree == "" {
		return pipeline.Fail(why)
	}

	if eselected := eselectedTree(env.Root); eselected != tree {
		if eselected == "" {
			eselected = "no tree"
		}

		return pipeline.Fail("eselect kernel names " + eselected + ", not the running kernel's tree, " + tree +
			", for which the modules are rebuilt: make it eselect kernel's with select first")
	}

	return rebuildModules(ctx, env, s.config.RebuildCommand, packages, s.revert.running.release)
}
