// SPDX-License-Identifier: GPL-3.0-or-later

package steps

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/OrbintSoft/emergup/internal/ai"
	"github.com/OrbintSoft/emergup/internal/config"
	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/ui"
)

// dotConfig is the configuration of a kernel tree, in the tree.
const dotConfig = ".config"

// unsetValue is the value of an option that a configuration leaves unset.
const unsetValue = "n"

// listWidth is the width of the rows that list the files of a tree.
const listWidth = 76

// The lines of a kernel configuration that set an option, and that leave
// one unset.
var (
	setOption   = regexp.MustCompile(`^(CONFIG_[A-Za-z0-9_]+)=(.*)$`)
	unsetOption = regexp.MustCompile(`^# (CONFIG_[A-Za-z0-9_]+) is not set$`)
)

// The actions of the question of the configuration made.
//
//nolint:gochecknoglobals // Constant actions, compared by value.
var (
	buildWithIt = ui.Action{Key: 'b', Name: "build with it"}
	showOptions = ui.Action{Key: 'o', Name: "show the options with their help"}
	viewConfig  = ui.Action{Key: 'v', Name: "view the differences"}
	openTool    = ui.Action{Key: 't', Name: "open the configuration tool"}
	listFiles   = ui.Action{Key: 'l', Name: "list the files of the tree"}
)

// configureStep makes the configuration of the tree to build from the
// running kernel's, gives its new options their defaults, and asks what to
// do with it. Its commands run in the tree, as root; the differences, and
// the options with their help, are shown as the invoking user, from files
// in runDir: a copy of the running kernel's configuration, and the listing
// of the options. The AI actions of its question are assistant's, nil for
// none, and an investigation may do what limits say.
type configureStep struct {
	config    config.KernelConfigure
	upgrade   *kernelUpgrade
	runDir    string
	assistant *ai.Assistant
	limits    ai.Limits
}

// Name implements pipeline.Step.
func (configureStep) Name() string { return "configure" }

// Title implements pipeline.Step.
func (configureStep) Title() string { return "configure the new kernel" }

// Enabled implements pipeline.Step.
func (s configureStep) Enabled() bool { return s.config.Enabled }

// ConfirmsItself implements pipeline.SelfConfirming: the step asks once it
// has made the configuration.
func (configureStep) ConfirmsItself() bool { return true }

// Pretend implements pipeline.Step. It reads the running kernel's
// configuration, and changes nothing.
func (s configureStep) Pretend(_ context.Context, env pipeline.Env) ([]string, error) {
	source, _, err := runningConfig(env.Root, s.upgrade.running.release)

	switch {
	case errors.Is(err, errNoRunningConfig):
		return []string{err.Error() + ": the step would fail"}, nil
	case err != nil:
		return nil, err
	}

	return []string{
		"would copy the running kernel's configuration, from " + source + ", into the chosen tree, " +
			"unless the tree has one, then run in the tree, as root: " + strings.Join(s.config.Command, " "),
		"then would ask whether to build with it",
	}, nil
}

// Run implements pipeline.Step.
func (s configureStep) Run(ctx context.Context, env pipeline.Env) pipeline.Outcome {
	tree := s.upgrade.tree
	if tree.name == "" {
		return pipeline.Fail(errNoTree.Error())
	}

	_, running, err := runningConfig(env.Root, s.upgrade.running.release)
	if err != nil {
		return pipeline.Fail(err.Error())
	}

	fresh, outcome, goOn := s.startAgain(ctx, env, tree)
	if !goOn {
		return outcome
	}

	if fresh {
		outcome = saveAsRoot(ctx, env, running, path.Join(tree.path(), dotConfig), readable)
		if outcome.Status != pipeline.Succeeded {
			return outcome
		}
	}

	outcome = runCommand(ctx, env, runner.Command{
		Args: s.config.Command, Mode: runner.Stream, Root: true, Env: nil, Watch: nil, Into: nil, Stdin: nil,
		Dir: tree.path(),
	}, path.Base(s.config.Command[0]))
	if outcome.Status != pipeline.Succeeded {
		return outcome
	}

	session := configuring{step: s, env: env, tree: tree, running: running, copied: ""}

	return session.ask(ctx)
}

// startAgain reports whether the configuration of tree starts from the
// running kernel's: it does when the tree has none, and when it has one,
// from an earlier attempt, if the user says so. When the step cannot go
// on, it returns the step's outcome.
func (configureStep) startAgain(ctx context.Context, env pipeline.Env, tree kernelTree) (bool, pipeline.Outcome, bool) {
	_, err := fs.Stat(env.Root, relative(path.Join(tree.path(), dotConfig)))

	switch {
	case errors.Is(err, fs.ErrNotExist):
		return true, pipeline.Success(), true
	case err != nil:
		return false, pipeline.Fail(fmt.Sprintf("could not read the configuration of %s: %v", tree.name, err)), false
	}

	keep := ui.Action{Key: 'y', Name: "keep it"}
	again := ui.Action{Key: 'r', Name: "start again from the running kernel's"}
	abort := ui.Action{Key: 'a', Name: abortAction}

	action, err := env.Menu.Ask(ctx, tree.name+" already has a configuration, from an earlier attempt: keep it?",
		keep, again, abort)

	switch {
	case err != nil:
		return false, unanswered(err), false
	case action == abort:
		return false, pipeline.Abort(abortedRun), false
	}

	return action == again, pipeline.Success(), true
}

