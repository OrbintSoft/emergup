// SPDX-License-Identifier: GPL-3.0-or-later

package steps

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/OrbintSoft/emergup/internal/config"
	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/runner"
)

// ErrInitramfsNotSetUp is the error of `emergup kernel` when the new
// kernel needs an initramfs and nothing would make it: no command is
// configured, dracut is not installed, nor installkernel with a USE flag
// that makes one.
var ErrInitramfsNotSetUp = errors.New("install dracut, turn on the USE flag dracut or ugrd of " +
	"sys-kernel/installkernel, or set the command of [kernel.steps.initramfs]")

// dracutProgram makes the initramfs when no command is configured and the
// install has made none.
const dracutProgram = "dracut"

// installkernelPackage is the package of the installkernel that `make
// install` runs, which makes the initramfs with one of
// imageMakingFlags.
const installkernelPackage = "sys-kernel/installkernel"

// imageMakingFlags are the USE flags of installkernel with which it makes
// the initramfs.
//
//nolint:gochecknoglobals // A constant list.
var imageMakingFlags = []string{"dracut", "ugrd"}

// initramfsStep makes and checks the initramfs of the kernel installed.
// Its command, when one is configured, makes it as root every time;
// otherwise, when the running kernel has an initramfs and the install has
// made none for the new kernel, dracut makes it as root. Then, when the
// command ran or the running kernel has one, the new kernel's must be
// there and not be empty.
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

	return "check the new kernel's initramfs, or make it with " + dracutProgram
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
	dracut := "would make it, as root, with the new kernel's release in place of " + config.PlaceholderRelease + ": " +
		runner.CommandLine(s.dracutCommand())

	_, found, err := imageSizeAsUser(env.Root, running)

	switch {
	case errors.Is(err, fs.ErrPermission):
		return []string{
			"only root can see whether the running kernel has an initramfs, " + running + ": if it has, " +
				"and the install has not made the new kernel's, " + dracut,
			"then, if it has, " + check,
		}, nil
	case err != nil:
		return nil, fmt.Errorf("%s: %w", runningImageUnknown(running), err)
	case found:
		return []string{
			"the running kernel has an initramfs, " + running + ": when the install has not made the new kernel's, " +
				dracut,
			"then " + check,
		}, nil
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

	image := s.image(release)

	if len(s.config.Command) > 0 {
		if outcome := s.makeImage(ctx, env, s.config.Command, release); outcome.Status != pipeline.Succeeded {
			return outcome
		}
	} else if outcome, ended := s.withoutCommand(ctx, env, release, image); ended {
		return outcome
	}

	size, found, err := imageSize(ctx, env, image)

	return s.checked(env, image, size, found, err)
}

// withoutCommand sees to the new kernel's initramfs, image, when no
// command makes it: whether the new kernel needs one, and whether the
// install has made it, as dracut does otherwise. It returns how the step
// ends, when that is told before the image is looked at again, and
// whether it is.
func (s initramfsStep) withoutCommand(ctx context.Context, env pipeline.Env, release, image string) (
	pipeline.Outcome, bool,
) {
	if needed, outcome := s.needed(ctx, env); !needed {
		return outcome, true
	}

	size, found, err := imageSize(ctx, env, image)
	if err != nil || found {
		return s.checked(env, image, size, found, err), true
	}

	if outcome := s.makeMissing(ctx, env, release, image); outcome.Status != pipeline.Succeeded {
		return outcome, true
	}

	return pipeline.Success(), false
}

// needed reports whether the new kernel needs an initramfs, as the running
// kernel has one; when it does not, or that cannot be told, it returns how
// the step ends.
func (s initramfsStep) needed(ctx context.Context, env pipeline.Env) (bool, pipeline.Outcome) {
	running := s.image(s.upgrade.running.release)

	_, found, err := imageSize(ctx, env, running)
	if err != nil {
		return false, pipeline.Fail(fmt.Sprintf("%s: %v", runningImageUnknown(running), err))
	}

	if !found {
		env.Printer.Info(fmt.Sprintf("the running kernel, %s, has no initramfs, %s: the new kernel needs none",
			s.upgrade.running.release, running))

		return false, pipeline.Success()
	}

	return true, pipeline.Success()
}

