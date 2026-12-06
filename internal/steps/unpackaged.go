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

	"github.com/OrbintSoft/emergup/internal/config"
	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/ui"
)

// moduleFile matches the file of a kernel module, compressed or not: its
// name before ".ko", and the compression suffix after it.
var moduleFile = regexp.MustCompile(`^(.+)\.ko(\.(gz|xz|zst))?$`)

// modulesOrder lists, in the directory of a release's modules, the
// kernel's own, by their paths there, without a compression suffix.
const modulesOrder = "modules.order"

// The program of DKMS, which rebuilds the modules registered with it for
// a kernel, and the installer of NVIDIA's driver, which a hint names.
const (
	dkmsProgram            = "dkms"
	nvidiaInstallerProgram = "nvidia-installer"
)

// externalModules are the running kernel's modules that are not its own:
// the packages that have modules for it, by category and name, and the
// files of the modules that no package installed; note, when not empty,
// says why the latter are not known.
type externalModules struct {
	packages   []string
	unpackaged []string
	note       string
}

// none reports whether the running kernel has no external module.
func (m externalModules) none() bool { return len(m.packages) == 0 && len(m.unpackaged) == 0 }

// findExternalModules returns the external modules of the kernel of
// release: the module files under its directory that its modules.order
// does not list are asked about together with the directory, in one
// query, so that the packages that own any of them are found with those
// that own the directory.
func findExternalModules(ctx context.Context, env pipeline.Env, release string) (externalModules, error) {
	dir := path.Join(modulesDir, release)

	candidates, note, err := notTheKernels(env.Root, dir)
	if err != nil {
		return externalModules{}, err
	}

	owners, err := ownersOf(ctx, env, "the packages with modules for "+release,
		slices.Concat([]string{dir}, candidates)...)
	if err != nil {
		return externalModules{}, err
	}

	packages := make([]string, 0, len(owners))

	var owned []string

	for _, each := range owners {
		name, _ := splitPackage(each.pkg)
		packages = append(packages, name)
		owned = append(owned, each.files...)
	}

	slices.Sort(packages)

	var unpackaged []string

	for _, file := range candidates {
		if !slices.Contains(owned, file) {
			unpackaged = append(unpackaged, file)
		}
	}

	return externalModules{packages: slices.Compact(packages), unpackaged: unpackaged, note: note}, nil
}

// notTheKernels returns the module files under dir, the directory of a
// release's modules, that its modulesOrder does not list, in order, read
// as the invoking user. Without modulesOrder, it returns none, and a note
// that says why, when there are module files.
func notTheKernels(root fs.FS, dir string) ([]string, string, error) {
	files, err := moduleFiles(root, dir)
	if err != nil || len(files) == 0 {
		return nil, "", err
	}

	listed, err := fs.ReadFile(root, relative(path.Join(dir, modulesOrder)))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, "the running kernel's modules have no " + modulesOrder + " in " + dir +
			": emergup cannot tell those that no package installed from the kernel's own, and checks none of them", nil
	}

	if err != nil {
		return nil, "", fmt.Errorf("could not read the list of the running kernel's own modules: %w", err)
	}

	own := map[string]bool{}

	scanner := bufio.NewScanner(bytes.NewReader(listed))
	for scanner.Scan() {
		own[strings.TrimSpace(scanner.Text())] = true
	}

	var others []string

	for _, file := range files {
		if !own[moduleFile.ReplaceAllString(strings.TrimPrefix(file, dir+"/"), "$1.ko")] {
			others = append(others, file)
		}
	}

	return others, "", nil
}

// moduleFiles returns the module files under dir, as moduleFile matches
// them, in order; none when dir is not there. Symbolic links, such as
// the build directory's, are not followed.
func moduleFiles(root fs.FS, dir string) ([]string, error) {
	var files []string

	err := fs.WalkDir(root, relative(dir), func(name string, entry fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case entry.Type().IsRegular() && moduleFile.MatchString(entry.Name()):
			files = append(files, "/"+name)
		}

		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}

	if err != nil {
		return nil, fmt.Errorf("could not list the modules in %s: %w", dir, err)
	}

	return files, nil
}

// moduleName returns the name of the module of file, without its
// directory, ".ko" and the compression suffix.
func moduleName(file string) string {
	return moduleFile.ReplaceAllString(path.Base(file), "$1")
}

// moduleNames returns the names of the modules of files, each once, in
// order.
func moduleNames(files []string) []string {
	names := make([]string, 0, len(files))
	for _, file := range files {
		names = append(names, moduleName(file))
	}

	slices.Sort(names)

	return slices.Compact(names)
}

// unpackagedRebuild is what rebuilds the modules that no package
// installed.
type unpackagedRebuild int

// The ways to rebuild them.
const (
	// rebuildNone: nothing rebuilds them.
	rebuildNone unpackagedRebuild = iota
	// rebuildConfigured: the step's unpackaged-rebuild-command.
	rebuildConfigured
	// rebuildDKMS: DKMS, installed, with no command configured.
	rebuildDKMS
)

// dkmsCommand rebuilds with DKMS the modules registered with it for the
// kernel whose release takes the place of config.PlaceholderRelease.
//
//nolint:gochecknoglobals // A fixed command line, copied before use.
var dkmsCommand = []string{dkmsProgram, "autoinstall", "-k", config.PlaceholderRelease}

