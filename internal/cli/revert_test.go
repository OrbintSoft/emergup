// SPDX-License-Identifier: GPL-3.0-or-later

package cli_test

import (
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/pelletier/go-toml/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/OrbintSoft/emergup/internal/lock"
)

// commandRevert undoes the last upgrade of `kernel`.
const commandRevert = "revert"

// kernelBackups is where the backups of the upgrades are, and lastBackup
// that of the upgrade the revert undoes.
const (
	kernelBackups = "/var/lib/emergup/kernel-backups"
	lastBackup    = kernelBackups + "/2026-12-03T10-00-00"
)

// revertHooksConfig sets a hook before and after the whole of `emergup
// kernel revert`, and one before the whole of `emergup kernel`, which the
// revert does not run.
const revertHooksConfig = "[kernel.revert.hooks.backup]\nat = \"before-run\"\n" +
	"command = [\"/usr/local/bin/backup\"]\n\n" +
	"[kernel.revert.hooks.notify]\nat = \"after-run\"\ncommand = [\"/usr/local/bin/notify\", \"revert\"]\n\n" +
	"[kernel.hooks.check]\nat = \"before-run\"\ncommand = [\"/usr/local/bin/check\"]\n"

// undoing is what the revert of newRevertSession says of the upgrade it
// undoes.
const undoing = "==> the upgrade to undo is the last one that built a kernel, from " + kernelRelease +
	" to 6.12.8-gentoo: its backup is in " + lastBackup + "\n"

// revertedBootloader is what the revert says once its bootloader step
// has checked GRUB's configuration.
const revertedBootloader = "==> the bootloader's configuration does not name the kernel undone, 6.12.8-gentoo, " +
	"and names the running kernel, " + kernelRelease + ": " + grubConfig + "\n"

// revertRoot returns a kernelRoot with the configuration file
// revertHooksConfig, and the directory of the backups.
func revertRoot() fstest.MapFS {
	root := kernelRoot("kernel-2\n")
	root[configFile] = &fstest.MapFile{Data: []byte(revertHooksConfig)}
	root[kernelBackups[1:]] = &fstest.MapFile{Mode: fs.ModeDir | 0o755}

	return root
}

// newRevertSession returns a kernel session with the hooks of
// revertHooksConfig, whose last upgrade, from the running kernel to
// 6.12.8-gentoo, has its backup in lastBackup, and whose GRUB's
// configuration names the running kernel alone.
func newRevertSession(t *testing.T) *session {
	t.Helper()

	sess := newKernelSession(t)
	sess.root = revertRoot()

	record, err := toml.Marshal(map[string]any{
		"started": time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC), "config": "/proc/config.gz",
		"running": map[string]any{"release": kernelRelease, "tree": kernelTree, "package": kernelPackage},
		"new": map[string]any{
			"release": "6.12.8-gentoo", "tree": "/usr/src/linux-6.12.8-gentoo",
			"package": "sys-kernel/gentoo-sources-6.12.8",
		},
	})
	require.NoError(t, err)

	sess.runner.outputs[sudo+" find"] = strings.TrimPrefix(lastBackup, kernelBackups+"/") + "/upgrade.toml\n"
	sess.runner.outputs[sudo+" cat"] = string(record)
	sess.runner.outputs[namingKind(`6\.12\.5-gentoo`)] = grubConfig + "\n"

	return sess
}

func TestKernelRevertRunsItsOwnHooks(t *testing.T) {
	t.Parallel()

	sess := newRevertSession(t)
	sess.keys.silent = true

	code, stdout, stderr := sess.run(t, commandKernel, commandRevert, optionYes)
	assert.Equal(t, 0, code)
	assert.Empty(t, stderr)
	assert.True(t, strings.HasPrefix(stdout, undoing+"==> hook backup (before the run): /usr/local/bin/backup\n"),
		stdout)
	assert.Contains(t, stdout, revertedBootloader+"==> bootloader succeeded in <1s\n"+
		"==> hook notify (after the run): /usr/local/bin/notify revert\n==> Summary\n")
	assert.True(t, strings.HasSuffix(stdout, finished+logLine), stdout)
	assert.NotContains(t, stdout, "/usr/local/bin/check", "the hooks of the upgrade are not the revert's")
	assert.Contains(t, elevatedArgs(sess.runner.Commands()), []string{
		sudo, "eselect", "kernel", "set",
		"linux-6.12.5-gentoo",
	})
	assert.Contains(t, elevatedArgs(sess.runner.Commands()), []string{sudo, "grub-mkconfig", "-o", grubConfig})

	hooks := hookCommands(sess.runner.Commands())
	if assert.Len(t, hooks, 2) {
		assert.Equal(t, []string{"/usr/local/bin/backup"}, hooks[0].Args)
		assert.Contains(t, hooks[0].Env, "EMERGUP_RUN_DIR="+runDir, "a run directory of its own")
	}

	assert.True(t, sess.lock.locked, "the revert takes the lock of the runs")
	assert.True(t, sess.lock.released)
}

