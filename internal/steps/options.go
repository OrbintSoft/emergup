// SPDX-License-Identifier: GPL-3.0-or-later

package steps

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/runner"
)

// helpSeparator is the line that the help command writes before and after
// the help of each option; helpConfig names, as an argument of make, the
// configuration it reads.
const (
	helpSeparator = "-----"
	helpConfig    = "KCONFIG_CONFIG="
)

// defaultPager shows the options when the user's environment names no
// pager in PAGER.
const defaultPager = "less"

// helpIndent is the indentation of an option's help in the listing.
const helpIndent = "    "

// The line of an option's help that names the option, without the prefix
// of a configuration's lines; and that prefix.
var helpSymbol = regexp.MustCompile(`^Symbol: ([A-Za-z0-9_]+) \[`)

const (
	helpSymbolPrefix = "Symbol: "
	configPrefix     = "CONFIG_"
)

// showOptions writes the options of the configuration made that changes
// holds, with the help of the new ones and of the removed ones, into a file
// of the run directory, as the invoking user, and opens it in the user's
// pager. What fails is said, and the question comes back all the same.
func (c *configuring) showOptions(ctx context.Context, changes optionChanges) {
	if changes.none() {
		c.env.Printer.Info("no option is new, removed or changed")

		return
	}

	listing, listed := c.listing(ctx, changes)
	if !listed {
		return
	}

	file := path.Join(c.step.runDir, "options-"+c.tree.name)

	outcome := saveAsUser(ctx, c.env, listing, file)
	if outcome.Status != pipeline.Succeeded {
		c.env.Printer.Notice(outcome.Reason)

		return
	}

	c.env.Printer.Info("the options are in " + file)

	pager := c.pager()

	outcome = runCommand(ctx, c.env, runner.Command{
		Args: append(pager, file), Mode: runner.Terminal, Root: false, Env: nil, Watch: nil, Into: nil, Stdin: nil,
		Dir: "",
	}, path.Base(pager[0]))
	if outcome.Status != pipeline.Succeeded {
		c.env.Printer.Notice(outcome.Reason)
	}
}

// listing returns the text that lists the options changes holds: the new
// ones with their values and their help, the removed ones with the values
// they had and their help, and the changed ones with their values. It
// returns false when the copy of the running kernel's configuration, which
// the help of the new options needs, could not be made.
func (c *configuring) listing(ctx context.Context, changes optionChanges) ([]byte, bool) {
	paragraphs := []string{fmt.Sprintf("The options of %s against the running kernel's configuration (%s).",
		c.tree.name, c.step.upgrade.running.release)}

	if len(changes.added) > 0 {
		if !c.copyRunning(ctx) {
			return nil, false
		}

		help, noHelp := c.help(ctx, "new", c.tree.path(), c.copied)
		paragraphs = append(paragraphs, section(count(len(changes.added), "new option"), noHelp, changes.added, help)...)
	}

	if len(changes.removed) > 0 {
		help, noHelp := c.removedHelp(ctx)
		paragraphs = append(paragraphs,
			section(count(len(changes.removed), "removed option"), noHelp, changes.removed, help)...)
	}

	if len(changes.changed) > 0 {
		paragraphs = append(paragraphs, section(count(len(changes.changed), "changed option"), "", changes.changed, nil)...)
	}

	return []byte(strings.Join(paragraphs, "\n\n") + "\n"), true
}

// removedHelp returns the help of the options that the configuration made
// removes, from the running kernel's tree, or why there is none.
func (c *configuring) removedHelp(ctx context.Context) (map[string]string, string) {
	tree := c.step.upgrade.running.tree
	if tree == "" {
		return nil, "the running kernel's tree is not known"
	}

	makefile := path.Join(tree, treeMakefile)

	_, err := fs.Stat(c.env.Root, relative(makefile))

	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, "the running kernel's tree, " + tree + ", is not installed"
	case err != nil:
		return nil, fmt.Sprintf("could not read %s: %v", makefile, err)
	}

	return c.help(ctx, "removed", tree, path.Join(c.tree.path(), dotConfig))
}

