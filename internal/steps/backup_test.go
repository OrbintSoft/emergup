// SPDX-License-Identifier: GPL-3.0-or-later

package steps_test

import (
	"bytes"
	"compress/gzip"
	"io/fs"
	"testing"
	"testing/fstest"
	"time"

	"github.com/pelletier/go-toml/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/OrbintSoft/emergup/internal/config"
	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/runner/runnertest"
	"github.com/OrbintSoft/emergup/internal/ui"
)

// The backup step, where the backup of selectRun's upgrade goes, and what
// it saves.
const (
	backupName    = "backup"
	upgradeBackup = "/var/lib/emergup/kernel-backups/2026-11-24T10-12-00"
	mkdirFailed   = "mkdir exited with status 1"
	procConfig    = "/proc/config.gz"
	bootConfig    = "/boot/config-6.12.5-gentoo"
	runningConfig = "CONFIG_64BIT=y\n# CONFIG_EXPERT is not set\n"
	newSlot       = "6.12.8"
	treeKey       = "tree"
	vdbPath       = "/var/db/pkg\n"
)

// The commands of a backup of selectRun's upgrade.
//
//nolint:gochecknoglobals // The commands every backup of selectRun runs.
var (
	makeBackupDir = elevated("mkdir", "--parents", "--mode=0700", upgradeBackup)
	saveConfig    = elevated("install", "-D", "--mode=0600", "/dev/stdin", upgradeBackup+"/config")
	saveRecord    = elevated("install", "-D", "--mode=0600", "/dev/stdin", upgradeBackup+"/upgrade.toml")
)

// gzipped returns a file holding text compressed with gzip, as
// /proc/config.gz does.
func gzipped(t *testing.T, text string) *fstest.MapFile {
	t.Helper()

	var data bytes.Buffer

	writer := gzip.NewWriter(&data)
	_, err := writer.Write([]byte(text))
	require.NoError(t, err)
	require.NoError(t, writer.Close())

	return &fstest.MapFile{Data: data.Bytes()}
}

// kernelBackupRun returns a selectRun whose running kernel's configuration is in
// /proc/config.gz, and whose packages have their slots in the package
// database.
func kernelBackupRun(t *testing.T) *kernelRun {
	t.Helper()

	run := selectRun(t, ui.KeyEnter)
	run.root["proc/config.gz"] = gzipped(t, runningConfig)
	run.root["var/db/pkg/sys-kernel/gentoo-sources-6.12.5/SLOT"] = &fstest.MapFile{Data: []byte("6.12.5\n")}
	run.root["var/db/pkg/sys-kernel/gentoo-sources-6.12.7/SLOT"] = &fstest.MapFile{Data: []byte("6.12.7\n")}
	run.root["var/db/pkg/sys-kernel/gentoo-sources-6.12.8/SLOT"] = &fstest.MapFile{Data: []byte(newSlot + "\n")}

	return run
}

// backedUp runs the select step of run, which selects the newest tree, then
// its backup step, both of the same steps, and returns how the backup
// ended, the commands it ran, without their input, and what each read.
func backedUp(t *testing.T, run *kernelRun) (pipeline.Outcome, []runner.Command, []string) {
	t.Helper()

	all := run.steps(t)
	require.Equal(t, pipeline.Success(), stepNamed(t, all, selectName).Run(t.Context(), run.env()))

	before := len(run.runner.Commands())
	run.runner.Script(printed(vdbPath))
	run.out.Reset()

	outcome := stepNamed(t, all, backupName).Run(t.Context(), run.env())

	return outcome, plain(run.runner.Commands()[before:]), run.runner.Inputs()[before:]
}

// stepNamed returns the step of all called name.
//
//nolint:ireturn // The step as the pipeline sees it.
func stepNamed(t *testing.T, all []pipeline.Step, name string) pipeline.Step {
	t.Helper()

	for _, step := range all {
		if step.Name() == name {
			return step
		}
	}

	t.Fatal("no step " + name)

	return nil
}

// record decodes the record of an upgrade.
func record(t *testing.T, text string) map[string]any {
	t.Helper()

	var decoded map[string]any
	require.NoError(t, toml.Unmarshal([]byte(text), &decoded))

	return decoded
}

// recordOf returns the record of the upgrade of kernelBackupRun, decoded,
// with the release of the new kernel, unless it is "".
func recordOf(release string) map[string]any {
	return recordFrom(runningRelease, release)
}

// recordFrom returns the record of an upgrade from the kernel whose release
// is running, of the package and slot of the running kernel of the tests,
// decoded, with the release of the new kernel, unless it is "".
func recordFrom(running, release string) map[string]any {
	newKernel := map[string]any{
		treeKey: "/usr/src/" + newestTree, "package": "sys-kernel/gentoo-sources-6.12.8", "slot": newSlot,
	}
	if release != "" {
		newKernel["release"] = release
	}

	return map[string]any{
		"started": now,
		"config":  procConfig,
		"running": map[string]any{
			"release": running, treeKey: "/usr/src/linux-" + running, "package": runningPackage, "slot": runningVersion,
		},
		"new": newKernel,
	}
}

