// SPDX-License-Identifier: GPL-3.0-or-later

// Package cli is the emergup command line: subcommand dispatch, argument
// checking and the usage text. It is a package rather than the main package so
// that all of it can be exercised from tests; cmd/emergup holds nothing but the
// process's os.Exit.
package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"

	"github.com/OrbintSoft/emergup/internal/ai"
	"github.com/OrbintSoft/emergup/internal/config"
	"github.com/OrbintSoft/emergup/internal/elevation"
	"github.com/OrbintSoft/emergup/internal/lock"
	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/report"
	"github.com/OrbintSoft/emergup/internal/rundir"
	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/steps"
	"github.com/OrbintSoft/emergup/internal/ui"
	"github.com/OrbintSoft/emergup/internal/version"
)

// Exit statuses.
const (
	exitOK      = 0
	exitProblem = 1
	exitUsage   = 2
	// exitStopped is 128 plus the number of SIGINT, as a shell reports a
	// command that Ctrl-C ended.
	exitStopped = 130
)

// runningAsRoot is the notice of a run started as root.
const runningAsRoot = "Running as root: the commands run without sudo, doas or run0, " +
	"and AI assistance is off."

// usage is the help text; %[1]s is the name the program was invoked as.
const usage = `usage: %[1]s <command>

Drive the routine Gentoo update workflow.

commands:
  run            update the system, step by step
    -y, --yes      take the usual answer to every question
    -p, --pretend  show the steps and what they would run, and run nothing
    --force-sync   sync every repository, however recently it was synced
  kernel         upgrade a kernel built from sources, step by step
    -y, --yes      take the usual answer to every question
    -p, --pretend  show the steps and what they would run, and run nothing
  kernel revert  undo the last upgrade of a kernel, from the old kernel booted again
    -y, --yes      take the usual answer to every question
    -p, --pretend  show the steps and what they would run, and run nothing
  news           list the unread news items and offer to read them
    --all          list every news item, those read too, and ask nothing
  config check   validate the configuration files and report each problem
  config show    print the configuration in effect and where each value comes from
  config ai      turn AI assistance on with Claude Code, once you confirm the file it writes
  version        print the emergup version (also --version)
  help           show this help (also -h, --help)
`

// Env is what an invocation reads and writes besides its arguments, given
// from outside so that every path is testable without touching the real
// standard streams or files.
type Env struct {
	Stdout io.Writer
	Stderr io.Writer
	// Root is the system's root file system, from which the configuration is
	// read.
	Root fs.FS
	// Keyboard reads the answers to the questions.
	Keyboard ui.Keyboard
	// NewRunner returns the runner of the commands of the steps, which
	// copies them and their output to log, nil for none.
	NewRunner func(log io.Writer) runner.Runner
	// Runs makes the run directories; System is what the elevation looks
	// at.
	Runs   RunStore
	System elevation.System
	// Lock keeps two runs from overlapping.
	Lock lock.Locker
	// Color turns emergup's colours on, see ui.ColorEnabled.
	Color bool
	// Now gives the time; nil means time.Now.
	Now func() time.Time
	// OpenReport makes the directory of a failure report at path, which
	// must not exist yet, and opens it; nil means report.OpenDir.
	OpenReport func(path string) (ReportDir, error)
	// Temp writes the temporary files that a command run as root reads.
	Temp TempFiles
	// NewAPIClient returns the client of the Anthropic API, for the API
	// backend; nil means anthropic.NewClient, with the credentials of the
	// invoking user that the SDK finds.
	NewAPIClient func() anthropic.Client
}

// TempFiles writes the temporary files that a command run as root reads.
type TempFiles interface {
	// Write writes content to a new temporary file, which only the
	// invoking user and root can read, and returns its absolute path.
	Write(content string) (string, error)
	// Remove removes the file at path.
	Remove(path string) error
}

// ReportDir is the directory of a failure report, open to write its files.
type ReportDir interface {
	report.Files
	Close() error
}

// reportDirName is the directory of the first failure report of a run, in
// the run directory.
const reportDirName = "failure"

