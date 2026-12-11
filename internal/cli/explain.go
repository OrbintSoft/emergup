// SPDX-License-Identifier: GPL-3.0-or-later

package cli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"io/fs"
	"slices"

	"github.com/OrbintSoft/emergup/internal/ai"
	"github.com/OrbintSoft/emergup/internal/config"
	"github.com/OrbintSoft/emergup/internal/elevation"
	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/report"
	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/steps"
	"github.com/OrbintSoft/emergup/internal/ui"
)

// keptFiles are the files of a failure report that an explanation of the
// failure reads: small ones, the build logs never among them.
func keptFiles() []string {
	return []string{report.SummaryFile, report.OutputFile}
}

// keepingFiles is the directory of a failure report that keeps a copy of
// each file of keptFiles it writes, in kept.
type keepingFiles struct {
	report.Files

	kept map[string]*bytes.Buffer
}

// Create implements report.Files.
func (k keepingFiles) Create(name string) (io.WriteCloser, error) {
	file, err := k.Files.Create(name)
	if err != nil {
		return nil, err //nolint:wrapcheck // The directory's own error, as report.Write expects it.
	}

	if !slices.Contains(keptFiles(), name) {
		return file, nil
	}

	copied := &bytes.Buffer{}
	k.kept[name] = copied

	return keptFile{Writer: io.MultiWriter(file, copied), file: file}, nil
}

// keptFile is a file of a failure report written to a copy too.
type keptFile struct {
	io.Writer

	file io.Closer
}

// Close closes the file.
func (k keptFile) Close() error {
	return k.file.Close() //nolint:wrapcheck // The file's own error.
}

// material returns what an explanation of step, which failed as stepReport
// says, is about: the summary and the output of the failure report just
// written or, without one, the step and why it failed.
func (f *failureReport) material(step pipeline.Step, stepReport pipeline.StepReport) []ai.Part {
	summary, written := f.kept[report.SummaryFile]
	if !written {
		return []ai.Part{{
			Title: "The failed step",
			Text:  fmt.Sprintf("Step:     %s (%s)\nFailure:  %s\n", step.Name(), step.Title(), stepReport.Reason),
		}}
	}

	parts := []ai.Part{{Title: "The failure report's summary", Text: summary.String()}}

	if output := f.kept[report.OutputFile]; output != nil && output.Len() > 0 {
		parts = append(parts, ai.Part{Title: "The end of the step's output", Text: output.String()})
	}

	return parts
}

// helps returns the AI actions of assistant at the question after a step
// of the run failed: about the failure, with the material of its report.
// They go on in the conversation of scope, when it has one. An
// investigation may do what investigation says, and read the directories
// of scope too, and the fix it proposes runs with fix.
func (f *failureReport) helps(assistant *ai.Assistant, investigation config.Investigation, fix runner.Runner,
	scope steps.FailureScope,
) func(step pipeline.Step, report pipeline.StepReport) []ai.Help {
	return func(step pipeline.Step, stepReport pipeline.StepReport) []ai.Help {
		conversation := scope.Conversation
		if conversation == nil {
			conversation = ai.NewConversation()
		}

		limits := limitsOf(investigation)
		if scope.Directories != nil {
			limits.Directories = slices.Concat(limits.Directories, scope.Directories())
		}

		return assistant.HelpsIn(conversation, "the failure", func(context.Context) ai.Request {
			return ai.ExplainFailure(f.material(step, stepReport)...)
		}, ai.Offers{
			Proposing: nil,
			Investigating: &ai.Investigating{
				Request: func(context.Context) ai.Request {
					return ai.InvestigateFailure(f.investigationMaterial(step, stepReport)...)
				},
				Limits: limits,
				Runner: fix,
			},
			Merging: nil,
			Setting: nil,
		})
	}
}

