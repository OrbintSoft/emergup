// SPDX-License-Identifier: GPL-3.0-or-later

package steps_test

import (
	"io/fs"
	"testing"
	"testing/fstest"

	"github.com/pelletier/go-toml/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/OrbintSoft/emergup/internal/config"
	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/runner/runnertest"
	"github.com/OrbintSoft/emergup/internal/steps"
)

// The backups of the revert's tests, and the upgrade it undoes.
const (
	kernelBackups = "/var/lib/emergup/kernel-backups"
	lastBuilt     = "2026-12-03T10-00-00"
	lastBackup    = kernelBackups + "/" + lastBuilt
	// notBuilt is the backup of an upgrade stopped before the build, newer
	// than the last one that built a kernel.
	notBuilt = "2026-12-04T08-00-00"
	// undoing is what the revert says of the upgrade it undoes.
	undoing = "==> the upgrade to undo is the last one that built a kernel, from " + runningRelease + " to " +
		newRelease + ": its backup is in " + lastBackup + "\n"
	nothingToUndo = "there is nothing to undo: "
)

// listBackups lists, as root, the records of the backups.
//
//nolint:gochecknoglobals // The query every revert run makes.
var listBackups = runner.Command{
	Args: []string{
		findProgram, "-H", kernelBackups, "-mindepth", "2", maxdepthFlag, "2", "-type", "f",
		"(", nameFlag, "upgrade.toml", "-o", nameFlag, "files-before-install", ")", printfFlag, `%P\n`,
	},
	Mode: runner.Capture, Root: true,
}

// readRecord reads, as root, the record of the backup named backup.
func readRecord(backup string) runner.Command {
	return runner.Command{
		Args: []string{catProgram, "--", kernelBackups + "/" + backup + "/upgrade.toml"}, Mode: runner.Capture, Root: true,
	}
}

// upgradeRecord returns the record of an upgrade from the kernel whose
// release is running to that whose release is release, "" for an upgrade
// that built none, as backup and build write it.
func upgradeRecord(t *testing.T, running, release string) string {
	t.Helper()

	data, err := toml.Marshal(recordFrom(running, release))
	require.NoError(t, err)

	return string(data)
}

// newRevertRun returns a run of `emergup kernel revert` on the system of
// newKernelRun, whose backups are in kernelBackups, and whose runner
// answers uname.
func newRevertRun(t *testing.T) *kernelRun {
	t.Helper()

	run := newKernelRun(t)
	run.root[kernelBackups[1:]] = &fstest.MapFile{Mode: fs.ModeDir | 0o755}
	run.runner = runnertest.Fake{}
	run.runner.Script(printed(runningRelease + "\n"))

	return run
}

// revertSteps returns the steps of the revert, and why it cannot run,
// in a run or, with pretend, in a pretend.
func (r *kernelRun) revertSteps(t *testing.T, pretend bool) ([]pipeline.Step, error) {
	t.Helper()

	plan, err := r.revertPlan(t, pretend)

	return plan.Steps, err
}

// revertPlan returns the plan of the revert, and why it cannot run, in a
// run or, with pretend, in a pretend.
func (r *kernelRun) revertPlan(t *testing.T, pretend bool) (steps.Plan, error) {
	t.Helper()

	runDir := kernelRunDir
	if pretend {
		runDir = ""
	}

	//nolint:wrapcheck // The revert's own error, which the tests compare.
	return steps.KernelRevert(t.Context(), r.env(), r.cfg, steps.Options{RunDir: runDir})
}

func TestKernelRevertUndoesTheLastUpgradeThatBuiltAKernel(t *testing.T) {
	t.Parallel()

	run := newRevertRun(t)
	run.runner.Script(
		printed("2026-12-01T09-00-00/upgrade.toml\n"+notBuilt+"/upgrade.toml\nnotes/upgrade.toml\n"+
			lastBuilt+"/upgrade.toml\n"),
		printed(upgradeRecord(t, runningRelease, "")),
		printed(upgradeRecord(t, runningRelease, newRelease)),
	)

	_, err := run.revertSteps(t, false)
	require.NoError(t, err)

	assert.Equal(t, []runner.Command{unameQuery, listBackups, readRecord(notBuilt), readRecord(lastBuilt)},
		run.runner.Commands(), "the newest first, those not named after a time passed over")
	assert.Equal(t, undoing, run.out.String())
}

func TestKernelRevertGoesBackToTheRunningKernel(t *testing.T) {
	t.Parallel()

	run := newRevertRun(t)
	run.runner.Script(printed(lastBuilt+"/upgrade.toml\n"), printed(upgradeRecord(t, "6.12.3-gentoo", newRelease)))

	_, err := run.revertSteps(t, false)
	require.NoError(t, err)

	assert.Equal(t, "==> the upgrade to undo is the last one that built a kernel, from 6.12.3-gentoo to "+
		newRelease+": its backup is in "+lastBackup+"\n"+
		"==> the running kernel, "+runningRelease+", is not the one the upgrade started from: "+
		"the revert goes back to it\n", run.out.String())
}