// Main runs one invocation and returns the process exit status.
func Main(ctx context.Context, env Env, invokedAs string, args []string) int {
	stdout, stderr := env.Stdout, env.Stderr
	prog := filepath.Base(invokedAs)

	if len(args) == 0 {
		printUsage(stderr, prog)

		return exitUsage
	}

	command, rest := args[0], args[1:]
	if subcommand, known := subcommands()[command]; known {
		return subcommand(ctx, env, prog, rest)
	}

	switch command {
	case "version", "--version":
		if len(rest) > 0 {
			return unexpectedArgument(stderr, prog, command, rest[0])
		}

		_, _ = fmt.Fprintf(stdout, "emergup %s\n", version.String())

		return exitOK
	case "help", "-h", "--help":
		if len(rest) > 0 {
			return unexpectedArgument(stderr, prog, command, rest[0])
		}

		printUsage(stdout, prog)

		return exitOK
	default:
		return unknownCommand(stderr, prog, command)
	}
}

// subcommands maps each command that reads the arguments after it to the
// function that runs it, which gets the name the program was invoked as and
// those arguments.
func subcommands() map[string]func(ctx context.Context, env Env, prog string, args []string) int {
	return map[string]func(ctx context.Context, env Env, prog string, args []string) int{
		"run":           runCommand,
		commandOfKernel: kernelCommand,
		"news":          newsCommand,
		"config":        configCommand,
	}
}

// RunStore makes the directories of the runs, each with its log.
type RunStore interface {
	// Create makes the directory of a run that starts at now, and opens its
	// log.
	Create(now time.Time) (rundir.Run, error)
	// Prune removes the oldest run directories, so that keep of them are
	// left, current among them; 0 keeps them all.
	Prune(keep int, current string) error
	// StateDir returns the state directory, under which the run
	// directories are, made when it is missing, once it is known that no
	// other user can change it.
	StateDir() (string, error)
}

// runOptions are the options of `run`.
type runOptions struct {
	yes       bool
	pretend   bool
	forceSync bool
}

// stepRun is a command that runs steps, `run` or `kernel`: its plan and
// its hooks.
type stepRun struct {
	// hooks are the hooks of the command, as the configuration sets them.
	hooks config.Hooks
	// plan returns the plan, whose steps may look at the system through
	// env, with assistant, nil for none, for the AI actions of their
	// questions, and runDir, the run's directory, "" for a pretend, which
	// has none.
	// An error says why the command cannot run its steps.
	plan func(ctx context.Context, env pipeline.Env, assistant *ai.Assistant, runDir string) (steps.Plan, error)
}

// find returns the plan of what, as its plan function does, and whether
// it found it: when not, it has said why on the env's printer.
func (what stepRun) find(ctx context.Context, env pipeline.Env, assistant *ai.Assistant,
	runDir string,
) (steps.Plan, bool) {
	plan, err := what.plan(ctx, env, assistant, runDir)
	if err != nil {
		env.Printer.Failure(err.Error())

		return plan, false
	}

	return plan, true
}

// runCommand runs `run`: the built-in steps, one after the other, or with
// --pretend what they would do.
func runCommand(ctx context.Context, env Env, prog string, args []string) int {
	options, valid := parseRunOptions(env.Stderr, prog, args)
	if !valid {
		return exitUsage
	}

	cfg, err := config.Load(ctx, env.Root)
	if err != nil {
		return reportProblems(env.Stderr, err)
	}

	return runOrPretend(ctx, env, cfg, options.yes, options.pretend, stepRun{
		hooks: cfg.Hooks,
		plan: func(_ context.Context, _ pipeline.Env, assistant *ai.Assistant, runDir string) (steps.Plan, error) {
			return steps.Plan{
				Steps:    stepsOf(cfg, options, assistant, runDir),
				Failures: steps.FailureScope{Conversation: nil, Directories: nil},
			}, nil
		},
	})
}

// kernelCommand runs `kernel`: the steps that upgrade a kernel built from
// sources, one after the other, or with --pretend what they would do; or,
// followed by revert, `kernel revert`.
func kernelCommand(ctx context.Context, env Env, prog string, args []string) int {
	if len(args) > 0 && args[0] == revertCommand {
		return kernelRevertCommand(ctx, env, prog, args[1:])
	}

	options, valid := parseKernelOptions(env.Stderr, prog, commandOfKernel, args)
	if !valid {
		return exitUsage
	}

	cfg, err := config.Load(ctx, env.Root)
	if err != nil {
		return reportProblems(env.Stderr, err)
	}

	return runOrPretend(ctx, env, cfg, options.yes, options.pretend, stepRun{
		hooks: cfg.Kernel.Hooks,
		plan: func(ctx context.Context, env pipeline.Env, assistant *ai.Assistant, runDir string) (steps.Plan, error) {
			return steps.Kernel(ctx, env, cfg, steps.Options{
				ForceSync: false, Assistant: assistant, RunDir: runDir, Limits: limitsOf(cfg.AI.Investigation),
			})
		},
	})
}

