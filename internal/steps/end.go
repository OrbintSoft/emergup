// SPDX-License-Identifier: GPL-3.0-or-later

package steps

import (
	"path"
	"strings"

	"github.com/OrbintSoft/emergup/internal/pipeline"
)

// endNotes returns what the end of the run tells of the new kernel, as
// report says how the run went. Once install has installed it, a run that
// stopped tells how to go back if it does not boot; otherwise, unless
// install or a step after it failed, when the bootloader's files are put
// back and the old kernel boots, it tells to reboot, as emergup never
// does, and how to go back, then what the modules step left without a
// package, the modules that no package installed that it found built for
// the new kernel, how GRUB's menu changed since the install, the kernels
// that clean removed, and why the bootloader's configuration may still
// name them, and that a bootloader step skipped checked nothing.
func (s installStep) endNotes(report pipeline.Report) []pipeline.Note {
	installed, running := s.upgrade.installed, s.upgrade.running.release
	goBack := "boot the old one, " + running + ", and run emergup kernel revert"

	switch {
	case installed == "":
		return nil
	case report.Result == pipeline.RunStopped:
		return []pipeline.Note{{Text: "if the new kernel, " + installed + ", does not boot, " + goBack, Rows: nil}}
	case failedFrom(report, s.Name()) != "":
		return nil
	}

	rows := []string{"if it does not boot, " + goBack}

	if stepStatus(report, modulesName) == pipeline.Succeeded && len(s.upgrade.modules.packages) > 0 {
		rows = append(rows, "the external modules of "+running+", of "+strings.Join(s.upgrade.modules.packages, ", ")+
			", stay in "+path.Join(modulesDir, running)+" without a package: the revert makes them Portage's again")
	}

	if stepStatus(report, modulesName) == pipeline.Succeeded && len(s.upgrade.modules.unpackaged) > 0 {
		rows = append(rows, "the modules that no package installed, "+
			strings.Join(moduleNames(s.upgrade.modules.unpackaged), ", ")+", are built for the new kernel too")
	}

	rows = append(rows, s.upgrade.menu.endRows()...)
	rows = append(rows, s.upgrade.removedRows()...)

	if stepStatus(report, bootloaderName) == pipeline.Skipped {
		rows = append(rows, "bootloader was skipped: the bootloader's configuration was not checked for the new kernel")
	}

	return []pipeline.Note{{Text: "reboot to boot the new kernel, " + installed + ": emergup never reboots", Rows: rows}}
}

// stepStatus returns the status of the step called name, as report says,
// NotRun when it has none.
func stepStatus(report pipeline.Report, name string) pipeline.Status {
	for _, step := range report.Steps {
		if step.Name == name {
			return step.Status
		}
	}

	return pipeline.NotRun
}