// investigationMaterial returns what an investigation of step, which failed
// as stepReport says, is about: what an explanation is, and where the
// files of the failure report are, when it was written.
func (f *failureReport) investigationMaterial(step pipeline.Step, stepReport pipeline.StepReport) []ai.Part {
	parts := f.material(step, stepReport)
	if f.kept == nil || len(f.written) == 0 {
		return parts
	}

	return append(parts, ai.Part{Title: "Where the failure report is", Text: f.written[len(f.written)-1] + "\n"})
}

// limitsOf returns what an investigation may do, as investigation, the
// configuration, says.
func limitsOf(investigation config.Investigation) ai.Limits {
	return ai.Limits{
		Directories:    investigation.Directories,
		Commands:       investigation.Commands,
		DeniedCommands: investigation.DeniedCommands,
		Budget:         investigation.Budget,
		Tokens:         investigation.Tokens,
	}
}

// newAssistant returns the assistant of the questions with the AI
// configuration cfg, which asks on menu: nil when there is no AI, none
// being configured or emergup running as root. The backend and the
// queries of a request run unprivileged, with run; Claude Code runs in
// stateDir, the state directory, and shows its answers with menu's
// printer.
func newAssistant(cfg config.AI, env Env, run runner.Runner, menu ui.Menu, stateDir string) *ai.Assistant {
	if elevation.IsRoot(env.System) {
		return nil
	}

	backend := aiBackend(cfg, env, run, stateDir, menu.Printer)
	if backend == nil {
		return nil
	}

	return &ai.Assistant{
		Backend: backend,
		Menu:    menu,
		Extras:  aiExtras(run, env.Root),
		Profile: func(ctx context.Context) (ai.Part, error) { return ai.Profile(ctx, run) },
	}
}

// newsAssistant returns the assistant of the question of `emergup news`,
// as a run's: Claude Code runs in the state directory, which it makes when
// it is missing. When that directory cannot be used, there is no
// assistant, and menu says why.
func newsAssistant(cfg config.AI, env Env, run runner.Runner, menu ui.Menu) *ai.Assistant {
	if elevation.IsRoot(env.System) || cfg.Backend != config.BackendClaudeCode {
		return newAssistant(cfg, env, run, menu, "")
	}

	stateDir, err := env.Runs.StateDir()
	if err != nil {
		menu.Printer.Notice("no AI actions: " + err.Error())

		return nil
	}

	return newAssistant(cfg, env, run, menu, stateDir)
}

// aiBackend returns the backend that cfg chooses, which runs with run, or
// nil for none; Claude Code runs in stateDir, the API's investigations run
// their commands there, and both show their answers with printer; the API
// calls the client env gives.
//
//nolint:ireturn // The backend that the configuration chooses.
func aiBackend(cfg config.AI, env Env, run runner.Runner, stateDir string, printer ui.Printer) ai.Backend {
	switch cfg.Backend {
	case config.BackendNone:
		return nil
	case config.BackendCommand:
		return ai.Command{Runner: run, Args: cfg.Command.Command}
	case config.BackendClaudeCode:
		return ai.ClaudeCode{Runner: run, Args: cfg.ClaudeCode.Command, Dir: stateDir, Printer: printer}
	case config.BackendAPI:
		return ai.API{
			Client: env.apiClient(), Model: cfg.API.Model, Effort: cfg.API.Effort.String(), Printer: printer, Runner: run,
			Dir: stateDir,
		}
	}

	return nil
}

// aiExtras returns the parts the user can add to a request: the installed
// packages of the system on root, and emerge --info, both asked with run.
func aiExtras(run runner.Runner, root fs.FS) ai.Extras {
	return ai.Extras{
		Packages: func(ctx context.Context) (ai.Part, error) {
			installed, err := steps.InstalledPackages(ctx, run, root)

			return ai.Packages(installed), err
		},
		Info: func(ctx context.Context) (ai.Part, error) { return ai.Info(ctx, run) },
		// The questions that offer the hardware add it themselves.
		Hardware: nil,
	}
}