// revertPretended is what `emergup kernel revert --pretend` says on the
// system of newRevertSession.
const revertPretended = "==> would read, as root, the records of the backups in " + kernelBackups +
	", to undo the last upgrade that built a kernel\n" +
	"    hook backup (before the run): /usr/local/bin/backup\n" +
	"==> [1/4] select: make the running kernel's tree eselect kernel's again\n" +
	"    would run, as root: eselect kernel set linux-6.12.5-gentoo\n" +
	"==> [2/4] modules: rebuild the external modules for the running kernel\n" +
	"    would find the packages with modules for the kernel undone, and rebuild their external modules for " +
	"the running kernel, " + kernelRelease + ", as root: emerge --oneshot --usepkg=n @module-rebuild, " +
	"then check that each has modules for it\n" +
	"==> [3/4] uninstall: remove the kernel undone\n" +
	"    would remove, as root, once asked: the modules of the kernel undone, unless a package still owns " +
	"files there, and the files under /boot with the release undone in their names, there before the install " +
	"or not\n" +
	"    would list what was added there since the listing that install saved without it, and leave it\n" +
	"==> [4/4] bootloader: update the bootloader's configuration without the kernel undone\n" +
	"    would run, as root: grub-mkconfig -o " + grubConfig + "\n" +
	"    then would check, as root, that none of " + grubConfig + " names the kernel undone, and that one of " +
	"them names the running kernel, " + kernelRelease + "\n" +
	"    hook notify (after the run): /usr/local/bin/notify revert\n"

func TestKernelRevertPretendReadsNoBackup(t *testing.T) {
	t.Parallel()

	for _, option := range []string{optionPretend, "-p"} {
		t.Run(option, func(t *testing.T) {
			t.Parallel()

			sess := newRevertSession(t)
			sess.lock.err = &lock.HeldError{PID: 1234}
			sess.keys.silent = true

			code, stdout, stderr := sess.run(t, commandKernel, commandRevert, option)
			assert.Equal(t, 0, code, "a pretend takes no lock")
			assert.Empty(t, stderr)
			assert.Equal(t, revertPretended, stdout)
			assert.Empty(t, asRoot(sess.runner.Commands()), "nothing as root")
			assert.False(t, sess.runs.created, "no run directory")
		})
	}
}

func TestKernelRevertEndsWhenThereIsNothingToUndo(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		options []string
		end     string
	}{
		{"asking", nil, logLine},
		{optionYes, []string{optionYes}, logLine},
		{optionPretend, []string{optionPretend}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			root := revertRoot()
			delete(root, kernelBackups[1:])

			sess := newRevertSession(t)
			sess.root = root
			sess.keys.silent = true

			code, stdout, stderr := sess.run(t, append([]string{commandKernel, commandRevert}, tt.options...)...)
			assert.Equal(t, 1, code)
			assert.Empty(t, stderr)
			assert.Equal(t, "==> there is nothing to undo: there is no "+kernelBackups+"\n"+tt.end, stdout)
			assert.Empty(t, hookCommands(sess.runner.Commands()), "no hook runs")
			assert.Empty(t, asRoot(sess.runner.Commands()), "nothing as root")
		})
	}
}

func TestKernelRevertRefusesToUndoTheRunningKernel(t *testing.T) {
	t.Parallel()

	sess := newRevertSession(t)
	sess.runner.outputs[kindUname] = "6.12.8-gentoo\n"
	sess.keys.silent = true

	code, stdout, _ := sess.run(t, commandKernel, commandRevert, optionYes)
	assert.Equal(t, 1, code)
	assert.Equal(t, "==> the running kernel, 6.12.8-gentoo, is the one the upgrade to undo installed: "+
		"boot another, such as "+kernelRelease+", the one it started from, and run emergup kernel revert again\n"+
		logLine, stdout)
	assert.Empty(t, hookCommands(sess.runner.Commands()), "no hook runs")
}

func TestKernelRevertUsageErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		args []string
		want string
	}{
		{
			"an option of news",
			[]string{commandKernel, commandRevert, "--all"},
			`emergup kernel revert: unknown option "--all"`,
		},
		{
			"a release",
			[]string{commandKernel, commandRevert, "6.12.8-gentoo"},
			`emergup kernel revert: unexpected argument "6.12.8-gentoo"`,
		},
		{
			"after an option",
			[]string{commandKernel, optionYes, commandRevert},
			`emergup kernel: unexpected argument "revert"`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			sess := newSession(t)
			sess.keys.silent = true

			code, stdout, stderr := sess.run(t, tt.args...)
			assert.Equal(t, 2, code)
			assert.Empty(t, stdout)
			assert.Contains(t, stderr, tt.want+"\n\n"+usageLine)
		})
	}
}