// kernelRevertCommand runs `kernel revert`: the steps that undo the last
// upgrade of `kernel`, one after the other, or with --pretend what they
// would do.
func kernelRevertCommand(ctx context.Context, env Env, prog string, args []string) int {
	options, valid := parseKernelOptions(env.Stderr, prog, commandOfKernel+" "+revertCommand, args)
	if !valid {
		return exitUsage
	}

	cfg, err := config.Load(ctx, env.Root)
	if err != nil {
		return reportProblems(env.Stderr, err)
	}

	return runOrPretend(ctx, env, cfg, options.yes, options.pretend, stepRun{
		hooks: cfg.Kernel.Revert.Hooks,
		plan: func(ctx context.Context, env pipeline.Env, assistant *ai.Assistant, runDir string) (steps.Plan, error) {
			return steps.KernelRevert(ctx, env, cfg, steps.Options{
				ForceSync: false, Assistant: assistant, RunDir: runDir, Limits: limitsOf(cfg.AI.Investigation),
			})
		},
	})
}

// runOrPretend runs the steps of what, taking the usual answer to every
// question when yes is set, or with pretend shows what they would do.
func runOrPretend(ctx context.Context, env Env, cfg config.Config, yes, pretended bool, what stepRun) int {
	printer := ui.Printer{Out: env.Stdout, Colors: cfg.Colors, Color: env.Color, Log: nil}

	if pretended {
		return pretend(ctx, env, cfg, printer, what)
	}

	return runSteps(ctx, env, cfg, printer, yes, what)
}

// pretend shows what the steps of what would do, without the lock or a run
// directory: it changes nothing.
func pretend(ctx context.Context, env Env, cfg config.Config, printer ui.Printer, what stepRun) int {
	if elevation.IsRoot(env.System) {
		printer.Notice(runningAsRoot)
	}

	program, err := elevation.Resolve(cfg.Elevation.Method, env.System)
	if err != nil {
		printer.Notice(err.Error() + "; a run would stop before its first step")
	}

	// --pretend runs nothing as root, so there is nothing to keep, nor to
	// authenticate for.
	stepsEnv := newStepsEnv(env, printer, throughAlone(program), nil, false)
	stepsEnv.Hooks = steps.Hooks(what.hooks)

	plan, found := what.find(ctx, stepsEnv, nil, "")
	if !found {
		return exitProblem
	}

	sayWhatDoasMustKeep(printer, program, cfg.Elevation.KeepEnv, stepsEnv.Hooks)

	return exitStatus(pipeline.Pretend(ctx, stepsEnv, plan.Steps))
}

// runSteps runs the steps of what while it holds the lock, with a log in a
// run directory of their own, taking the usual answer to every question
// when yes is set.
func runSteps(ctx context.Context, env Env, cfg config.Config, printer ui.Printer, yes bool, what stepRun) int {
	// The user can stop the run at the question after a failed sudo -v,
	// below the steps.
	ctx, stop := context.WithCancel(ctx)
	defer stop()

	release, err := env.Lock.Lock(ctx)
	if err != nil {
		printer.Failure(err.Error())

		return exitProblem
	}

	// The kernel frees the lock when emergup ends anyway.
	defer func() { _ = release() }()

	run, err := env.Runs.Create(env.now()())
	if err != nil {
		printer.Failure(err.Error())

		return exitProblem
	}

	// The log is best effort, as the copy the runner writes to it.
	defer func() { _ = run.Log.Close() }()

	printer.Log = run.Log

	// Every run that has a directory ends by saying where its log is.
	defer printer.Info("The log is in " + run.LogPath)

	if err := env.Runs.Prune(cfg.Runs.Keep, run.Dir); err != nil {
		printer.Notice("could not remove the oldest run directories: " + err.Error())
	}

	if elevation.IsRoot(env.System) {
		printer.Notice(runningAsRoot)
	}

	// Without a way to run the commands that need root, a run stops before
	// its first step rather than halfway through.
	program, err := elevation.Resolve(cfg.Elevation.Method, env.System)
	if err != nil {
		printer.Failure(err.Error())

		return exitProblem
	}

	root := rootCommands{program: program, keep: cfg.Elevation.KeepEnv, validate: cfg.Elevation.Validate, stop: stop}
	stepsEnv, failures, assistant := newRunEnv(env, cfg, printer, root, run, yes, what.hooks)

	// The steps may need to look at the system first, and a command that
	// cannot run them ends before any hook.
	plan, found := what.find(ctx, stepsEnv, assistant, run.Dir)
	if !found {
		return exitProblem
	}

	stepsEnv.FailureHelps = failures.helps(assistant, cfg.AI.Investigation, stepsEnv.Runner, plan.Failures)

	sayWhatDoasMustKeep(printer, program, cfg.Elevation.KeepEnv, stepsEnv.Hooks)

	result := pipeline.Run(ctx, stepsEnv, plan.Steps).Result

	for _, dir := range failures.written {
		printer.Info("The failure report is in " + dir)
	}

	return exitStatus(result)
}

