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

	"github.com/OrbintSoft/emergup/internal/config"
	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/runner"
)

// grepProgram searches the bootloader's files for the new kernel.
const grepProgram = "grep"

// ErrBootloaderNotSetUp is the error of `emergup kernel`, and of its
// revert, when its bootloader step, turned on, cannot run on the system:
// its command is not installed, or none of its check files is there.
var ErrBootloaderNotSetUp = errors.New("set up [kernel.steps.bootloader] for the system's bootloader, " +
	"or turn the step off")

// bootloaderStep updates the bootloader's configuration for the kernel
// installed, its command run as root, when one is configured; then it
// compares GRUB's menu with the one install saved, and asks when entries
// that are not a kernel's changed; then one of the check files, or of the
// files under a check directory, must name the new release, as
// filesNaming finds it, and, when the new kernel has one, its initramfs,
// and one must name the running release, so that the old kernel stays
// bootable. The files are searched as root, since grub.cfg can hold GRUB's
// password hash and an EFI system partition may be root's alone: only
// their names, and the titles of GRUB's entries, are shown and logged.
type bootloaderStep struct {
	config  config.KernelBootloader
	upgrade *kernelUpgrade
	// compares says that install saves the bootloader's files, with which
	// the step compares GRUB's menu.
	compares bool
}

// Name implements pipeline.Step.
func (bootloaderStep) Name() string { return bootloaderName }

// bootloaderName names the bootloader step, of the upgrade and of the
// revert.
const bootloaderName = "bootloader"

// Title implements pipeline.Step.
func (s bootloaderStep) Title() string {
	if len(s.config.Command) > 0 {
		return "update the bootloader's configuration"
	}

	return "check the bootloader's configuration"
}

// Enabled implements pipeline.Step.
func (s bootloaderStep) Enabled() bool { return s.config.Enabled }

// Pretend implements pipeline.Step. It runs nothing.
func (s bootloaderStep) Pretend(context.Context, pipeline.Env) ([]string, error) {
	var lines []string

	if len(s.config.Command) > 0 {
		lines = append(lines, "would run, as root: "+runner.CommandLine(s.config.Command))
	}

	if s.compares {
		lines = append(lines, "would compare, as root, the titles of the entries of GRUB's menu with those of the "+
			"copy install saves, and ask when entries that are not a kernel's changed")
	}

	lines = append(lines, "would check, as root, that one of "+strings.Join(s.config.CheckFiles, ", ")+
		" names the new kernel's release, and its initramfs when it has one, and the running kernel's release")

	for index := 1; index < len(lines); index++ {
		lines[index] = "then " + lines[index]
	}

	return lines, nil
}

// Run implements pipeline.Step.
func (s bootloaderStep) Run(ctx context.Context, env pipeline.Env) pipeline.Outcome {
	tree := s.upgrade.tree
	if tree.name == "" {
		return pipeline.Fail(errNoTree.Error())
	}

	release, err := builtRelease(env.Root, tree)
	if err != nil {
		return pipeline.Fail(err.Error())
	}

	for {
		if outcome := runBootloaderCommand(ctx, env, s.config.Command); outcome.Status != pipeline.Succeeded {
			return outcome
		}

		files, outcome := presentCheckFiles(env.Root, s.config.CheckFiles)
		if outcome.Status != pipeline.Succeeded {
			return outcome
		}

		again, outcome := s.compareMenu(ctx, env, files, release)
		if outcome.Status != pipeline.Succeeded {
			return outcome
		}

		if !again {
			return s.check(ctx, env, release, files)
		}
	}
}

// runBootloaderCommand runs command, which updates the bootloader's
// configuration, as root, when there is one.
func runBootloaderCommand(ctx context.Context, env pipeline.Env, command []string) pipeline.Outcome {
	if len(command) == 0 {
		return pipeline.Success()
	}

	return runCommand(ctx, env, runner.Command{
		Args: command, Mode: runner.Stream, Root: true, Env: nil, Watch: nil, Into: nil, Stdin: nil, Dir: "",
	}, path.Base(command[0]))
}