func TestBackupTakesItsConfiguration(t *testing.T) {
	t.Parallel()

	run := kernelBackupRun(t)
	step := run.step(t, backupName)

	assert.True(t, step.Enabled())
	assert.Equal(t, "save what the revert needs", step.Title())

	_, isSelfConfirming := step.(pipeline.SelfConfirming)
	assert.False(t, isSelfConfirming, "the run asks whether to run it")

	disabled := kernelBackupRun(t)
	disabled.cfg.Kernel.Steps.Backup.Enabled = false
	assert.False(t, disabled.step(t, backupName).Enabled())
}

func TestBackupSavesTheRunningConfigurationAndTheRecordOfTheUpgrade(t *testing.T) {
	t.Parallel()

	run := kernelBackupRun(t)

	outcome, commands, inputs := backedUp(t, run)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{databaseQuery, makeBackupDir, saveConfig, saveRecord}, commands)
	assert.Equal(t, runningConfig, inputs[2], "the configuration uncompressed")
	assert.Equal(t, recordOf(""), record(t, inputs[3]))
	assert.Equal(t, "==> the running kernel's configuration and the record of the upgrade are in "+
		upgradeBackup+"\n", run.out.String())
}

func TestBackupTakesTheConfigurationInBoot(t *testing.T) {
	t.Parallel()

	run := kernelBackupRun(t)
	delete(run.root, "proc/config.gz")
	run.root["boot/config-6.12.5-gentoo"] = &fstest.MapFile{Data: []byte(runningConfig)}

	outcome, commands, inputs := backedUp(t, run)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{databaseQuery, makeBackupDir, saveConfig, saveRecord}, commands)
	assert.Equal(t, runningConfig, inputs[2])
	assert.Equal(t, bootConfig, record(t, inputs[3])["config"])
}

func TestBackupRecordsTheSlotWithoutItsSubslot(t *testing.T) {
	t.Parallel()

	run := kernelBackupRun(t)
	run.root["var/db/pkg/sys-kernel/gentoo-sources-6.12.8/SLOT"] = &fstest.MapFile{Data: []byte("6.12.8/1\n")}

	outcome, _, inputs := backedUp(t, run)
	assert.Equal(t, pipeline.Success(), outcome)
	recorded, isTable := record(t, inputs[3])["new"].(map[string]any)
	require.True(t, isTable)
	assert.Equal(t, newSlot, recorded["slot"])
}

func TestBackupRecordsTreesOfNoPackage(t *testing.T) {
	t.Parallel()

	run := kernelBackupRun(t)
	run.runner = runnertest.Fake{}
	delete(run.root, runningBuild)
	run.runner.Script(printed(runningRelease+"\n"), printed(""))

	outcome, commands, inputs := backedUp(t, run)
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{makeBackupDir, saveConfig, saveRecord}, commands, "no package database to ask")
	assert.Equal(t, map[string]any{
		"started": now,
		"config":  procConfig,
		"running": map[string]any{"release": runningRelease},
		"new":     map[string]any{treeKey: "/usr/src/" + newestTree},
	}, record(t, inputs[2]))
}

// backupFailure is a way the backup of kernelBackupRun fails: once change
// is made to its root, with the runner answering with answers, the step
// fails as want says, having run commands.
type backupFailure struct {
	name     string
	change   func(fstest.MapFS)
	answers  []runnertest.Answer
	want     string
	commands []runner.Command
}

// backupFailures are the ways the backup of kernelBackupRun fails.
func backupFailures() []backupFailure {
	return []backupFailure{
		{
			"without the running configuration", func(root fstest.MapFS) { delete(root, "proc/config.gz") }, nil,
			"the running kernel's configuration is in neither /proc/config.gz nor " + bootConfig,
			[]runner.Command{},
		},
		{
			"with a configuration it cannot uncompress",
			func(root fstest.MapFS) { root["proc/config.gz"] = &fstest.MapFile{Data: []byte(runningConfig)} }, nil,
			"could not read /proc/config.gz: gzip: invalid header",
			[]runner.Command{},
		},
		{
			"with a configuration it cannot read",
			func(root fstest.MapFS) { root["proc/config.gz"] = &fstest.MapFile{Data: nil, Mode: fs.ModeDir} }, nil,
			"could not read /proc/config.gz: read proc/config.gz: invalid argument",
			[]runner.Command{},
		},
		{
			"without the slot of the new tree's package",
			func(root fstest.MapFS) { delete(root, "var/db/pkg/sys-kernel/gentoo-sources-6.12.8/SLOT") }, nil,
			"could not read the slot of sys-kernel/gentoo-sources-6.12.8: open " +
				"var/db/pkg/sys-kernel/gentoo-sources-6.12.8/SLOT: file does not exist",
			[]runner.Command{databaseQuery},
		},
		{
			"when the package database is not found", nil,
			[]runnertest.Answer{exited(1)},
			noDatabase,
			[]runner.Command{databaseQuery},
		},
		{
			"when the directory is not made", nil,
			[]runnertest.Answer{printed(vdbPath), exited(1)},
			mkdirFailed,
			[]runner.Command{databaseQuery, makeBackupDir},
		},
		{
			"when the configuration is not saved", nil,
			[]runnertest.Answer{printed(vdbPath), exited(0), exited(1)},
			installFailed,
			[]runner.Command{databaseQuery, makeBackupDir, saveConfig},
		},
		{
			"when the record is not saved", nil,
			[]runnertest.Answer{printed(vdbPath), exited(0), exited(0), exited(1)},
			installFailed,
			[]runner.Command{databaseQuery, makeBackupDir, saveConfig, saveRecord},
		},
	}
}

