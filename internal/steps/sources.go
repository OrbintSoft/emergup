// SPDX-License-Identifier: GPL-3.0-or-later

package steps

import (
	"context"
	"slices"

	"github.com/OrbintSoft/emergup/internal/config"
	"github.com/OrbintSoft/emergup/internal/pipeline"
)

// sourcesStep updates the package of the running kernel's sources and
// those of its configuration, such as the kernel's headers: it shows what
// emerge would do with --pretend, asks, then does it.
type sourcesStep struct {
	config  config.KernelSources
	running runningKernel
}

// Name implements pipeline.Step.
func (sourcesStep) Name() string { return "sources" }

// Title implements pipeline.Step.
func (sourcesStep) Title() string { return "update the kernel sources" }

// Enabled implements pipeline.Step.
func (s sourcesStep) Enabled() bool { return s.config.Enabled }

// ConfirmsItself implements pipeline.SelfConfirming: the step asks once
// the pretend has shown what it would do.
func (sourcesStep) ConfirmsItself() bool { return true }

// Unavailable implements pipeline.MayBeUnavailable: without the package
// of the running kernel's sources, nor any of the configuration, there is
// nothing to update.
func (s sourcesStep) Unavailable(pipeline.Env) string {
	if len(s.packages()) > 0 {
		return ""
	}

	return "nothing to update: " + s.running.unknown + ", and packages lists none"
}

// Pretend implements pipeline.Step.
func (s sourcesStep) Pretend(_ context.Context, env pipeline.Env) ([]string, error) {
	if reason := s.Unavailable(env); reason != "" {
		return []string{reason + ", so the step would be skipped"}, nil
	}

	var lines []string
	if s.running.pkg == "" {
		lines = append(lines, s.alone())
	}

	return append(lines, updating(s.command, nil).lines(env)...), nil
}

// Run implements pipeline.Step. Without the package of the running
// kernel's sources it says so, and updates those of the configuration.
func (s sourcesStep) Run(ctx context.Context, env pipeline.Env) pipeline.Outcome {
	if s.running.pkg == "" {
		env.Printer.Notice(s.alone())
	}

	return updating(s.command, nil).run(ctx, env)
}

// alone says that the package of the running kernel's sources is not
// known, and why.
func (s sourcesStep) alone() string {
	return "the package of the running kernel's sources is not known (" + s.running.unknown +
		"): only the packages listed in packages are updated"
}

// command returns the step's command line, with --pretend or not: the
// configured command and options, the colours of emergup, and the
// packages.
func (s sourcesStep) command(env pipeline.Env, pretend bool) []string {
	command := slices.Concat(s.config.Command, s.config.Options)
	if pretend {
		command = append(command, pretendOption)
	}

	return append(append(command, colorOption(env)), s.packages()...)
}

// packages returns the packages to update, each once: that of the running
// kernel's sources, whatever its version, then those of the configuration.
func (s sourcesStep) packages() []string {
	var packages []string
	if s.running.pkg != "" {
		packages = append(packages, packageName(s.running.pkg))
	}

	for _, entry := range s.config.Packages {
		if !slices.Contains(packages, entry) {
			packages = append(packages, entry)
		}
	}

	return packages
}