func TestKernelRevertRefusesToUndoTheRunningKernel(t *testing.T) {
	t.Parallel()

	run := newRevertRun(t)
	run.runner = runnertest.Fake{}
	run.runner.Script(
		printed(newRelease+"\n"), printed(lastBuilt+"/upgrade.toml\n"),
		printed(upgradeRecord(t, runningRelease, newRelease)),
	)

	_, err := run.revertSteps(t, false)
	require.EqualError(t, err, "the running kernel, "+newRelease+", is the one the upgrade to undo installed: "+
		"boot another, such as "+runningRelease+", the one it started from, and run emergup kernel revert again")
}

func TestKernelRevertFindsNothingToUndo(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		listed  string
		records []string
	}{
		{"no record", "", nil},
		{"none named after a time", "notes/upgrade.toml\n", nil},
		{"none built", notBuilt + "/upgrade.toml\n", []string{""}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := newRevertRun(t)
			run.runner.Script(printed(tt.listed))

			for _, release := range tt.records {
				run.runner.Script(printed(upgradeRecord(t, runningRelease, release)))
			}

			_, err := run.revertSteps(t, false)
			require.EqualError(t, err, nothingToUndo+"no backup in "+kernelBackups+
				" has the record of an upgrade that built a kernel")
		})
	}
}

func TestKernelRevertFindsNothingToUndoWithoutTheBackupsDirectory(t *testing.T) {
	t.Parallel()

	for _, pretend := range []bool{false, true} {
		run := newRevertRun(t)
		delete(run.root, kernelBackups[1:])

		_, err := run.revertSteps(t, pretend)
		require.EqualError(t, err, nothingToUndo+"there is no "+kernelBackups)
		assert.Equal(t, []runner.Command{unameQuery}, run.runner.Commands(), "nothing as root")
	}
}

func TestKernelRevertTakesTheBackupsDirectoryOfTheUpgrade(t *testing.T) {
	t.Parallel()

	run := newRevertRun(t)
	run.cfg.Kernel.Steps.Backup.BackupDir = "/srv/kernels"
	run.root["srv/kernels"] = &fstest.MapFile{Mode: fs.ModeDir | 0o700}
	run.runner.Script(printed(lastBuilt+"/upgrade.toml\n"), printed(upgradeRecord(t, runningRelease, newRelease)))

	_, err := run.revertSteps(t, false)
	require.NoError(t, err)

	commands := run.runner.Commands()
	require.Len(t, commands, 3)
	assert.Equal(t, "/srv/kernels", commands[1].Args[2])
	assert.Equal(t, []string{catProgram, "--", "/srv/kernels/" + lastBuilt + "/upgrade.toml"}, commands[2].Args)
}

func TestKernelRevertFailsWhenItCannotReadTheBackups(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		answers []runnertest.Answer
		want    string
	}{
		{
			"listing",
			[]runnertest.Answer{exited(1)},
			"could not list the backups in " + kernelBackups + ": find exited with status 1",
		},
		{
			"record",
			[]runnertest.Answer{printed(lastBuilt + "/upgrade.toml\n"), exited(1)},
			"could not read " + lastBackup + "/upgrade.toml: cat exited with status 1",
		},
		{
			"not a record",
			[]runnertest.Answer{printed(lastBuilt + "/upgrade.toml\n"), printed("started = \n")},
			"could not read " + lastBackup + "/upgrade.toml: ",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := newRevertRun(t)
			run.runner.Script(tt.answers...)

			_, err := run.revertSteps(t, false)
			require.ErrorContains(t, err, tt.want)
		})
	}
}

func TestKernelRevertEndsWhenItCannotFindTheRunningKernel(t *testing.T) {
	t.Parallel()

	run := newRevertRun(t)
	run.runner = runnertest.Fake{}
	run.runner.Script(exited(1))

	_, err := run.revertSteps(t, false)
	require.EqualError(t, err, "could not find the running kernel's release: uname exited with status 1")
}

func TestKernelRevertPretendReadsNoBackup(t *testing.T) {
	t.Parallel()

	run := newRevertRun(t)
	run.cfg = config.Default()

	_, err := run.revertSteps(t, true)
	require.NoError(t, err)

	assert.Equal(t, []runner.Command{unameQuery}, run.runner.Commands(), "nothing as root")
	assert.Equal(t, "==> would read, as root, the records of the backups in "+kernelBackups+
		", to undo the last upgrade that built a kernel\n", run.out.String())
}
