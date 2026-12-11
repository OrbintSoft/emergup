// SPDX-License-Identifier: GPL-3.0-or-later

// Package steps holds the built-in steps of an update, in the order a run
// performs them, as the configuration sets them up.
package steps

import (
	"github.com/OrbintSoft/emergup/internal/ai"
	"github.com/OrbintSoft/emergup/internal/config"
	"github.com/OrbintSoft/emergup/internal/pipeline"
)

// Options are the options of a run that change what the steps do.
type Options struct {
	// ForceSync syncs every repository, whatever its last sync.
	ForceSync bool
	// Assistant does the AI actions of the steps' questions; nil for none.
	Assistant *ai.Assistant
	// RunDir is the directory of the run, which only the invoking user can
	// open, where a step keeps the files it makes as that user; "" for a
	// pretend.
	RunDir string
	// Limits are what an investigation of the Assistant may do.
	Limits ai.Limits
}

// Plan is what a command that runs steps has to run, and what the AI
// actions at the question after one of them failed take from the command.
type Plan struct {
	Steps    []pipeline.Step
	Failures FailureScope
}

// FailureScope is what the AI actions at the question after a step failed
// take from the command that runs it.
type FailureScope struct {
	// Conversation is the one they go on in; nil when each question starts
	// its own.
	Conversation *ai.Conversation
	// Directories returns the directories that an investigation may read,
	// besides those of the configuration, once a step has failed; nil when
	// there are none.
	Directories func() []string
}

// BuiltIn returns the built-in steps that cfg sets up, in the order of the
// [steps] section of the configuration.
func BuiltIn(cfg config.Config, options Options) []pipeline.Step {
	built := cfg.Steps

	return []pipeline.Step{
		syncStep{config: built.Sync, force: options.ForceSync},
		newsStep{config: built.News, assistant: options.Assistant},
		updateStep{config: built.Update, assistant: options.Assistant},
		liveStep{config: built.LiveRebuild},
		preservedStep{config: built.PreservedRebuild},
		configFilesStep{
			config: built.ConfigFiles, runDir: options.RunDir, assistant: options.Assistant, limits: options.Limits,
		},
		depcleanStep{config: built.Depclean, assistant: options.Assistant},
	}
}