func TestBackupFails(t *testing.T) {
	t.Parallel()

	for _, tt := range backupFailures() {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := kernelBackupRun(t)
			if tt.change != nil {
				tt.change(run.root)
			}

			all := run.steps(t)
			require.Equal(t, pipeline.Success(), stepNamed(t, all, selectName).Run(t.Context(), run.env()))

			before := len(run.runner.Commands())
			run.runner.Script(tt.answers...)

			if tt.answers == nil {
				run.runner.Script(printed(vdbPath))
			}

			assert.Equal(t, pipeline.Fail(tt.want), stepNamed(t, all, backupName).Run(t.Context(), run.env()))
			assert.Equal(t, tt.commands, plain(run.runner.Commands()[before:]))
		})
	}
}

func TestBackupRecordsTheTreeOfEselect(t *testing.T) {
	t.Parallel()

	run := kernelBackupRun(t)
	run.cfg.Kernel.Steps.Select.Tree = config.SelectEselect
	run.root["usr/src/linux"] = &fstest.MapFile{Data: []byte(secondTree), Mode: fs.ModeSymlink}

	outcome, _, inputs := backedUp(t, run)
	assert.Equal(t, pipeline.Success(), outcome)

	recorded, isTable := record(t, inputs[3])["new"].(map[string]any)
	require.True(t, isTable)
	assert.Equal(t, "/usr/src/"+secondTree, recorded[treeKey])
}

func TestBackupFailsWithoutATreeToBuild(t *testing.T) {
	t.Parallel()

	run := kernelBackupRun(t)
	step := run.step(t, backupName)
	before := len(run.runner.Commands())

	assert.Equal(t, pipeline.Fail("no tree was chosen to build"), step.Run(t.Context(), run.env()))
	assert.Empty(t, run.runner.Commands()[before:])
}

func TestBackupFailsAfterASelectThatFailed(t *testing.T) {
	t.Parallel()

	run := kernelBackupRun(t)
	all := run.steps(t)
	run.runner.Script(exited(1))

	require.Equal(t, pipeline.Fail("eselect exited with status 1"),
		stepNamed(t, all, selectName).Run(t.Context(), run.env()))
	assert.Equal(t, pipeline.Fail("no tree was chosen to build"),
		stepNamed(t, all, backupName).Run(t.Context(), run.env()), "passed over, the select chose no tree")
}

func TestBackupPretend(t *testing.T) {
	t.Parallel()

	run := kernelBackupRun(t)
	step := run.step(t, backupName)
	before := len(run.runner.Commands())

	lines, err := step.Pretend(t.Context(), run.env())
	require.NoError(t, err)
	assert.Equal(t, []string{
		"would save, as root, in " + upgradeBackup + ": the running kernel's configuration, from " + procConfig +
			", and the record of the upgrade",
	}, lines)
	assert.Empty(t, run.runner.Commands()[before:], "nothing run")

	delete(run.root, "proc/config.gz")

	lines, err = step.Pretend(t.Context(), run.env())
	require.NoError(t, err)
	assert.Equal(t, []string{
		"the running kernel's configuration is in neither /proc/config.gz nor " + bootConfig +
			": the step would fail",
	}, lines)
}

// TestBackupDirectoryIsNamedAfterTheLocalTime checks that the directory
// of an upgrade is named after the time it was backed up, in the zone of
// the clock.
func TestBackupDirectoryIsNamedAfterTheLocalTime(t *testing.T) {
	t.Parallel()

	run := kernelBackupRun(t)
	all := run.steps(t)
	require.Equal(t, pipeline.Success(), stepNamed(t, all, selectName).Run(t.Context(), run.env()))

	env := run.env()
	env.Now = func() time.Time { return now.In(time.FixedZone("CET", 3600)) }

	run.runner.Script(printed(vdbPath))

	before := len(run.runner.Commands())

	assert.Equal(t, pipeline.Success(), stepNamed(t, all, backupName).Run(t.Context(), env))
	assert.Equal(t, elevated("mkdir", "--parents", "--mode=0700", "/var/lib/emergup/kernel-backups/2026-11-24T11-12-00"),
		plain(run.runner.Commands()[before:])[1])
}
