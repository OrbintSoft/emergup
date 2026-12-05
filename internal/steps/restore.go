// SPDX-License-Identifier: GPL-3.0-or-later

package steps

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strings"

	"github.com/OrbintSoft/emergup/internal/pipeline"
)

// kindDirectory is the kind find writes with %y for a directory.
const kindDirectory = 'd'

// Conclude implements pipeline.Concluding: it puts the bootloader's files
// back when it must, then returns what the end of the run tells of the new
// kernel.
func (s installStep) Conclude(ctx context.Context, env pipeline.Env, report pipeline.Report) []pipeline.Note {
	if len(s.upgrade.bootloaderSaved) > 0 {
		s.concludeBootloader(ctx, env, report)
	}

	return s.endNotes(report)
}

// concludeBootloader puts back the bootloader's files that install saved,
// when install or a step after it failed, as report says: the new kernel
// must not be the one the bootloader boots, and the install may already
// have changed them. They are put back as root, so that the old kernel
// boots. Once the run stopped, it runs nothing, and says where the files
// are.
func (s installStep) concludeBootloader(ctx context.Context, env pipeline.Env, report pipeline.Report) {
	dir := path.Join(s.upgrade.backup, bootloaderFiles)

	switch {
	case report.Result == pipeline.RunStopped:
		env.Printer.Notice("the run stopped once the bootloader's files were saved: the bootloader may boot the " +
			"new kernel; its files from before the install are in " + dir)
	case failedFrom(report, s.Name()) != "":
		if err := s.putBack(ctx, env, dir); err != nil {
			env.Printer.Failure(fmt.Sprintf("could not put the bootloader's files back: %v; they are in %s, "+
				"and the bootloader may boot the new kernel", err, dir))

			return
		}

		env.Printer.Notice(fmt.Sprintf("the bootloader's files saved before the install are put back, so that "+
			"the old kernel, %s, boots: %s; once the failure is fixed, run emergup kernel again",
			s.upgrade.running.release, strings.Join(s.upgrade.bootloaderSaved, ", ")))
	}
}

// failedFrom returns the name of the first step that failed, as report
// says, from the step called name on, "" for none.
func failedFrom(report pipeline.Report, name string) string {
	reached := false

	for _, step := range report.Steps {
		reached = reached || step.Name == name
		if reached && step.Status == pipeline.Failed {
			return step.Name
		}
	}

	return ""
}

// putBack puts back, as root, each of the bootloader's files from its
// copy saved in dir, under its full path: a file copied back over it, a
// directory removed and its copy put back, so that nothing the install
// added there is left. It stops at the first that cannot be put back.
func (s installStep) putBack(ctx context.Context, env pipeline.Env, dir string) error {
	copies := make([]string, 0, len(s.upgrade.bootloaderSaved))
	for _, file := range s.upgrade.bootloaderSaved {
		copies = append(copies, path.Join(dir, file))
	}

	kinds, err := kindsOf(ctx, env.Runner, copies)
	if err != nil {
		return err
	}

	for index, file := range s.upgrade.bootloaderSaved {
		saved := copies[index]

		switch kinds[saved] {
		case kindMissing:
			return fmt.Errorf("the saved copy of %s, %s, is missing", file, saved) //nolint:err113 // said once
		case kindDirectory:
			if err := elevatedOutcome(ctx, env, []string{"rm", recursiveOption, "--force", "--", file}, "rm"); err != nil {
				return err
			}
		}

		if err := elevatedOutcome(ctx, env, []string{"cp", "--archive", "--", saved, file}, "cp"); err != nil {
			return err
		}
	}

	return nil
}

// elevatedOutcome runs command as root, and returns why it failed, nil
// when it succeeded; program names it in the failure.
func elevatedOutcome(ctx context.Context, env pipeline.Env, command []string, program string) error {
	outcome := runElevated(ctx, env, command, program)
	if outcome.Status != pipeline.Succeeded {
		return errors.New(outcome.Reason) //nolint:err113 // the reason the outcome gives
	}

	return nil
}
