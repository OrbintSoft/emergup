// SPDX-License-Identifier: GPL-3.0-or-later

package steps

import (
	"context"
	"slices"
	"strings"

	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/runner"
)

// The texts that compare GRUB's menu with the one before the removal.
const (
	sinceRemoval  = "once the kernels not kept were removed"
	beforeRemoval = "before the kernels not kept were removed"
)

// updateBootloader updates the bootloader's configuration once clean has
// removed the kernels of removed, by release, or a removal failed, which
// may have removed some of their files, when the bootloader step updated
// it for the new kernel in the run: it runs the bootloader's command
// again, as root, says how GRUB's menu changed, and checks that the check
// files name each of kept, by release, and none of removed. What goes
// wrong is said, and kept for the end of the run, and the step goes on:
// its failure would ask whether to put back the menu of before the
// install.
func (s cleanStep) updateBootloader(ctx context.Context, env pipeline.Env, kept, removed []string, failed bool) {
	s.upgrade.removed = removed

	switch {
	case len(removed) == 0 && !failed, !s.bootloader.Enabled:
		return
	case !s.upgrade.bootloaderUpdated:
		s.leaveBootloader(env, bootloaderName+" did not update it for the new kernel")

		return
	}

	files, outcome := presentCheckFiles(env.Root, s.bootloader.CheckFiles)
	if outcome.Status != pipeline.Succeeded {
		s.leaveBootloader(env, outcome.Reason)

		return
	}

	before, err := readGrubMenu(ctx, env.Runner, files)
	if err != nil {
		env.Printer.Notice("could not read the entries of GRUB's menu, which are not compared: " + err.Error())
	}

	if outcome := runBootloaderCommand(ctx, env, s.bootloader.Command); outcome.Status != pipeline.Succeeded {
		s.leaveBootloader(env, outcome.Reason)

		return
	}

	if err == nil {
		s.sayMenu(ctx, env, files, before)
	}

	if problem := checkKernels(ctx, env, files, kept, removed); problem != "" {
		s.leaveBootloader(env, problem)
	}
}

// sayMenu says how GRUB's menu in files changed from before, once the
// kernels not kept were removed, when either has entries. The entries of
// the kernels removed are told by the kernels that before boots.
func (cleanStep) sayMenu(ctx context.Context, env pipeline.Env, files []string, before grubMenu) {
	after, err := readGrubMenu(ctx, env.Runner, files)
	if err != nil {
		env.Printer.Notice("could not read the entries of GRUB's menu, which are not compared: " + err.Error())

		return
	}

	if len(before.titles)+len(after.titles) == 0 {
		return
	}

	releases := slices.Concat(installedReleases(env.Root), before.releases, after.releases)
	sayMenuChanges(env, compareMenus(before, after, releases), sinceRemoval, beforeRemoval)
}

// checkKernels checks that files, the check files that are there, name
// each of the kernels of kept, as filesNaming finds them, and none of
// those of removed. It returns what is wrong, "" when nothing is, which
// it says.
func checkKernels(ctx context.Context, env pipeline.Env, files, kept, removed []string) string {
	var missing, named []string

	for _, release := range slices.Concat(kept, removed) {
		naming, err := filesNaming(ctx, env.Runner, release, files)
		if err != nil {
			return err.Error()
		}

		switch isKept := slices.Contains(kept, release); {
		case isKept && len(naming) == 0:
			missing = append(missing, release)
		case !isKept && len(naming) > 0:
			named = append(named, release)
		}
	}

	var problems []string

	if len(missing) > 0 {
		problems = append(problems, "no check file names the kernels kept "+strings.Join(missing, ", "))
	}

	if len(named) > 0 {
		problems = append(problems, "the check files still name the kernels removed "+strings.Join(named, ", "))
	}

	if len(problems) > 0 {
		return strings.Join(problems, "; ")
	}

	sayNamed(env, files, kept, removed)

	return ""
}

// sayNamed says that files name the kernels of kept, and none of those of
// removed, when there are.
func sayNamed(env pipeline.Env, files, kept, removed []string) {
	names := "the bootloader's configuration names the kernels kept, " + strings.Join(kept, ", ")
	if len(removed) > 0 {
		names += ", and none of those removed"
	}

	env.Printer.Info(names + ": " + strings.Join(files, ", "))
}

// leaveBootloader says that the bootloader's configuration may still name
// the kernels removed, why, and how to update it, and keeps it for the end
// of the run.
func (s cleanStep) leaveBootloader(env pipeline.Env, why string) {
	update := "update it"
	if len(s.bootloader.Command) > 0 {
		update = "run " + runner.CommandLine(s.bootloader.Command)
	}

	s.upgrade.bootloaderLeft = why + ": " + update

	env.Printer.Notice("the bootloader's configuration may still name the kernels removed, as " +
		s.upgrade.bootloaderLeft)
}

// removedRows returns the rows that the end of the run tells of the
// kernels that clean removed: which, and why the bootloader's
// configuration may still name them.
func (u *kernelUpgrade) removedRows() []string {
	var rows []string

	if len(u.removed) > 0 {
		rows = append(rows, "the kernels not kept were removed: "+strings.Join(u.removed, ", "))
	}

	if u.bootloaderLeft != "" {
		rows = append(rows, "the bootloader's configuration may still name them, as "+u.bootloaderLeft)
	}

	return rows
}

// keptReleases returns the releases of the kernels kept: the new one, of
// release, newer than the running one, the running one, and those of
// older.
func (s cleanStep) keptReleases(release string, older []string) []string {
	return slices.Concat([]string{release, s.upgrade.running.release}, older)
}

// goneReleases returns the releases of before, as installedReleases found
// them, that are not installed on root any more.
func goneReleases(before []string, env pipeline.Env) []string {
	after := installedReleases(env.Root)

	var gone []string

	for _, release := range before {
		if !slices.Contains(after, release) {
			gone = append(gone, release)
		}
	}

	return gone
}
