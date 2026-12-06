// SPDX-License-Identifier: GPL-3.0-or-later

package steps

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"

	"github.com/OrbintSoft/emergup/internal/ai"
	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/ui"
)

// The make variables that run command on a copy of a configuration: the
// copy, and that kconfig writes it in place, so that it stays the invoking
// user's, with no backup next to it.
const (
	configVariable    = "KCONFIG_CONFIG="
	overwriteVariable = "KCONFIG_OVERWRITECONFIG=1"
)

// The answers to the question whether to apply the values an AI proposed.
//
//nolint:gochecknoglobals // Constant actions, compared by value.
var (
	applyValues = ui.Action{Key: 'y', Name: "apply them"}
	keepConfig  = ui.Action{Key: 'n', Name: "go back to the configuration"}
)

// setting returns what the d action of the question about made, the
// configuration made, needs: material gives what it sends, and the values
// the AI proposes are applied to made.
func (c *configuring) setting(made []byte, material func(ctx context.Context) []ai.Part) *ai.Setting {
	return &ai.Setting{
		Name:    "propose values",
		Request: func(ctx context.Context) ai.Request { return ai.ProposeKernelOptions(material(ctx)...) },
		Apply: func(ctx context.Context, values []ai.Value) (bool, error) {
			return c.applyValues(ctx, made, values)
		},
	}
}

// applyValues sets values on a copy of made, the configuration made, in
// the run directory, with the tree's scripts/config as the invoking user,
// runs command on the copy as root, says which values would not hold, and
// shows the differences the copy makes to the tree's configuration; once
// the user confirms them, it installs the copy in its place, as root. It
// reports whether it did, so that the options are counted again: a copy
// that fails to install is said, and they are counted all the same. Values
// that cannot be set, or that change nothing, leave the configuration as
// it is; a stop at the question is ui.ErrAborted.
func (c *configuring) applyValues(ctx context.Context, made []byte, values []ai.Value) (bool, error) {
	copied, err := c.setValues(ctx, made, values)
	if err != nil {
		return false, err
	}

	c.sayNotHeld(values, parseConfig(copied))

	config := path.Join(c.tree.path(), dotConfig)
	if bytes.Equal(copied, made) {
		c.env.Printer.Info("The values change nothing in " + config + ".")

		return false, nil
	}

	c.diff(ctx, c.step.config.DiffCommand, config, c.proposed())

	action, err := c.env.Menu.Ask(ctx, "Apply these values to "+config+"?", applyValues, keepConfig)

	switch {
	case err != nil:
		return false, fmt.Errorf("asking whether to apply the values: %w", err)
	case action == keepConfig:
		return false, nil
	}

	if outcome := saveAsRoot(ctx, c.env, copied, config, readable); outcome.Status != pipeline.Succeeded {
		c.env.Printer.Notice(outcome.Reason)
	}

	return true, nil
}

// setValues sets values on the invoking user's copy of made, the
// configuration made, and runs command on it, and returns the copy, or
// why it could not.
func (c *configuring) setValues(ctx context.Context, made []byte, values []ai.Value) ([]byte, error) {
	copied := c.proposed()
	script := path.Join(c.tree.path(), "scripts", "config")
	command := c.step.config.Command

	outcome := saveAsUser(ctx, c.env, made, copied)
	if outcome.Status == pipeline.Succeeded {
		outcome = runCommand(ctx, c.env, runner.Command{
			Args: slices.Concat([]string{script, "--file", copied}, scriptArgs(values)), Mode: runner.Stream,
			Root: false, Env: nil, Watch: nil, Into: nil, Stdin: nil, Dir: "",
		}, path.Base(script))
	}

	if outcome.Status == pipeline.Succeeded {
		outcome = runCommand(ctx, c.env, runner.Command{
			Args: slices.Concat(command, []string{configVariable + copied, overwriteVariable}), Mode: runner.Stream,
			Root: true, Env: nil, Watch: nil, Into: nil, Stdin: nil, Dir: c.tree.path(),
		}, path.Base(command[0]))
	}

	if outcome.Status != pipeline.Succeeded {
		return nil, errors.New(outcome.Reason) //nolint:err113 // The reason the outcome gives.
	}

	data, err := fs.ReadFile(c.env.Root, relative(copied))
	if err != nil {
		return nil, fmt.Errorf("could not read %s: %w", copied, err)
	}

	return data, nil
}

// proposed returns the invoking user's copy of the configuration that the
// values an AI proposed are set on, in the run directory.
func (c *configuring) proposed() string {
	return path.Join(c.step.runDir, "config-"+c.tree.name+"-proposed")
}

// scriptArgs returns the arguments of scripts/config that set values: y
// builds an option in, m as a module, n leaves it unset, a string in
// double quotes is set without them, and a number as it is.
func scriptArgs(values []ai.Value) []string {
	args := make([]string, 0, len(values)*3) //nolint:mnd // An option, its value, and the action.

	for _, value := range values {
		switch {
		case value.Value == "y":
			args = append(args, "--enable", value.Option)
		case value.Value == "m":
			args = append(args, "--module", value.Option)
		case value.Value == unsetValue:
			args = append(args, "--disable", value.Option)
		case strings.HasPrefix(value.Value, `"`):
			args = append(args, "--set-str", value.Option, strings.Trim(value.Value, `"`))
		default:
			args = append(args, "--set-val", value.Option, value.Value)
		}
	}

	return args
}

// sayNotHeld says the values that the copy, whose options are options,
// does not have, with the value it has instead: command drops a value
// whose dependencies are not met.
func (c *configuring) sayNotHeld(values []ai.Value, options map[string]string) {
	var rows []string

	for _, value := range values {
		got, found := options[value.Option]
		if !found {
			got = unsetValue
		}

		if got == value.Value {
			continue
		}

		instead := "it would be " + got
		if got == unsetValue {
			instead = "it would not be set"
		}

		rows = append(rows, value.String()+": "+instead)
	}

	if len(rows) == 0 {
		return
	}

	c.env.Printer.Info("The values that would not hold:")

	for _, row := range rows {
		c.env.Printer.Row(ui.KindPlain, row)
	}
}
