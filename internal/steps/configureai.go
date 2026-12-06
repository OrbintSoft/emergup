// SPDX-License-Identifier: GPL-3.0-or-later

package steps

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"

	"github.com/OrbintSoft/emergup/internal/ai"
	"github.com/OrbintSoft/emergup/internal/runner"
)

// optionsTitle is the title of the part of configure's requests that lists
// the options that are new, removed or changed.
const optionsTitle = "The options that are new, removed or changed, with their help"

// helps returns the AI actions of the question about made, the
// configuration made, whose options changes counts: they explain its
// options, investigate them reading both trees, chat about them, and
// propose values for them, which are applied to made, in the conversation
// of the upgrade; the user may add the hardware to what they send. What
// they send is gathered once, when one of them first sends it.
func (c *configuring) helps(changes optionChanges, made []byte) []ai.Help {
	if c.step.assistant == nil {
		return nil
	}

	assistant := *c.step.assistant
	assistant.Extras.Hardware = c.hardware

	var gathered []ai.Part

	material := func(ctx context.Context) []ai.Part {
		if gathered == nil {
			gathered = c.material(ctx, changes, made)
		}

		return gathered
	}

	return assistant.HelpsIn(c.step.upgrade.conversation, "the options of "+c.tree.name,
		func(ctx context.Context) ai.Request { return ai.ExplainKernelOptions(material(ctx)...) },
		ai.Offers{
			Proposing: nil,
			Investigating: &ai.Investigating{
				Request: func(ctx context.Context) ai.Request { return ai.InvestigateKernelOptions(material(ctx)...) },
				Limits:  c.investigationLimits(),
				Runner:  c.env.Runner,
			},
			Merging: nil,
			Setting: c.setting(made, material),
		})
}

// material returns what the AI actions about made, the configuration made,
// whose options changes counts, send: the running kernel and the new tree,
// the options of changes with their help, as o lists them, and the options
// set in the running kernel's configuration and in made. What cannot be
// had is said, and left out.
func (c *configuring) material(ctx context.Context, changes optionChanges, made []byte) []ai.Part {
	parts := []ai.Part{runningKernelPart(c.step.upgrade.running), treePart("The new tree", c.tree)}

	if part, listed := c.optionsPart(ctx, changes); listed {
		parts = append(parts, part)
	}

	if part, found := runningOptionsPart(c.env, c.step.upgrade.running.release); found {
		parts = append(parts, part)
	}

	return append(parts, ai.Part{
		Title: "The options set in the new configuration, " + path.Join(c.tree.path(), dotConfig),
		Text:  setOptions(made),
	})
}

// optionsPart returns the part with the options of changes and their help,
// as o lists them, and whether they could be listed.
func (c *configuring) optionsPart(ctx context.Context, changes optionChanges) (ai.Part, bool) {
	if changes.none() {
		return ai.Part{Title: optionsTitle, Text: "No option is new, removed or changed.\n"}, true
	}

	listing, listed := c.listing(ctx, changes)

	return ai.Part{Title: optionsTitle, Text: string(listing)}, listed
}

// investigationLimits returns what an investigation of the options may do:
// what the configuration says, and read the new tree and the running
// kernel's, when it is there.
func (c *configuring) investigationLimits() ai.Limits {
	limits := c.step.limits
	trees := []string{c.tree.path()}

	if running := c.step.upgrade.running.tree; running != "" {
		if _, err := fs.Stat(c.env.Root, relative(running)); err == nil {
			trees = append(trees, running)
		}
	}

	limits.Directories = slices.Concat(limits.Directories, trees)

	return limits
}

// hardwareQuery is a command that writes some of the hardware of the
// system, and the package of its program.
type hardwareQuery struct {
	args []string
	pkg  string
}

// hardwareQueries are the commands whose output is the hardware that the
// user may add to configure's requests: the PCI devices with their
// drivers, and the loaded modules.
func hardwareQueries() []hardwareQuery {
	return []hardwareQuery{
		{args: []string{"lspci", "-k"}, pkg: "sys-apps/pciutils"},
		{args: []string{"lsmod"}, pkg: "sys-apps/kmod"},
	}
}

// errNotInstalled is the error of a query whose program is not installed.
var errNotInstalled = errors.New("not installed")

// hardwareError is the error of hardware that no query could read: why
// each could not.
type hardwareError []string

func (h hardwareError) Error() string { return strings.Join(h, "; ") }

// hardware returns the part the user can add to configure's requests with
// the hardware of the system: what the queries of hardwareQueries write,
// run as the invoking user. A query that cannot run, its program not
// installed, or that fails, is said with the step's printer and left out;
// when none ran, it returns why.
func (c *configuring) hardware(ctx context.Context) (ai.Part, error) {
	var (
		sections []string
		unread   hardwareError
		without  []string
	)

	for _, query := range hardwareQueries() {
		output, err := c.queryHardware(ctx, query)
		if err != nil {
			unread = append(unread, err.Error())
			without = append(without, "the hardware is added without "+runner.CommandLine(query.args)+": "+err.Error())

			continue
		}

		sections = append(sections, "$ "+runner.CommandLine(query.args)+"\n"+output)
	}

	if len(sections) == 0 {
		return ai.Part{Title: "", Text: ""}, unread
	}

	for _, notice := range without {
		c.env.Printer.Notice(notice)
	}

	return ai.Part{Title: "The hardware", Text: strings.Join(sections, "\n")}, nil
}

// queryHardware runs query as the invoking user and returns what it wrote,
// ending with a newline, or why it could not.
func (c *configuring) queryHardware(ctx context.Context, query hardwareQuery) (string, error) {
	program, installed := programPath(c.env, query.args[0])
	if !installed {
		return "", fmt.Errorf("%s, of %s, is %w", query.args[0], query.pkg, errNotInstalled)
	}

	result, err := c.env.Runner.Run(ctx, runner.Command{
		Args: slices.Concat([]string{program}, query.args[1:]), Mode: runner.Capture, Root: false, Env: nil,
		Watch: nil, Into: nil, Stdin: nil, Dir: "",
	})

	switch {
	case err != nil:
		return "", err //nolint:wrapcheck // The runner's error names the command.
	case result.ExitCode != 0:
		return "", exitError{command: query.args[0], code: result.ExitCode}
	}

	return strings.TrimRight(string(result.Output), "\n") + "\n", nil
}
