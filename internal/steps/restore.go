// SPDX-License-Identifier: GPL-3.0-or-later

package steps

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strings"

	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/ui"
)

// kindDirectory is the kind find writes with %y for a directory.
const kindDirectory = 'd'

// bootloaderFate is what the end of the run leaves of the bootloader's
// configuration.
type bootloaderFate int

const (
	// configurationKept: the configuration is as the run left it, checked
	// for the new kernel unless bootloader did not run.
	configurationKept bootloaderFate = iota
	// configurationPutBack: the files saved before the install are put
	// back, so that the old kernel boots; with none saved, a step failed
	// once they would have been.
	configurationPutBack
	// configurationLeft: the configuration is left as a step that failed or
	// a run that stopped left it, or the files could not be put back: it
	// may boot the new kernel.
	configurationLeft
)

// The answers to whether to put the bootloader's files back.
//
//nolint:gochecknoglobals // The answers of the question at the end of the run.
var (
	putThemBack        = ui.Action{Key: 'y', Name: "put them back"}
	leaveThemAsTheyAre = ui.Action{Key: 's', Name: "leave the configuration as it is"}
)

// Conclude implements pipeline.Concluding: it puts the bootloader's files
// back when it must, then returns what the end of the run tells of the new
// kernel.
func (s installStep) Conclude(ctx context.Context, env pipeline.Env, report pipeline.Report) []pipeline.Note {
	failed := failedFrom(report, s.Name())

	fate := configurationKept

	switch {
	case len(s.upgrade.bootloaderSaved) > 0:
		fate = s.concludeBootloader(ctx, env, report, failed)
	case report.Result == pipeline.RunStopped:
		fate = configurationLeft
	case failed != "" && failed != cleanName:
		fate = configurationPutBack
	}

	return s.endNotes(report, failed, fate)
}

// concludeBootloader puts back the bootloader's files that install saved,
// when install or a step after it failed, failed being the first, as
// report says: the new kernel may not be the one to boot, and the install
// may already have changed them. They are put back as root, so that the
// old kernel boots: once install failed, always; once a later step failed,
// when the user says so, as is usual but after clean, which runs once
// bootloader checked the configuration for the new kernel. Once the run
// stopped, it runs nothing, and says where the files are.
func (s installStep) concludeBootloader(ctx context.Context, env pipeline.Env, report pipeline.Report,
	failed string,
) bootloaderFate {
	dir := path.Join(s.upgrade.backup, bootloaderFiles)

	switch {
	case report.Result == pipeline.RunStopped:
		env.Printer.Notice("the run stopped once the bootloader's files were saved: the bootloader may boot the " +
			"new kernel; its files from before the install are in " + dir)

		return configurationLeft
	case failed == "":
		return configurationKept
	case failed != s.Name():
		fate := s.askPutBack(ctx, env, failed, dir)
		if fate != configurationPutBack {
			return fate
		}
	}

	if err := s.putBack(ctx, env, dir); err != nil {
		env.Printer.Failure(fmt.Sprintf("could not put the bootloader's files back: %v; they are in %s, "+
			"and the bootloader may boot the new kernel", err, dir))

		return configurationLeft
	}

	env.Printer.Notice(fmt.Sprintf("the bootloader's files saved before the install are put back, so that "+
		"the old kernel, %s, boots: %s; once the failure is fixed, run emergup kernel again",
		s.upgrade.running.release, strings.Join(s.upgrade.bootloaderSaved, ", ")))

	return configurationPutBack
}

// askPutBack asks, once the step failed, which comes after install, has
// failed, whether to put back the bootloader's files saved in dir, the
// usual answer but after clean, whose usual answer leaves the
// configuration as it is. It says what it leaves; a question that goes
// unanswered puts nothing back.
func (s installStep) askPutBack(ctx context.Context, env pipeline.Env, failed, dir string) bootloaderFate {
	env.Printer.Info(failed + " failed once the new kernel was installed: the bootloader's files saved before " +
		"the install, " + strings.Join(s.upgrade.bootloaderSaved, ", ") + ", can be put back, so that the old " +
		"kernel, " + s.upgrade.running.release + ", boots")

	actions := []ui.Action{putThemBack, leaveThemAsTheyAre}
	if failed == cleanName {
		actions = []ui.Action{leaveThemAsTheyAre, putThemBack}
	}

	action, err := env.Menu.Ask(ctx, "Put them back?", actions...)

	switch {
	case err != nil:
		env.Printer.Notice("the question went unanswered: the bootloader's files saved before the install are " +
			"not put back, and the bootloader may boot the new kernel; they are in " + dir)

		return configurationLeft
	case action == putThemBack:
		return configurationPutBack
	case failed == cleanName:
		return configurationKept
	}

	env.Printer.Notice("the bootloader's files saved before the install are not put back: the bootloader may " +
		"boot the new kernel, which " + failed + " failed for; they are in " + dir)

	return configurationLeft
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
