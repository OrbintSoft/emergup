// SPDX-License-Identifier: GPL-3.0-or-later

package steps

import (
	"path"
	"strings"

	"github.com/OrbintSoft/emergup/internal/pipeline"
)

// endNotes returns what the end of the run tells of the new kernel, as
// report says how the run went, failed being the first step to fail from
// install on, and fate what became of the bootloader's configuration.
// Once install has installed it, a configuration left as a failure or a
// stop left it tells how to go back if the new kernel does not boot; one
// put back, so that the old kernel boots, tells nothing; one kept, which
// no failure or only clean's left, tells to reboot, as emergup never
// does, and how to go back, then what the modules step left without a
// package, the modules that no package installed that it found built for
// the new kernel, how GRUB's menu changed since the install, the kernels
// that clean removed, and why the bootloader's configuration may still
// name them, that a bootloader step skipped checked nothing, and what a
// clean that failed left.
func (s installStep) endNotes(report pipeline.Report, failed string, fate bootloaderFate) []pipeline.Note {
	installed, running := s.upgrade.installed, s.upgrade.running.release
	goBack := "boot the old one, " + running + ", and run emergup kernel revert"

	switch {
	case installed == "", fate == configurationPutBack:
		return nil
	case fate == configurationLeft:
		return []pipeline.Note{{Text: "if the new kernel, " + installed + ", does not boot, " + goBack, Rows: nil}}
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

	if failed == cleanName {
		rows = append(rows, "clean failed: what it did not take out of the world set or remove stays installed, "+
			"which the clean of the next upgrade takes care of")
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