// presentCheckFiles returns the check files that are there, as
// presentFiles sees them, or a failure when none is.
func presentCheckFiles(root fs.FS, checkFiles []string) ([]string, pipeline.Outcome) {
	files, _ := presentFiles(root, checkFiles)
	if len(files) == 0 {
		return nil, pipeline.Fail("none of the check files is there: " + strings.Join(checkFiles, ", "))
	}

	return files, pipeline.Success()
}

// check checks that one of files, the check files that are there, names
// the new kernel, of release, and, when it has one, its initramfs, in the
// same file; and that one names the running kernel.
func (s bootloaderStep) check(ctx context.Context, env pipeline.Env, release string, files []string,
) pipeline.Outcome {
	naming, err := filesNaming(ctx, env.Runner, release, files)
	if err != nil {
		return pipeline.Fail(err.Error())
	}

	if len(naming) == 0 {
		return pipeline.Fail(fmt.Sprintf("no check file names the new kernel, %s: %s",
			release, strings.Join(files, ", ")))
	}

	kernel := "the new kernel, " + release

	if s.upgrade.initramfs != "" {
		image := path.Base(s.upgrade.initramfs)

		both, err := filesHolding(ctx, env.Runner, image, naming)
		if err != nil {
			return pipeline.Fail(err.Error())
		}

		if len(both) == 0 {
			return pipeline.Fail(fmt.Sprintf("the check files that name %s, do not name its initramfs, %s: %s",
				kernel, image, strings.Join(naming, ", ")))
		}

		naming = both
		kernel += ", and its initramfs, " + image
	}

	running := s.upgrade.running.release

	namingRunning, err := filesNaming(ctx, env.Runner, running, files)
	if err != nil {
		return pipeline.Fail(err.Error())
	}

	if len(namingRunning) == 0 {
		return pipeline.Fail("no check file names the running kernel, " + running + ": " + strings.Join(files, ", "))
	}

	env.Printer.Info("the bootloader's configuration names " + kernel + ": " + strings.Join(naming, ", "))
	env.Printer.Info("the bootloader's configuration names the running kernel too, " + running + ": " +
		strings.Join(namingRunning, ", "))

	s.upgrade.bootloaderUpdated = true

	return pipeline.Success()
}

// checkBootloader checks, as the invoking user, that the bootloader step
// can run, when it is turned on: its program installed, and one of its
// check files there. It fails with ErrBootloaderNotSetUp.
func checkBootloader(env pipeline.Env, bootloader config.KernelBootloader) error {
	switch {
	case !bootloader.Enabled:
		return nil
	case len(bootloader.Command) > 0 && !rootProgramInstalled(env, bootloader.Command[0]):
		return fmt.Errorf("the bootloader's command, %s, is not installed: %w", bootloader.Command[0],
			ErrBootloaderNotSetUp)
	case len(bootloader.CheckFiles) == 0:
		return fmt.Errorf("the bootloader's check-files lists no file: %w", ErrBootloaderNotSetUp)
	case !anyPresent(env.Root, bootloader.CheckFiles):
		return fmt.Errorf("none of the bootloader's check files is there, %s: %w",
			strings.Join(bootloader.CheckFiles, ", "), ErrBootloaderNotSetUp)
	}

	return nil
}

// rootProgramInstalled reports whether program, which runs as root, is
// installed: on the invoking user's PATH or, by its name alone, in a
// directory of the programs root runs, which their PATH may not have.
func rootProgramInstalled(env pipeline.Env, program string) bool {
	_, installed := programPath(env, program)

	return installed
}

