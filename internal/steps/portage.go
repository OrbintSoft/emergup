// SPDX-License-Identifier: GPL-3.0-or-later

package steps

import (
	"context"
	"fmt"
	"strings"

	"github.com/OrbintSoft/emergup/internal/runner"
)

// portageq is Portage's query tool, which the steps ask about the system.
const portageq = "portageq"

// exitError is a command that ended with a status other than 0.
type exitError struct {
	command string
	code    int
}

func (e exitError) Error() string {
	return fmt.Sprintf("%s exited with status %d", e.command, e.code)
}

// noOwner is the exit status with which portageq owners says that no
// package owns the files it was asked about.
const noOwner = 1

// owner is an installed package that owns some of the files asked about.
type owner struct {
	// pkg is the package, with its version:
	// "sys-kernel/gentoo-sources-6.12.5".
	pkg string
	// files are the files asked about that it owns.
	files []string
}

// ownersOf returns the installed packages that own some of files, as
// portageq owners names them, each with those it owns: none when no
// package owns any. The query changes nothing, so it runs unprivileged;
// what it says of the files no package owns is only logged.
func ownersOf(ctx context.Context, run runner.Runner, files ...string) ([]owner, error) {
	command := append([]string{portageq, "owners", "/"}, files...)

	result, err := run.Run(ctx, runner.Command{
		Args: command, Mode: runner.Query, Root: false, Env: nil, Watch: nil, Into: nil, Stdin: nil, Dir: "",
	})

	switch {
	case err != nil:
		return nil, err //nolint:wrapcheck // The runner's error names the command.
	case result.ExitCode == noOwner:
		return nil, nil
	case result.ExitCode != 0:
		return nil, exitError{command: command[0], code: result.ExitCode}
	}

	// Each package is on a line of its own, followed by its files,
	// indented; the files no package owns are named on standard error.
	var owners []owner

	for line := range strings.Lines(string(result.Output)) {
		text := strings.TrimSpace(line)

		switch {
		case text == "":
		case strings.HasPrefix(line, "\t"), strings.HasPrefix(line, " "):
			if len(owners) > 0 {
				owners[len(owners)-1].files = append(owners[len(owners)-1].files, text)
			}
		default:
			owners = append(owners, owner{pkg: text, files: nil})
		}
	}

	return owners, nil
}