// unpackagedCommand returns the command that rebuilds the modules that no
// package installed, config.PlaceholderRelease standing for the release,
// and what it is: the configured one, otherwise DKMS's, when DKMS is
// installed, otherwise none.
func (s modulesStep) unpackagedCommand(env pipeline.Env) ([]string, unpackagedRebuild) {
	switch {
	case len(s.config.UnpackagedRebuildCommand) > 0:
		return s.config.UnpackagedRebuildCommand, rebuildConfigured
	case rootProgramInstalled(env, dkmsProgram):
		return dkmsCommand, rebuildDKMS
	}

	return nil, rebuildNone
}

// rebuildUnpackaged rebuilds for the kernel of release the modules of
// files, which no package installed, with the command that
// unpackagedCommand returns, then checks that the new kernel has a module
// of the same name for each; it fails naming those it has none of, and
// says how to rebuild them.
func (s modulesStep) rebuildUnpackaged(ctx context.Context, env pipeline.Env, files []string, release string,
) pipeline.Outcome {
	names := moduleNames(files)
	command, how := s.unpackagedCommand(env)

	if how == rebuildDKMS {
		env.Printer.Info("DKMS is installed: " + dkmsProgram + " rebuilds for " + release +
			" the modules that no package installed: " + strings.Join(names, ", "))
	}

	if command != nil {
		args := make([]string, 0, len(command))
		for _, arg := range command {
			args = append(args, withRelease(arg, release))
		}

		outcome := runCommand(ctx, env, runner.Command{
			Args: args, Mode: runner.Stream, Root: true, Env: nil, Watch: nil, Into: nil, Stdin: nil, Dir: "",
		}, path.Base(args[0]))
		if outcome.Status != pipeline.Succeeded {
			return outcome
		}
	}

	missing, err := missingModules(env.Root, files, release)
	if err != nil {
		return pipeline.Fail(err.Error())
	}

	if len(missing) == 0 {
		env.Printer.Info("the modules that no package installed are built for " + release + ": " +
			strings.Join(names, ", "))

		return pipeline.Success()
	}

	s.sayMissing(env, missing, release, how)

	return pipeline.Fail(release + " has no module for " + strings.Join(moduleNames(missing), ", ") +
		", which no package installed")
}

// missingModules returns, of files, the modules of the running kernel
// that the kernel of release has no module of the same name for, as
// moduleName names them, wherever they are under its modules.
func missingModules(root fs.FS, files []string, release string) ([]string, error) {
	built, err := moduleFiles(root, path.Join(modulesDir, release))
	if err != nil {
		return nil, err
	}

	names := moduleNames(built)

	var missing []string

	for _, file := range files {
		if !slices.Contains(names, moduleName(file)) {
			missing = append(missing, file)
		}
	}

	return missing, nil
}

// sayMissing says which of the modules that no package installed, the
// files of missing, the kernel of release has none of, and how to rebuild
// them, as how they were rebuilt says.
func (s modulesStep) sayMissing(env pipeline.Env, missing []string, release string, how unpackagedRebuild) {
	env.Printer.Info("the modules that no package installed have none of the same name for " + release + ":")

	for _, file := range missing {
		env.Printer.Row(ui.KindPlain, file)
	}

	env.Printer.Info("rebuild them for " + release + " with what installed them, then run the step again, " +
		"or go on without them")

	switch how {
	case rebuildNone:
		env.Printer.Info(unpackagedSetting + ", in [kernel.steps.modules], rebuilds them in this step")
	case rebuildConfigured:
		env.Printer.Info(unpackagedSetting + ", " + runner.CommandLine(s.config.UnpackagedRebuildCommand) +
			", ran without rebuilding them")
	case rebuildDKMS:
		env.Printer.Info(dkmsProgram + " autoinstall did not rebuild them: " + unpackagedSetting +
			", in [kernel.steps.modules], runs instead of it")
	}

	if slices.ContainsFunc(moduleNames(missing), isNvidiaModule) && rootProgramInstalled(env, nvidiaInstallerProgram) {
		env.Printer.Info("NVIDIA's driver: the installer of its version, NVIDIA-Linux-<arch>-<version>.run, " +
			"rebuilds them with --kernel-modules-only --kernel-name=" + release)
	}
}

// sayNothingRebuilds says, at the start of the run, the running kernel's
// modules that no package installed, when the step is on and nothing would
// rebuild them for the new kernel: no command, and DKMS not installed. It
// asks Portage only when the running kernel has modules that are not its
// own, and the step then takes what it found.
func (s modulesStep) sayNothingRebuilds(ctx context.Context, env pipeline.Env) error {
	if !s.config.Enabled {
		return nil
	}

	if _, how := s.unpackagedCommand(env); how != rebuildNone {
		return nil
	}

	candidates, _, err := notTheKernels(env.Root, path.Join(modulesDir, s.upgrade.running.release))
	if err != nil || len(candidates) == 0 {
		return err
	}

	found, err := s.upgrade.externalModules(ctx, env)
	if err != nil {
		return err
	}

	if len(found.unpackaged) > 0 {
		env.Printer.Info("the running kernel has modules that no package installed, " +
			strings.Join(moduleNames(found.unpackaged), ", ") + ", and nothing would rebuild them for the new " +
			"kernel: set " + unpackagedSetting + ", in [kernel.steps.modules], or the modules step fails without them")
	}

	return nil
}

// unpackagedSetting is the setting of the modules step that rebuilds the
// modules that no package installed.
const unpackagedSetting = "unpackaged-rebuild-command"

// isNvidiaModule reports whether name is that of a module of NVIDIA's
// driver: nvidia, or nvidia- followed by the part it drives.
func isNvidiaModule(name string) bool {
	return name == "nvidia" || strings.HasPrefix(name, "nvidia-")
}
