// SPDX-License-Identifier: GPL-3.0-or-later

package steps

import (
	"context"
	"path"
	"slices"

	"github.com/OrbintSoft/emergup/internal/config"
	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/runner"
)

// revertSelectStep makes the running kernel's tree the tree of eselect
// kernel again, the upgrade's select having made it the new kernel's, with
// the command of the upgrade's select.
type revertSelectStep struct {
	config config.KernelSelect
	revert *kernelRevert
}

// Name implements pipeline.Step.
func (revertSelectStep) Name() string { return "select" }

// Title implements pipeline.Step.
func (revertSelectStep) Title() string {
	return "make the running kernel's tree eselect kernel's again"
}

// Enabled implements pipeline.Step. The revert's select cannot be turned
// off, as the upgrade's cannot: the external modules are rebuilt for the
// tree of eselect kernel.
func (revertSelectStep) Enabled() bool { return true }

// Pretend implements pipeline.Step.
func (s revertSelectStep) Pretend(_ context.Context, env pipeline.Env) ([]string, error) {
	tree, why := s.revert.runningTree()

	switch {
	case tree == "":
		return []string{why + ": the step would fail"}, nil
	case eselectedTree(env.Root) == tree:
		return []string{alreadyEselected(tree)}, nil
	}

	return []string{"would run, as root: " + runner.CommandLine(s.command(tree))}, nil
}

// Run implements pipeline.Step.
func (s revertSelectStep) Run(ctx context.Context, env pipeline.Env) pipeline.Outcome {
	tree, why := s.revert.runningTree()
	if tree == "" {
		return pipeline.Fail(why)
	}

	if eselectedTree(env.Root) == tree {
		env.Printer.Info(alreadyEselected(tree))

		return pipeline.Success()
	}

	command := s.command(tree)

	outcome := runElevated(ctx, env, command, path.Base(command[0]))
	if outcome.Status == pipeline.Succeeded {
		env.Printer.Info("eselect kernel names the running kernel's tree again, " + path.Base(tree))
	}

	return outcome
}

// command returns the command that makes tree the tree of eselect kernel.
func (s revertSelectStep) command(tree string) []string {
	return slices.Concat(s.config.Command, []string{path.Base(tree)})
}

// alreadyEselected says that eselect kernel names tree, the running
// kernel's, already.
func alreadyEselected(tree string) string {
	return "eselect kernel names the running kernel's tree already, " + path.Base(tree) + ": nothing to do"
}