// programPath returns how the invoking user runs program, and whether it
// is installed: by program itself, when it is on their PATH; otherwise, by
// its name alone, by its path in a directory of the programs root runs,
// which their PATH may not have, such as lsmod's.
func programPath(env pipeline.Env, program string) (string, bool) {
	if _, err := env.LookPath(program); err == nil {
		return program, true
	}

	if path.Base(program) != program {
		return "", false
	}

	for _, dir := range []string{"/usr/sbin", "/sbin", "/usr/local/sbin"} {
		file := path.Join(dir, program)

		info, err := fs.Stat(env.Root, relative(file))
		if err == nil && info.Mode().IsRegular() && info.Mode().Perm()&executable != 0 {
			return file, true
		}
	}

	return "", false
}

// executable are the permission bits that let someone run a file.
const executable = 0o111

// presentFiles returns, of files, those that are there, as the invoking
// user sees them, and those that are not. A file the user is refused
// counts as there: root, who looks at the files, may see it.
func presentFiles(root fs.FS, files []string) ([]string, []string) {
	var present, missing []string

	for _, file := range files {
		if _, err := fs.Stat(root, relative(file)); errors.Is(err, fs.ErrNotExist) {
			missing = append(missing, file)
		} else {
			present = append(present, file)
		}
	}

	return present, missing
}

// anyPresent reports whether one of files is there, as presentFiles sees
// them.
func anyPresent(root fs.FS, files []string) bool {
	present, _ := presentFiles(root, files)

	return len(present) > 0
}

// filesHolding returns the files, of files and of the files under those
// that are directories, that hold text, searched as root, as filesMatching
// does.
func filesHolding(ctx context.Context, run runner.Runner, text string, files []string) ([]string, error) {
	return filesMatching(ctx, run, files, "--fixed-strings", "--regexp="+text)
}

// filesNaming returns the files, of files and of the files under those
// that are directories, that name the kernel release, searched as root,
// as filesMatching does: a file names it when it holds it with neither a
// letter, a digit nor a dot before it, nor a letter, a digit, '-', '_' or
// '+' after it, so that vmlinuz-<release> and initramfs-<release>.img name
// it, and a longer release, such as <release>-r1, does not.
func filesNaming(ctx context.Context, run runner.Runner, release string, files []string) ([]string, error) {
	return filesMatching(ctx, run, files, "--extended-regexp", "--regexp="+releasePattern(release))
}

// releasePattern returns the extended regular expression of grep that
// matches release alone, as filesNaming takes it.
func releasePattern(release string) string {
	return "(^|[^[:alnum:].])" + quoteExtended(release) + "($|[^[:alnum:]_+-])"
}

// quoteExtended returns the extended regular expression that matches text:
// text, with a backslash before each character special in one.
func quoteExtended(text string) string {
	var quoted strings.Builder

	for _, char := range text {
		if strings.ContainsRune(`.[\()*+?{|^$`, char) {
			quoted.WriteByte('\\')
		}

		quoted.WriteRune(char)
	}

	return quoted.String()
}

// filesMatching returns the files, of files and of the files under those
// that are directories, in which grep finds what the options match say,
// searched as root; only their names reach the terminal and the log. What
// grep could not read, it says on its standard error; what it found in
// the others still counts.
func filesMatching(ctx context.Context, run runner.Runner, files []string, match ...string) ([]string, error) {
	result, err := run.Run(ctx, runner.Command{
		Args: slices.Concat([]string{grepProgram, recursiveOption, "--files-with-matches"}, match, []string{"--"},
			files),
		Mode: runner.Capture, Root: true, Env: nil, Watch: nil, Into: nil, Stdin: nil, Dir: "",
	})
	if err != nil {
		return nil, err //nolint:wrapcheck // the runner's own error
	}

	found := strings.FieldsFunc(string(result.Output), func(char rune) bool { return char == '\n' })
	if result.ExitCode != 0 && result.ExitCode != grepNoMatch && len(found) == 0 {
		return nil, exitError{command: grepProgram, code: result.ExitCode}
	}

	return found, nil
}

// grepNoMatch is the status with which grep says that it found nothing.
const grepNoMatch = 1