// newRunEnv returns what the steps of run work with: commands run as root
// says, the command's hooks are hooks, and the usual answer to every
// question is taken when yes is set. With it come the run's failure
// report and the assistant of the steps' questions, nil for none.
func newRunEnv(env Env, cfg config.Config, printer ui.Printer, root rootCommands, run rundir.Run, yes bool,
	hooks config.Hooks,
) (pipeline.Env, *failureReport, *ai.Assistant) {
	stepsEnv := newStepsEnv(env, printer, root, run.Log, yes)
	stepsEnv.Hooks = steps.Hooks(hooks)
	stepsEnv.HookEnv = pipeline.RunDirEnv(run.Dir, run.LogPath)

	failures := newFailureReport(env, stepsEnv.Runner, run, printer)
	stepsEnv.Runner = failures.recorder
	stepsEnv.Observer = failures
	// A run directory is runs/<name> in the state directory.
	assistant := newAssistant(cfg.AI, env, failures.recorder.Next, stepsEnv.Menu, filepath.Dir(filepath.Dir(run.Dir)))

	return stepsEnv, failures, assistant
}

// newFailureReport returns the failure report of run, whose steps run
// their commands with next. Every command goes through its recorder, so
// that the report of a step that fails has its command and output; the
// report's own queries run through it too, as the steps' commands do.
func newFailureReport(env Env, next runner.Runner, run rundir.Run, printer ui.Printer) *failureReport {
	return &failureReport{
		recorder: &report.Recorder{Next: next},
		open:     env.openReport(),
		dir:      filepath.Join(run.Dir, reportDirName),
		log:      run.LogPath,
		printer:  printer,
		failures: 0,
		written:  nil,
		kept:     nil,
	}
}

// failureReport writes a failure report for each failure of a step of a
// run: the first in dir, the next ones in dir-2, dir-3 and so on. It is the
// run's pipeline.StepObserver.
type failureReport struct {
	recorder *report.Recorder
	open     func(path string) (ReportDir, error)
	// dir is where the first report goes, log the path of the run's log.
	dir string
	log string
	// printer says what a report could not have.
	printer ui.Printer
	// failures counts the failures; written are the directories of the
	// reports written, in order.
	failures int
	written  []string
	// kept holds the files of the last report that an explanation of its
	// failure reads, by name; none when it could not be written.
	kept map[string]*bytes.Buffer
}

// Started implements pipeline.StepObserver: what ran before the step, its
// hooks before it included, is not the step's own.
func (f *failureReport) Started(pipeline.Step) {
	f.recorder.Forget()
}