// help returns the help of the options that the configuration file has no
// value for, by name, as the help command writes it, run as root in tree;
// these are the options of which. When it cannot be read, it says so, and
// returns why.
func (c *configuring) help(ctx context.Context, which, tree, file string) (map[string]string, string) {
	command := slices.Concat(c.step.config.HelpCommand, []string{helpConfig + file})

	result, err := c.env.Runner.Run(ctx, runner.Command{
		Args: command, Mode: runner.Capture, Root: true, Env: nil, Watch: nil, Into: nil, Stdin: nil, Dir: tree,
	})

	var noHelp string

	switch {
	case err != nil:
		noHelp = err.Error()
	case result.ExitCode != 0:
		noHelp = exitError{command: path.Base(command[0]), code: result.ExitCode}.Error()
	default:
		return parseHelp(result.Output), ""
	}

	c.env.Printer.Notice("could not read the help of the " + which + " options: " + noHelp)

	return nil, noHelp
}

// pager returns the command of the user's pager: PAGER, split at spaces,
// or else defaultPager.
func (c *configuring) pager() []string {
	value, _ := c.env.LookupEnv("PAGER")
	if pager := strings.Fields(value); len(pager) > 0 {
		return pager
	}

	return []string{defaultPager}
}

// listedOption is an option of the listing, which writes itself as its
// line there.
type listedOption interface {
	fmt.Stringer

	optionName() string
}

// section returns the paragraphs of the listing of options: the heading,
// with why they are without help when noHelp says, then each option, with
// its help, if help has it.
func section[O listedOption](heading, noHelp string, options []O, help map[string]string) []string {
	head := heading + ":"
	if noHelp != "" {
		head += "\nNo help: " + noHelp + "."
	}

	paragraphs := make([]string, 0, 1+len(options))
	paragraphs = append(paragraphs, head)

	for _, each := range options {
		paragraphs = append(paragraphs, withHelp(each.String(), help[each.optionName()]))
	}

	return paragraphs
}

// withHelp returns line, then help, if there is one, indented.
func withHelp(line, help string) string {
	if help == "" {
		return line
	}

	rows := strings.Split(help, "\n")
	for index, row := range rows {
		if row != "" {
			rows[index] = helpIndent + row
		}
	}

	return line + "\n" + strings.Join(rows, "\n")
}

// parseHelp returns the help of each option that output, written by the
// help command, holds, by the option's name, without the line that names it
// first. Each help is between two separators; a separator that comes
// before the line of the option's symbol is part of the help, and what is
// outside the separators, such as the lines of the build of the
// configuration tool, is left out.
func parseHelp(output []byte) map[string]string {
	help := map[string]string{}

	var (
		inside bool
		lines  []string
		name   string
		named  bool
	)

	scanner := bufio.NewScanner(bytes.NewReader(output))
	for scanner.Scan() {
		line := scanner.Text()

		switch {
		case !inside:
			inside = line == helpSeparator
		case line == helpSeparator && named:
			if name != "" {
				help[name] = helpText(name, lines)
			}

			inside, lines, name, named = false, lines[:0], "", false
		default:
			lines = append(lines, line)

			if strings.HasPrefix(line, helpSymbolPrefix) {
				named, name = true, ""
				if match := helpSymbol.FindStringSubmatch(line); match != nil {
					name = configPrefix + match[1]
				}
			}
		}
	}

	return help
}

// helpText returns the help of the option name, from its lines: without
// the line that names it first, nor the empty lines around it.
func helpText(name string, lines []string) string {
	lines = trimEmpty(lines)
	if len(lines) > 0 && lines[0] == name+":" {
		lines = trimEmpty(lines[1:])
	}

	return strings.Join(lines, "\n")
}

// trimEmpty returns lines without the empty ones at their start and end.
func trimEmpty(lines []string) []string {
	for len(lines) > 0 && strings.TrimSpace(lines[0]) == "" {
		lines = lines[1:]
	}

	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}

	return lines
}