// configuring is the question about the configuration made for tree, from
// running, the running kernel's configuration; copied is the invoking
// user's copy of running, "" until the differences are first shown.
type configuring struct {
	step    configureStep
	env     pipeline.Env
	tree    kernelTree
	running []byte
	copied  string
}

// ask counts the options of the configuration made that are new, removed
// or changed against the running kernel's, and asks what to do with it,
// until the user builds with it or ends the run; after the configuration
// tool, it counts them again.
func (c *configuring) ask(ctx context.Context) pipeline.Outcome {
	running := parseConfig(c.running)

	for {
		data, err := fs.ReadFile(c.env.Root, relative(path.Join(c.tree.path(), dotConfig)))
		if err != nil {
			return pipeline.Fail(fmt.Sprintf("could not read the configuration of %s: %v", c.tree.name, err))
		}

		changes := compareConfigs(running, parseConfig(data))
		c.env.Printer.Info(changes.summary())

		if outcome, done := c.question(ctx, changes, data); done {
			return outcome
		}
	}
}

// question asks what to do with made, the configuration made, whose
// options changes counts, and does it: it returns the step's outcome and
// true once the user builds with it or ends the run, and false after the
// configuration tool, or values an AI proposed, change it. With the AI on,
// the question also offers its AI actions about the options.
func (c *configuring) question(ctx context.Context, changes optionChanges, made []byte) (pipeline.Outcome, bool) {
	actions := []ui.Action{buildWithIt, showOptions, viewConfig}
	if graphicalSession(c.env) && len(c.step.config.VisualDiffCommand) > 0 {
		actions = append(actions, viewInWindow)
	}

	actions = append(actions, openTool, listFiles, abortRun)
	helps := c.helps(changes, made)

	for {
		action, err := ai.Offer(ctx, c.env.Printer, c.env.Menu.Ask, "Build with this configuration?", actions, helps)

		switch {
		case err != nil:
			return unanswered(err), true
		case action == abortRun:
			return pipeline.Abort(abortedRun), true
		case action == openTool:
			c.openTool(ctx)

			return pipeline.Success(), false
		case slices.ContainsFunc(helps, func(help ai.Help) bool { return help.Action == action }):
			// An AI action that answers the question applied values.
			return pipeline.Success(), false
		case action == buildWithIt:
			return c.built(changes), true
		}

		c.look(ctx, action, changes)
	}
}

// look shows what action asks for: the options of changes with their
// help, the differences from the running kernel's configuration, or the
// files of the tree.
func (c *configuring) look(ctx context.Context, action ui.Action, changes optionChanges) {
	switch action {
	case showOptions:
		c.showOptions(ctx, changes)
	case viewConfig:
		c.view(ctx, c.step.config.DiffCommand)
	case viewInWindow:
		c.view(ctx, c.step.config.VisualDiffCommand)
	case listFiles:
		c.list()
	}
}

// built returns the outcome of the step that builds with the configuration
// made: under --yes, nobody having seen them, it notes the new options and
// the defaults they took.
func (c *configuring) built(changes optionChanges) pipeline.Outcome {
	outcome := pipeline.Success()
	if !c.env.Menu.Yes || len(changes.added) == 0 {
		return outcome
	}

	rows := make([]string, 0, len(changes.added))
	for _, option := range changes.added {
		rows = append(rows, option.String())
	}

	defaults := "defaults"
	if len(rows) == 1 {
		defaults = "default"
	}

	outcome.Notes = []pipeline.Note{{
		Text: fmt.Sprintf("%s of %s took the kernel's %s:", count(len(rows), "new option"), c.tree.name, defaults),
		Rows: rows,
	}}

	return outcome
}

// view shows the differences between the running kernel's configuration
// and the one made with command, as diff does.
func (c *configuring) view(ctx context.Context, command []string) {
	if c.copyRunning(ctx) {
		c.diff(ctx, command, c.copied, path.Join(c.tree.path(), dotConfig))
	}
}

// diff shows the differences between the configurations old and made with
// command, as the invoking user, attached to the terminal. A diff that
// fails is said, and the question comes back all the same; its status 1,
// differences found, is no failure.
func (c *configuring) diff(ctx context.Context, command []string, old, made string) {
	args := slices.Concat(command, []string{old, made})

	result, err := c.env.Runner.Run(ctx, runner.Command{
		Args: args, Mode: runner.Terminal, Root: false, Env: nil, Watch: nil, Into: nil, Stdin: nil, Dir: "",
	})

	switch {
	case err != nil:
		c.env.Printer.Notice(err.Error())
	case result.ExitCode != 0 && result.ExitCode != 1:
		c.env.Printer.Notice(fmt.Sprintf("%s exited with status %d", path.Base(args[0]), result.ExitCode))
	}
}