// Failed implements pipeline.StepObserver: it writes the report of step,
// whose last command, if it ran one, is the recorder's last.
func (f *failureReport) Failed(ctx context.Context, step pipeline.Step, stepReport pipeline.StepReport) {
	f.failures++

	path := f.dir
	if f.failures > 1 {
		path = f.dir + "-" + strconv.Itoa(f.failures)
	}

	f.kept = nil

	dir, err := f.open(path)
	if err != nil {
		f.printer.Notice("no failure report: " + err.Error())

		return
	}

	ran, ranAny := f.recorder.Last()
	kept := map[string]*bytes.Buffer{}

	problems := report.Write(ctx, keepingFiles{Files: dir, kept: kept}, f.recorder, report.Failure{
		Step: step.Name(), Title: step.Title(), Reason: stepReport.Reason, Ran: ran, RanAny: ranAny, Log: f.log,
	})

	if err := dir.Close(); err != nil {
		problems = append(problems, err.Error())
	}

	for _, problem := range problems {
		f.printer.Notice("not in the failure report: " + problem)
	}

	f.written = append(f.written, path)
	f.kept = kept
}

// sayWhatDoasMustKeep says, when program is doas, which variables doas.conf
// must keep for the commands run as root: those of keep and, when one of
// hooks runs as root, its own; doas has no option to keep them itself.
func sayWhatDoasMustKeep(printer ui.Printer, program string, keep []string, hooks []pipeline.Hook) {
	if program != config.ElevationDoas.String() {
		return
	}

	names := slices.Clone(keep)
	if slices.ContainsFunc(hooks, func(hook pipeline.Hook) bool { return hook.Root || hook.RemedyRoot }) {
		names = append(names, pipeline.HookVariables()...)
	}

	if len(names) > 0 {
		printer.Notice("doas keeps only the variables doas.conf keeps: give its rule setenv { " +
			strings.Join(names, " ") + " } for the commands run as root to get them")
	}
}

// stepsOf returns the steps of the run, the built-in ones and the custom
// ones, as cfg and the options of the run set them up, with assistant, nil
// for none, for the AI actions of their questions, and runDir, the run's
// directory, "" for a pretend, which has none.
func stepsOf(cfg config.Config, options runOptions, assistant *ai.Assistant, runDir string) []pipeline.Step {
	return steps.All(cfg, steps.Options{
		ForceSync: options.forceSync, Assistant: assistant, RunDir: runDir, Limits: limitsOf(cfg.AI.Investigation),
	})
}

// newStepsEnv returns what the steps work with: commands run as root
// says, copied to log, nil for none, and printer for the lines and the
// questions; the caller adds the hooks.
func newStepsEnv(env Env, printer ui.Printer, root rootCommands, log io.Writer, yes bool) pipeline.Env {
	menu := ui.Menu{Printer: printer, Keyboard: env.Keyboard, Yes: yes}

	return pipeline.Env{
		Runner:    root.runner(env, env.NewRunner(log), menu),
		Printer:   printer,
		Menu:      menu,
		Now:       env.now(),
		Root:      env.Root,
		LookPath:  env.System.LookPath,
		LookupEnv: env.System.LookupEnv,
		CanWrite:  env.System.CanWrite,
		CanRead:   env.System.CanRead,
		Hooks:     nil,
		HookEnv:   nil,
		Observer:  nil,

		FailureHelps: nil,
	}
}

// parseRunOptions reads the options of `run`; on a mistake it writes it with
// the usage and returns false.
func parseRunOptions(stderr io.Writer, prog string, args []string) (runOptions, bool) {
	options := runOptions{yes: false, pretend: false, forceSync: false}

	valid := parseFlags(stderr, prog, "run", args, map[string]*bool{
		"-y": &options.yes, "--yes": &options.yes, "-p": &options.pretend, "--pretend": &options.pretend,
		"--force-sync": &options.forceSync,
	})

	return options, valid
}

// parseFlags sets, for each of args, the flag of flags it names, args being
// those of command; on an argument that names none it writes the mistake
// with the usage and returns false.
func parseFlags(stderr io.Writer, prog, command string, args []string, flags map[string]*bool) bool {
	for _, arg := range args {
		flag, known := flags[arg]

		switch {
		case known:
			*flag = true
		case strings.HasPrefix(arg, "-"):
			unknownOption(stderr, prog, command, arg)

			return false
		default:
			unexpectedArgument(stderr, prog, command, arg)

			return false
		}
	}

	return true
}

// commandOfKernel upgrades a kernel, and revertCommand, after it, undoes
// the last upgrade.
const (
	commandOfKernel = "kernel"
	revertCommand   = "revert"
)

// kernelOptions are the options of `kernel` and of `kernel revert`.
type kernelOptions struct {
	yes     bool
	pretend bool
}

