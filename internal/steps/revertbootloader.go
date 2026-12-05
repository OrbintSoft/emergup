// SPDX-License-Identifier: GPL-3.0-or-later

package steps

import (
	"context"
	"strings"

	"github.com/OrbintSoft/emergup/internal/config"
	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/runner"
)

// revertBootloaderStep updates the bootloader's configuration once the
// kernel undone is removed, running the command of the upgrade's
// bootloader step again as root, when it has one; then none of the check
// files, or of the files under a check directory, may name the release
// undone, and one of them must name the running release, for the
// bootloader to have a kernel to boot. The files are searched as root, as
// the upgrade's are: only their names are shown and logged.
type revertBootloaderStep struct {
	config config.KernelBootloader
	revert *kernelRevert
}

// Name implements pipeline.Step.
func (revertBootloaderStep) Name() string { return bootloaderName }

// Title implements pipeline.Step.
func (s revertBootloaderStep) Title() string {
	if len(s.config.Command) > 0 {
		return "update the bootloader's configuration without the kernel undone"
	}

	return "check that the bootloader's configuration leaves the kernel undone out"
}

// Enabled implements pipeline.Step: the step is turned off with the
// upgrade's.
func (s revertBootloaderStep) Enabled() bool { return s.config.Enabled }

// Pretend implements pipeline.Step. It runs nothing.
func (s revertBootloaderStep) Pretend(context.Context, pipeline.Env) ([]string, error) {
	check := "would check, as root, that none of " + strings.Join(s.config.CheckFiles, ", ") +
		" names the kernel undone, and that one of them names the running kernel, " + s.revert.running.release

	if len(s.config.Command) == 0 {
		return []string{check}, nil
	}

	return []string{"would run, as root: " + runner.CommandLine(s.config.Command), "then " + check}, nil
}

// Run implements pipeline.Step.
func (s revertBootloaderStep) Run(ctx context.Context, env pipeline.Env) pipeline.Outcome {
	if outcome := runBootloaderCommand(ctx, env, s.config.Command); outcome.Status != pipeline.Succeeded {
		return outcome
	}

	undone, running := s.revert.record.New.Release, s.revert.running.release

	files, outcome := presentCheckFiles(env.Root, s.config.CheckFiles)
	if outcome.Status != pipeline.Succeeded {
		return outcome
	}

	naming, err := filesNaming(ctx, env.Runner, undone, files)
	if err != nil {
		return pipeline.Fail(err.Error())
	}

	if len(naming) > 0 {
		return pipeline.Fail("the bootloader's configuration still names the kernel undone, " + undone + ": " +
			strings.Join(naming, ", "))
	}

	naming, err = filesNaming(ctx, env.Runner, running, files)
	if err != nil {
		return pipeline.Fail(err.Error())
	}

	if len(naming) == 0 {
		return pipeline.Fail("no check file names the running kernel, " + running + ": " + strings.Join(files, ", "))
	}

	env.Printer.Info("the bootloader's configuration does not name the kernel undone, " + undone +
		", and names the running kernel, " + running + ": " + strings.Join(naming, ", "))

	return pipeline.Success()
}
