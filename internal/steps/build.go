// SPDX-License-Identifier: GPL-3.0-or-later

package steps

import (
	"context"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"

	"github.com/OrbintSoft/emergup/internal/config"
	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/runner"
)

// kernelReleaseFile is where the build of a tree writes the release of the
// kernel it builds, in the tree.
const kernelReleaseFile = "include/config/kernel.release"

// unsetVariable is the status with which portageq envvar says that a
// variable is not set.
const unsetVariable = 1

// buildStep builds the kernel in the tree chosen, as root, and adds the
// release it built to the record of the upgrade.
type buildStep struct {
	config  config.KernelBuild
	upgrade *kernelUpgrade
}

// Name implements pipeline.Step.
func (buildStep) Name() string { return "build" }

// Title implements pipeline.Step.
func (buildStep) Title() string { return "build the new kernel" }

// Enabled implements pipeline.Step.
func (s buildStep) Enabled() bool { return s.config.Enabled }

// Pretend implements pipeline.Step. It asks Portage for MAKEOPTS, and
// builds nothing.
func (s buildStep) Pretend(ctx context.Context, env pipeline.Env) ([]string, error) {
	command, err := s.command(ctx, env)
	if err != nil {
		return nil, err
	}

	return []string{"would run in the chosen tree, as root: " + runner.CommandLine(command)}, nil
}

// Run implements pipeline.Step.
func (s buildStep) Run(ctx context.Context, env pipeline.Env) pipeline.Outcome {
	tree := s.upgrade.tree
	if tree.name == "" {
		return pipeline.Fail(errNoTree.Error())
	}

	command, err := s.command(ctx, env)
	if err != nil {
		return pipeline.Fail(err.Error())
	}

	outcome := runCommand(ctx, env, runner.Command{
		Args: command, Mode: runner.Stream, Root: true, Env: nil, Watch: nil, Into: nil, Stdin: nil, Dir: tree.path(),
	}, path.Base(command[0]))
	if outcome.Status != pipeline.Succeeded {
		return outcome
	}

	release, err := builtRelease(env.Root, tree)
	if err != nil {
		return pipeline.Fail(err.Error())
	}

	env.Printer.Info("the release built is " + release)

	if s.upgrade.record == nil {
		return pipeline.Success()
	}

	s.upgrade.record.New.Release = release

	return s.upgrade.saveRecord(ctx, env)
}

// command returns the command of the build: the one configured, with
// Portage's MAKEOPTS after it when the configuration says so.
func (s buildStep) command(ctx context.Context, env pipeline.Env) ([]string, error) {
	if !s.config.PortageMakeopts {
		return s.config.Command, nil
	}

	makeopts, err := portageMakeopts(ctx, env.Runner)
	if err != nil {
		return nil, err
	}

	return slices.Concat(s.config.Command, makeopts), nil
}

// portageMakeopts asks Portage for MAKEOPTS, split at spaces, none when
// it is not set; the query runs unprivileged.
func portageMakeopts(ctx context.Context, run runner.Runner) ([]string, error) {
	command := []string{portageq, "envvar", "MAKEOPTS"}

	result, err := run.Run(ctx, runner.Command{
		Args: command, Mode: runner.Capture, Root: false, Env: nil, Watch: nil, Into: nil, Stdin: nil, Dir: "",
	})

	switch {
	case err != nil:
		return nil, fmt.Errorf("could not find Portage's MAKEOPTS: %w", err)
	case result.ExitCode == unsetVariable:
		return nil, nil
	case result.ExitCode != 0:
		return nil, fmt.Errorf("could not find Portage's MAKEOPTS: %w",
			exitError{command: command[0], code: result.ExitCode})
	}

	return strings.Fields(string(result.Output)), nil
}

// builtRelease returns the release of the kernel built in tree, as its
// build wrote it.
func builtRelease(root fs.FS, tree kernelTree) (string, error) {
	file := path.Join(tree.path(), kernelReleaseFile)

	data, err := fs.ReadFile(root, relative(file))
	if err != nil {
		return "", fmt.Errorf("could not read the release built in %s: %w", tree.name, err)
	}

	release := strings.TrimSpace(string(data))
	if release == "" {
		return "", fmt.Errorf("the release built in %s is empty: %s", tree.name, file) //nolint:err113 // said once
	}

	return release, nil
}