// parseKernelOptions reads the options of command, `kernel` or `kernel
// revert`; on a mistake it writes it with the usage and returns false.
func parseKernelOptions(stderr io.Writer, prog, command string, args []string) (kernelOptions, bool) {
	options := kernelOptions{yes: false, pretend: false}

	valid := parseFlags(stderr, prog, command, args, map[string]*bool{
		"-y": &options.yes, "--yes": &options.yes, "-p": &options.pretend, "--pretend": &options.pretend,
	})

	return options, valid
}

// exitStatus returns the exit status of a run that ended with result.
func exitStatus(result pipeline.Result) int {
	switch result {
	case pipeline.RunFinished:
		return exitOK
	case pipeline.RunFailed:
		return exitProblem
	case pipeline.RunStopped:
		return exitStopped
	}

	return exitProblem
}

// openReport returns how env opens the directory of a failure report.
func (env Env) openReport() func(path string) (ReportDir, error) {
	if env.OpenReport != nil {
		return env.OpenReport
	}

	return func(path string) (ReportDir, error) { return report.OpenDir(path) }
}

// apiClient returns the client of the Anthropic API that env gives.
func (env Env) apiClient() anthropic.Client {
	if env.NewAPIClient != nil {
		return env.NewAPIClient()
	}

	return anthropic.NewClient()
}

// now returns env's clock.
func (env Env) now() func() time.Time {
	if env.Now != nil {
		return env.Now
	}

	return time.Now
}

// newsCommand runs `news`: the unread news items, read if the user says
// so, or with --all every item. It keeps no log and takes no lock: it
// changes only Portage's record of the news read.
func newsCommand(ctx context.Context, env Env, prog string, args []string) int {
	all, valid := parseNewsOptions(env.Stderr, prog, args)
	if !valid {
		return exitUsage
	}

	cfg, err := config.Load(ctx, env.Root)
	if err != nil {
		return reportProblems(env.Stderr, err)
	}

	printer := ui.Printer{Out: env.Stdout, Colors: cfg.Colors, Color: env.Color, Log: nil}

	if elevation.IsRoot(env.System) {
		printer.Notice(runningAsRoot)
	}

	// The user can stop it at the question after a failed sudo -v, below
	// the step.
	ctx, stop := context.WithCancel(ctx)
	defer stop()

	// Only the read can need root, and it runs through the elevated runner:
	// the commands of this environment run as they are.
	stepsEnv := newStepsEnv(env, printer, throughAlone(""), nil, false)

	outcome := steps.News(ctx, stepsEnv, steps.NewsOptions{
		Config: cfg.Steps.News,
		All:    all,
		Assistant: func() *ai.Assistant {
			return newsAssistant(cfg.AI, env, stepsEnv.Runner, stepsEnv.Menu)
		},
		Elevated: func() (runner.Runner, error) {
			return newsElevation(env, stepsEnv.Menu, cfg.Elevation, stop)
		},
	})

	// Ended once `news` is stopped, at a question or by a signal, the read
	// is stopped, not failed, as a step of a run is.
	if ctx.Err() != nil && outcome.Status != pipeline.Succeeded {
		outcome.Status = pipeline.Stopped
	}

	switch outcome.Status {
	case pipeline.Skipped:
		printer.Skip(outcome.Reason)
	case pipeline.Failed:
		printer.Failure(outcome.Reason)

		return exitProblem
	case pipeline.Stopped:
		return exitStopped
	case pipeline.NotRun, pipeline.Succeeded, pipeline.Disabled:
	}

	return exitOK
}

// newsElevation returns the runner of the read of the news as root, as
// settings say, or why there is none; menu asks the questions, and stop
// ends `news`. `news` asks for it only when the read needs root, so that a
// user who needs none can read without an elevation tool.
func newsElevation(
	env Env, menu ui.Menu, settings config.Elevation, stop context.CancelFunc,
) (elevation.Runner, error) {
	program, err := elevation.Resolve(settings.Method, env.System)
	if err != nil {
		return elevation.Runner{}, fmt.Errorf("marking them read needs root: %w", err)
	}

	sayWhatDoasMustKeep(menu.Printer, program, settings.KeepEnv, nil)

	root := rootCommands{program: program, keep: settings.KeepEnv, validate: settings.Validate, stop: stop}

	return root.runner(env, env.NewRunner(nil), menu), nil
}

