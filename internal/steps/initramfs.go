// SPDX-License-Identifier: GPL-3.0-or-later

package steps

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strconv"
	"strings"

	"github.com/OrbintSoft/emergup/internal/config"
	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/runner"
)

// initramfsStep checks the initramfs of the kernel installed, once its
// command, when one is configured, has made it as root: when the running
// kernel has an initramfs, or the command made one, the new kernel's must
// be there and not be empty.
type initramfsStep struct {
	config  config.KernelInitramfs
	upgrade *kernelUpgrade
}

// Name implements pipeline.Step.
func (initramfsStep) Name() string { return "initramfs" }

// Title implements pipeline.Step.
func (s initramfsStep) Title() string {
	if len(s.config.Command) > 0 {
		return "make the new kernel's initramfs"
	}

	return "check the new kernel's initramfs"
}

// Enabled implements pipeline.Step.
func (s initramfsStep) Enabled() bool { return s.config.Enabled }

// Pretend implements pipeline.Step. It looks for the running kernel's
// initramfs as the invoking user, and runs nothing.
func (s initramfsStep) Pretend(_ context.Context, env pipeline.Env) ([]string, error) {
	check := "would check that the new kernel's initramfs, " + s.config.Image + ", is there and not empty"

	if len(s.config.Command) > 0 {
		return []string{
			"would run, as root, with the new kernel's release in place of " + config.PlaceholderRelease + ": " +
				runner.CommandLine(s.config.Command),
			"then " + check,
		}, nil
	}

	running := s.image(s.upgrade.running.release)

	_, found, err := imageSizeAsUser(env.Root, running)

	switch {
	case errors.Is(err, fs.ErrPermission):
		return []string{
			"only root can see whether the running kernel has an initramfs, " + running + ": if it has, " + check,
		}, nil
	case err != nil:
		return nil, fmt.Errorf("%s: %w", runningImageUnknown(running), err)
	case found:
		return []string{check + ", as the running kernel has one, " + running}, nil
	}

	return []string{"the running kernel has no initramfs, " + running + ": the new kernel would need none"}, nil
}

// Run implements pipeline.Step.
func (s initramfsStep) Run(ctx context.Context, env pipeline.Env) pipeline.Outcome {
	tree := s.upgrade.tree
	if tree.name == "" {
		return pipeline.Fail(errNoTree.Error())
	}

	release, err := builtRelease(env.Root, tree)
	if err != nil {
		return pipeline.Fail(err.Error())
	}

	if len(s.config.Command) > 0 {
		outcome := s.makeImage(ctx, env, release)
		if outcome.Status != pipeline.Succeeded {
			return outcome
		}
	} else {
		running := s.image(s.upgrade.running.release)

		_, found, err := imageSize(ctx, env, running)
		if err != nil {
			return pipeline.Fail(fmt.Sprintf("%s: %v", runningImageUnknown(running), err))
		}

		if !found {
			env.Printer.Info(fmt.Sprintf("the running kernel, %s, has no initramfs, %s: the new kernel needs none",
				s.upgrade.running.release, running))

			return pipeline.Success()
		}
	}

	image := s.image(release)

	size, found, err := imageSize(ctx, env, image)

	switch {
	case err != nil:
		return pipeline.Fail(fmt.Sprintf("could not tell whether the new kernel has its initramfs, %s: %v", image, err))
	case !found:
		return pipeline.Fail("the new kernel has no initramfs, " + image)
	case size == 0:
		return pipeline.Fail("the new kernel's initramfs, " + image + ", is empty")
	}

	s.upgrade.initramfs = image
	env.Printer.Info("the new kernel's initramfs is " + image)

	return pipeline.Success()
}

// makeImage runs the command that makes the initramfs of the kernel of
// release, as root, with release in place of config.PlaceholderRelease.
func (s initramfsStep) makeImage(ctx context.Context, env pipeline.Env, release string) pipeline.Outcome {
	command := make([]string, 0, len(s.config.Command))
	for _, arg := range s.config.Command {
		command = append(command, withRelease(arg, release))
	}

	return runCommand(ctx, env, runner.Command{
		Args: command, Mode: runner.Stream, Root: true, Env: nil, Watch: nil, Into: nil, Stdin: nil, Dir: "",
	}, path.Base(command[0]))
}

// image returns the initramfs of the kernel of release.
func (s initramfsStep) image(release string) string {
	return withRelease(s.config.Image, release)
}

// withRelease returns text with release in place of
// config.PlaceholderRelease.
func withRelease(text, release string) string {
	return strings.ReplaceAll(text, config.PlaceholderRelease, release)
}

// runningImageUnknown says that whether the running kernel has its
// initramfs, image, could not be told.
func runningImageUnknown(image string) string {
	return "could not tell whether the running kernel has an initramfs, " + image
}

// imageSize returns the size of the initramfs image, and whether it is
// there as a file. It looks as the invoking user, who can look into the
// /boot of most systems, and as root when they are refused: an EFI system
// partition can be mounted for root alone, as the handbook mounts it.
func imageSize(ctx context.Context, env pipeline.Env, image string) (int64, bool, error) {
	size, found, err := imageSizeAsUser(env.Root, image)
	if errors.Is(err, fs.ErrPermission) {
		return imageSizeAsRoot(ctx, env.Runner, image)
	}

	return size, found, err
}

// imageSizeAsUser returns the size of the initramfs image, and whether it
// is there as a file, as the invoking user sees it in root.
func imageSizeAsUser(root fs.FS, image string) (int64, bool, error) {
	info, err := fs.Stat(root, relative(image))

	switch {
	case errors.Is(err, fs.ErrNotExist):
		return 0, false, nil
	case err != nil:
		return 0, false, err //nolint:wrapcheck // the file system's own error names the file
	case !info.Mode().IsRegular():
		return 0, false, nil
	}

	return info.Size(), true, nil
}

// imageSizeAsRoot returns the size of the initramfs image, and whether it
// is there as a file, as root sees it. find prints nothing, and succeeds,
// when there is no such file: a link is followed, so that what it names
// is what is looked at, as fs.Stat does.
func imageSizeAsRoot(ctx context.Context, run runner.Runner, image string) (int64, bool, error) {
	result, err := run.Run(ctx, runner.Command{
		Args: []string{
			findProgram, "-L", path.Dir(image), maxDepthOption, "1", nameOption, literalPattern(path.Base(image)),
			"-type", "f", printfOption, `%s\n`,
		},
		Mode: runner.Capture, Root: true, Env: nil, Watch: nil, Into: nil, Stdin: nil, Dir: "",
	})

	switch {
	case err != nil:
		return 0, false, err //nolint:wrapcheck // the runner's own error
	case result.ExitCode != 0:
		return 0, false, exitError{command: findProgram, code: result.ExitCode}
	}

	printed := strings.TrimSpace(string(result.Output))
	if printed == "" {
		return 0, false, nil
	}

	size, err := strconv.ParseInt(printed, 10, 64)
	if err != nil {
		return 0, false, fmt.Errorf("find printed %q, not a size", printed) //nolint:err113 // said once
	}

	return size, true, nil
}

// literalPattern returns the pattern of find's -name that matches name
// alone, its wildcards escaped.
func literalPattern(name string) string {
	return strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`).Replace(name)
}