// copyRunning makes the invoking user's copy of the running kernel's
// configuration in the run directory, unless it is made already, and
// reports whether it is there; one that could not be made is said.
func (c *configuring) copyRunning(ctx context.Context) bool {
	if c.copied != "" {
		return true
	}

	copied := path.Join(c.step.runDir, "config-"+c.step.upgrade.running.release)

	outcome := saveAsUser(ctx, c.env, c.running, copied)
	if outcome.Status != pipeline.Succeeded {
		c.env.Printer.Notice(outcome.Reason)

		return false
	}

	c.copied = copied

	return true
}

// openTool runs the configuration tool in the tree, as root, attached to
// the terminal. A tool that fails is said, and the question comes back all
// the same.
func (c *configuring) openTool(ctx context.Context) {
	tool := c.step.config.Tool

	outcome := runCommand(ctx, c.env, runner.Command{
		Args: tool, Mode: runner.Terminal, Root: true, Env: nil, Watch: nil, Into: nil, Stdin: nil, Dir: c.tree.path(),
	}, path.Base(tool[0]))
	if outcome.Status != pipeline.Succeeded {
		c.env.Printer.Notice(outcome.Reason)
	}
}

// list writes the files of the tree's top directory, in rows, a directory
// with a slash after its name.
func (c *configuring) list() {
	entries, err := fs.ReadDir(c.env.Root, relative(c.tree.path()))
	if err != nil {
		c.env.Printer.Notice(fmt.Sprintf("could not list the files of %s: %v", c.tree.name, err))

		return
	}

	names := make([]string, 0, len(entries))

	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() {
			name += "/"
		}

		names = append(names, name)
	}

	for _, row := range inRows(names, listWidth) {
		c.env.Printer.Row(ui.KindPlain, row)
	}
}

// inRows returns names in rows no wider than width, two spaces apart; a
// name wider than width has a row of its own.
func inRows(names []string, width int) []string {
	var (
		rows []string
		row  string
	)

	for _, name := range names {
		switch {
		case row == "":
			row = name
		case len(row)+2+len(name) <= width:
			row += "  " + name
		default:
			rows = append(rows, row)
			row = name
		}
	}

	if row != "" {
		rows = append(rows, row)
	}

	return rows
}

// relative returns the path of the file at the absolute path name in a
// root file system.
func relative(name string) string {
	return strings.TrimPrefix(name, "/")
}

// option is an option of a kernel configuration and its value, unsetValue
// for one left unset.
type option struct {
	name  string
	value string
}

// String writes the option as a configuration does, without the comment
// sign of one left unset.
func (o option) String() string {
	if o.value == unsetValue {
		return o.name + " is not set"
	}

	return o.name + "=" + o.value
}

// optionName returns the name of the option.
func (o option) optionName() string { return o.name }

// parseConfig returns the value of each option that the kernel
// configuration text sets or leaves unset.
func parseConfig(text []byte) map[string]string {
	options := map[string]string{}
	scanner := bufio.NewScanner(bytes.NewReader(text))

	for scanner.Scan() {
		line := scanner.Text()

		if match := setOption.FindStringSubmatch(line); match != nil {
			options[match[1]] = match[2]
		} else if match := unsetOption.FindStringSubmatch(line); match != nil {
			options[match[1]] = unsetValue
		}
	}

	return options
}

// optionChanges are the options of a new configuration against an old
// one, by name: those it adds, with their values, those it removes, with
// the values they had, and those whose value it changes.
type optionChanges struct {
	added   []option
	removed []option
	changed []changedOption
}

// none reports whether no option is new, removed or changed.
func (c optionChanges) none() bool {
	return len(c.added) == 0 && len(c.removed) == 0 && len(c.changed) == 0
}

// changedOption is an option whose value a new configuration changes, was
// being the old one.
type changedOption struct {
	option

	was string
}

// String writes the option as a configuration does, and the value it had.
func (c changedOption) String() string {
	was := c.was
	if was == unsetValue {
		was = "not set"
	}

	return c.option.String() + ", was " + was
}

// compareConfigs returns the options that made adds, removes and changes
// against old.
func compareConfigs(old, made map[string]string) optionChanges {
	var changes optionChanges

	for _, name := range slices.Sorted(maps.Keys(made)) {
		value, inOld := old[name]

		switch {
		case !inOld:
			changes.added = append(changes.added, option{name: name, value: made[name]})
		case value != made[name]:
			changes.changed = append(changes.changed, changedOption{option: option{name: name, value: made[name]}, was: value})
		}
	}

	for _, name := range slices.Sorted(maps.Keys(old)) {
		if _, inMade := made[name]; !inMade {
			changes.removed = append(changes.removed, option{name: name, value: old[name]})
		}
	}

	return changes
}

// summary says how many options are new, removed and changed.
func (c optionChanges) summary() string {
	return fmt.Sprintf("%s, %d removed and %d changed, against the running kernel's configuration",
		count(len(c.added), "new option"), len(c.removed), len(c.changed))
}

// count writes number and what, plural unless number is 1: "2 new
// options".
func count(number int, what string) string {
	if number == 1 {
		return "1 " + what
	}

	return fmt.Sprintf("%d %ss", number, what)
}