// makeMissing makes with dracut the initramfs image of the kernel of
// release, which the install has not made.
func (s initramfsStep) makeMissing(ctx context.Context, env pipeline.Env, release, image string) pipeline.Outcome {
	if !rootProgramInstalled(env, dracutProgram) {
		return pipeline.Fail("the new kernel has no initramfs, " + image + ", and " + dracutProgram +
			", which would make it, is not installed")
	}

	env.Printer.Info("the install has not made the new kernel's initramfs, " + image + ": " + dracutProgram +
		" makes it")

	return s.makeImage(ctx, env, s.dracutCommand(), release)
}

// dracutCommand returns the command with which dracut makes the image of
// a kernel, config.PlaceholderRelease standing for its release: the image
// is named, since dracut otherwise writes it where its configuration, or
// the distribution's, says.
func (s initramfsStep) dracutCommand() []string {
	return []string{dracutProgram, "--force", "--kver", config.PlaceholderRelease, s.config.Image}
}

// checked ends the step on the new kernel's initramfs, image, as imageSize
// found it: its size, whether it is there, and why that could not be
// told.
func (s initramfsStep) checked(env pipeline.Env, image string, size int64, found bool, err error) pipeline.Outcome {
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

// makeImage runs args, the command that makes the initramfs of the kernel
// of release, as root, with release in place of config.PlaceholderRelease.
func (initramfsStep) makeImage(ctx context.Context, env pipeline.Env, args []string, release string) pipeline.Outcome {
	command := make([]string, 0, len(args))
	for _, arg := range args {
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

// checkInitramfs checks, as the invoking user, that something would make
// the new kernel's initramfs when it needs one, as the running kernel of
// release has one, and the step is turned on: its command, dracut, or
// installkernel with one of imageMakingFlags. A running kernel's image
// that only root can see counts as there. It fails with
// ErrInitramfsNotSetUp. The package database, which takes longest, is
// asked last.
func checkInitramfs(ctx context.Context, env pipeline.Env, initramfs config.KernelInitramfs, release string) error {
	if !initramfs.Enabled || len(initramfs.Command) > 0 || rootProgramInstalled(env, dracutProgram) {
		return nil
	}

	running := withRelease(initramfs.Image, release)
	needs := "needs, as the running kernel has one, " + running

	_, found, err := imageSizeAsUser(env.Root, running)

	switch {
	case errors.Is(err, fs.ErrPermission):
		needs = "may need, as only root can see whether the running kernel has one, " + running
	case err != nil:
		return fmt.Errorf("%s: %w", runningImageUnknown(running), err)
	case !found:
		return nil
	}

	makes, err := installkernelMakesImages(ctx, env)
	if err != nil {
		return fmt.Errorf("could not tell whether installkernel makes the initramfs: %w", err)
	}

	if makes {
		return nil
	}

	return fmt.Errorf("nothing would make the new kernel's initramfs, which it %s: neither %s nor %s with USE %s "+
		"is installed: %w", needs, dracutProgram, installkernelPackage, strings.Join(imageMakingFlags, " or "),
		ErrInitramfsNotSetUp)
}

// installkernelMakesImages reports whether installkernel is installed
// with one of imageMakingFlags, as the package database says.
func installkernelMakesImages(ctx context.Context, env pipeline.Env) (bool, error) {
	database, err := packageDatabase(ctx, env.Runner)
	if err != nil {
		return false, err
	}

	category := path.Dir(installkernelPackage)
	dir := path.Join(strings.TrimPrefix(path.Clean(database), "/"), category)

	entries, err := fs.ReadDir(env.Root, dir)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}

	if err != nil {
		return false, fmt.Errorf("could not read the installed packages: %w", err)
	}

	for _, entry := range entries {
		if packageName(path.Join(category, entry.Name())) != installkernelPackage {
			continue
		}

		use, err := fs.ReadFile(env.Root, path.Join(dir, entry.Name(), "USE"))
		if err != nil {
			return false, fmt.Errorf("could not read the USE flags of %s: %w", path.Join(category, entry.Name()), err)
		}

		if slices.ContainsFunc(strings.Fields(string(use)), func(flag string) bool {
			return slices.Contains(imageMakingFlags, flag)
		}) {
			return true, nil
		}
	}

	return false, nil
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
