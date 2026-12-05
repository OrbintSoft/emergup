// SPDX-License-Identifier: GPL-3.0-or-later

package steps

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/OrbintSoft/emergup/internal/pipeline"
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

// noOwner is the exit status with which portageq owners and qfile say
// that no package owns the files they were asked about.
const noOwner = 1

// qfileProgram is the program of app-portage/portage-utils that finds the
// packages that own files, reading the package database itself: much
// faster than portageq owners.
const qfileProgram = "qfile"

// owner is an installed package that owns some of the files asked about.
type owner struct {
	// pkg is the package, with its version:
	// "sys-kernel/gentoo-sources-6.12.5".
	pkg string
	// files are the files asked about that it owns.
	files []string
}

// ownersOf returns the installed packages that own some of files, each
// with those it owns, what, such as "the packages of the kernel trees",
// being what they are looked for as: none when no package owns any. It
// asks qfile when the invoking user's PATH has it, which may name a
// package once for each of its files; otherwise portageq owners, which
// reads the files of every installed package, and so says first with
// env's printer what it looks for, and that qfile is faster. The queries
// change nothing, so they run unprivileged; what they say of the files no
// package owns is only logged.
func ownersOf(ctx context.Context, env pipeline.Env, what string, files ...string) ([]owner, error) {
	if _, err := env.LookPath(qfileProgram); err == nil {
		return qfileOwners(ctx, env.Runner, files)
	}

	env.Printer.Info("looking for " + what + ": portageq owners takes a while; qfile, of app-portage/portage-utils, " +
		"is faster")

	return portageqOwners(ctx, env.Runner, files)
}

// qfileOwners returns the installed packages that own some of files, as
// qfile names them: a line for each file a package owns, the package and
// the file apart by a colon.
func qfileOwners(ctx context.Context, run runner.Runner, files []string) ([]owner, error) {
	output, err := ownersQuery(ctx, run, slices.Concat(
		[]string{qfileProgram, "--verbose", "--nocolor", "--root=/", "--"}, files))
	if err != nil {
		return nil, err
	}

	var owners []owner

	for line := range strings.Lines(output) {
		if pkg, file, found := strings.Cut(strings.TrimSuffix(line, "\n"), ": "); found {
			owners = append(owners, owner{pkg: pkg, files: []string{file}})
		}
	}

	return owners, nil
}

// portageqOwners returns the installed packages that own some of files,
// as portageq owners names them: each package on a line of its own,
// followed by its files, indented.
func portageqOwners(ctx context.Context, run runner.Runner, files []string) ([]owner, error) {
	output, err := ownersQuery(ctx, run, slices.Concat([]string{portageq, "owners", "/"}, files))
	if err != nil {
		return nil, err
	}

	var owners []owner

	for line := range strings.Lines(output) {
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

// ownersQuery runs command, a query of the owners of files, and returns
// what it printed: "" when it says that no package owns any.
func ownersQuery(ctx context.Context, run runner.Runner, command []string) (string, error) {
	result, err := run.Run(ctx, runner.Command{
		Args: command, Mode: runner.Query, Root: false, Env: nil, Watch: nil, Into: nil, Stdin: nil, Dir: "",
	})

	switch {
	case err != nil:
		return "", err //nolint:wrapcheck // The runner's error names the command.
	case result.ExitCode == noOwner:
		return "", nil
	case result.ExitCode != 0:
		return "", exitError{command: command[0], code: result.ExitCode}
	}

	return string(result.Output), nil
}