// parseNewsOptions reads the options of `news` and reports whether --all is
// given; on a mistake it writes it with the usage and returns false.
func parseNewsOptions(stderr io.Writer, prog string, args []string) (bool, bool) {
	all := false

	valid := parseFlags(stderr, prog, "news", args, map[string]*bool{"--all": &all})

	return all, valid
}

// configCommand runs a subcommand of `config`: ai, check or show.
func configCommand(ctx context.Context, env Env, prog string, args []string) int {
	if len(args) == 0 {
		_, _ = fmt.Fprintf(env.Stderr, "%s config: missing subcommand, expected ai, check or show\n\n", prog)
		printUsage(env.Stderr, prog)

		return exitUsage
	}

	subcommand, rest := args[0], args[1:]

	var run func(ctx context.Context, env Env, prog string) int

	switch subcommand {
	case "ai":
		run = configAI
	case "check":
		run = configCheck
	case "show":
		run = configShow
	default:
		_, _ = fmt.Fprintf(env.Stderr, "%s config: unknown subcommand %q\n\n", prog, subcommand)
		printUsage(env.Stderr, prog)

		return exitUsage
	}

	if len(rest) > 0 {
		return unexpectedArgument(env.Stderr, prog, "config "+subcommand, rest[0])
	}

	return run(ctx, env, prog)
}

// configCheck runs `config check`: the files read, or each problem; and
// `config ai`, when it would turn AI assistance on.
func configCheck(ctx context.Context, env Env, prog string) int {
	cfg, origins, err := config.Inspect(ctx, env.Root)
	if err != nil {
		return reportProblems(env.Stderr, err)
	}

	if len(origins.Files) == 0 {
		_, _ = fmt.Fprintln(env.Stdout, "No configuration file: the generic defaults apply.")
	}

	for _, file := range origins.Files {
		_, _ = fmt.Fprintf(env.Stdout, "Read %s\n", file)
	}

	_, _ = fmt.Fprintln(env.Stdout, "The configuration is valid.")

	if program, offered := claudeCodeToTurnOn(env, cfg, origins); offered {
		_, _ = fmt.Fprintf(env.Stdout, "%s is installed: %s config ai turns AI assistance on with it.\n", program, prog)
	}

	return exitOK
}

// configShow runs `config show`: the configuration in effect, and where
// each value comes from.
func configShow(ctx context.Context, env Env, prog string) int {
	cfg, origins, err := config.Inspect(ctx, env.Root)
	if err != nil {
		return reportProblems(env.Stderr, err)
	}

	if err := config.WriteTOML(env.Stdout, cfg, origins); err != nil {
		_, _ = fmt.Fprintf(env.Stderr, "%s config show: %v\n", prog, err)

		return exitProblem
	}

	return exitOK
}

// reportProblems writes each problem that err joins on its own line, then how
// many there are.
func reportProblems(stderr io.Writer, err error) int {
	problems := []error{err}

	var joined interface{ Unwrap() []error }
	if errors.As(err, &joined) {
		problems = joined.Unwrap()
	}

	for _, problem := range problems {
		_, _ = fmt.Fprintln(stderr, problem)
	}

	noun := "problems"
	if len(problems) == 1 {
		noun = "problem"
	}

	_, _ = fmt.Fprintf(stderr, "%d %s in the configuration.\n", len(problems), noun)

	return exitProblem
}

func unknownCommand(stderr io.Writer, prog, command string) int {
	kind := "command"
	if strings.HasPrefix(command, "-") {
		kind = "option"
	}

	_, _ = fmt.Fprintf(stderr, "%s: unknown %s %q\n\n", prog, kind, command)
	printUsage(stderr, prog)

	return exitUsage
}

func unknownOption(stderr io.Writer, prog, command, option string) {
	_, _ = fmt.Fprintf(stderr, "%s %s: unknown option %q\n\n", prog, command, option)
	printUsage(stderr, prog)
}

func unexpectedArgument(stderr io.Writer, prog, command, arg string) int {
	_, _ = fmt.Fprintf(stderr, "%s %s: unexpected argument %q\n\n", prog, strings.TrimLeft(command, "-"), arg)
	printUsage(stderr, prog)

	return exitUsage
}

func printUsage(w io.Writer, prog string) {
	_, _ = fmt.Fprintf(w, usage, prog)
}
