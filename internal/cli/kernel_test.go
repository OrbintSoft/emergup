// SPDX-License-Identifier: GPL-3.0-or-later

package cli_test

import (
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"

	"github.com/OrbintSoft/emergup/internal/lock"
	"github.com/OrbintSoft/emergup/internal/runner"
)

// commandKernel is the command that upgrades a kernel.
const commandKernel = "kernel"

// The running kernel of the kernel sessions, and the queries that find it.
const (
	kernelRelease  = "6.12.5-gentoo"
	kernelTree     = "/usr/src/linux-6.12.5-gentoo"
	kernelPackage  = "sys-kernel/gentoo-sources-6.12.5"
	kindUname      = "uname -r"
	kindOwners     = "portageq owners"
	kernelEclasses = "var/db/pkg/" + kernelPackage + "/INHERITED"
	makeProgram    = "make"
)

// newKernelSession returns a session, with the kernel hooks of
// kernelHooksConfig, whose running kernel was built from the sources of
// gentoo-sources.
func newKernelSession(t *testing.T) *session {
	t.Helper()

	sess := newSession(t)
	sess.root = kernelRoot(kernelHooksConfig, "kernel-2\n")
	sess.runner.outputs[kindUname] = kernelRelease + "\n"
	sess.runner.outputs[kindOwners] = kernelPackage + "\n\t" + kernelTree + "\n"
	sess.runner.outputs["portageq envvar"] = "-j6\n"

	return sess
}

// kernelRoot returns a root file system with the configuration file
// config, whose running kernel was built from the tree of a package that
// inherits eclasses, with its configuration in /boot.
func kernelRoot(config, eclasses string) fstest.MapFS {
	return fstest.MapFS{
		configFile:                              {Data: []byte(config)},
		"lib/modules/6.12.5-gentoo/build":       {Data: []byte(kernelTree), Mode: fs.ModeSymlink},
		kernelEclasses:                          {Data: []byte(eclasses)},
		"var/db/pkg/" + kernelPackage + "/SLOT": {Data: []byte("6.12.5\n")},
		"boot/config-6.12.5-gentoo":             {Data: []byte("CONFIG_64BIT=y\n")},
	}
}

// savedAsRoot returns the command line that writes what it reads into
// file, as root, for root alone.
func savedAsRoot(file string) []string {
	return []string{sudo, installProgram, "-D", "--mode=0600", "/dev/stdin", file}
}

// asRoot returns the commands of commands that run as root.
func asRoot(commands []runner.Command) []runner.Command {
	var root []runner.Command

	for _, command := range commands {
		if command.Root {
			root = append(root, command)
		}
	}

	return root
}

// kernelHooksConfig sets a hook before and after the whole of `emergup
// kernel`, and one before the whole of a run, which `kernel` does not run.
const kernelHooksConfig = "[kernel.hooks.backup]\nat = \"before-run\"\ncommand = [\"/usr/local/bin/backup\"]\n\n" +
	"[kernel.hooks.notify]\nat = \"after-run\"\ncommand = [\"/usr/local/bin/notify\", \"kernel\"]\n\n" +
	"[hooks.check]\nat = \"before-run\"\ncommand = [\"/usr/local/bin/check\"]\n"

func TestKernelRunsItsOwnHooks(t *testing.T) {
	t.Parallel()

	sess := newKernelSession(t)
	sess.keys.silent = true

	code, stdout, stderr := sess.run(t, commandKernel, optionYes)
	assert.Equal(t, 0, code)
	assert.Empty(t, stderr)
	assert.True(t, strings.HasPrefix(stdout, "==> hook backup (before the run): /usr/local/bin/backup\n"), stdout)
	assert.Contains(t, stdout, "==> hook notify (after the run): /usr/local/bin/notify kernel\n==> Summary\n")
	assert.True(t, strings.HasSuffix(stdout, finished+logLine), stdout)
	assert.NotContains(t, stdout, "check", "the hooks of a run are not the kernel's")

	hooks := hookCommands(sess.runner.Commands())
	if assert.Len(t, hooks, 2) {
		assert.Equal(t, []string{"/usr/local/bin/backup"}, hooks[0].Args)
		assert.Contains(t, hooks[0].Env, "EMERGUP_RUN_DIR="+runDir, "a run directory of its own")
	}

	assert.True(t, sess.lock.locked, "kernel takes the lock of the runs")
	assert.True(t, sess.lock.released)
}

func TestKernelRefusesToStartWhileARunIsActive(t *testing.T) {
	t.Parallel()

	sess := newSession(t)
	sess.lock.err = &lock.HeldError{PID: 1234}
	sess.keys.silent = true

	code, stdout, _ := sess.run(t, commandKernel, "-y")
	assert.Equal(t, 1, code)
	assert.Equal(t, "==> another emergup run of this user is active: process 1234\n", stdout)
}

func TestKernelPretendShowsItsHooksAndRunsNothing(t *testing.T) {
	t.Parallel()

	for _, option := range []string{optionPretend, "-p"} {
		t.Run(option, func(t *testing.T) {
			t.Parallel()

			sess := newKernelSession(t)
			sess.lock.err = &lock.HeldError{PID: 1234}
			sess.keys.silent = true

			code, stdout, stderr := sess.run(t, commandKernel, option)
			assert.Equal(t, 0, code, "a pretend takes no lock")
			assert.Empty(t, stderr)
			assert.Equal(t, "    hook backup (before the run): /usr/local/bin/backup\n"+
				"==> [1/8] sources: update the kernel sources\n"+
				"    emerge --verbose --update --oneshot --pretend --color=n "+
				"sys-kernel/gentoo-sources sys-kernel/linux-headers\n"+
				"    then, once confirmed: emerge --verbose --update --oneshot --color=n "+
				"sys-kernel/gentoo-sources sys-kernel/linux-headers\n"+
				"==> [2/8] select: choose the tree to build\n"+
				"    no installed tree is newer than the running kernel, 6.12.5-gentoo: the run would end here\n"+
				"==> [3/8] backup: save what the revert needs\n"+
				"    would save, as root, in /var/lib/emergup/kernel-backups/2026-11-24T10-00-00: "+
				"the running kernel's configuration, from /boot/config-6.12.5-gentoo, and the record of the upgrade\n"+
				"==> [4/8] configure: configure the new kernel\n"+
				"    would copy the running kernel's configuration, from /boot/config-6.12.5-gentoo, into the chosen "+
				"tree, unless the tree has one, then run in the tree, as root: make olddefconfig\n"+
				"    then would ask whether to build with it\n"+
				"==> [5/8] build: build the new kernel\n"+
				"    would run in the chosen tree, as root: make -j6\n"+
				"==> [6/8] modules: install the new kernel's modules\n"+
				"    would run in the chosen tree, as root: make modules_install\n"+
				"    no package has modules for the running kernel, 6.12.5-gentoo: nothing to rebuild\n"+
				"==> [7/8] install: install the new kernel\n"+
				"    would list, as root, the files under /boot into the upgrade's backup\n"+
				"    would run in the chosen tree, as root: make install\n"+
				"==> [8/8] initramfs: check the new kernel's initramfs\n"+
				"    the running kernel has no initramfs, /boot/initramfs-6.12.5-gentoo.img: "+
				"the new kernel would need none\n"+
				"    hook notify (after the run): /usr/local/bin/notify kernel\n", stdout)
			assert.Len(t, sess.runner.Commands(), 5,
				"the queries that find the running kernel, MAKEOPTS and the packages with modules")
			assert.Empty(t, asRoot(sess.runner.Commands()), "nothing as root")
			assert.False(t, sess.runs.created, "no run directory")
		})
	}
}

func TestKernelUsageErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		args []string
		want string
	}{
		{"an unknown option", []string{commandKernel, "--force-sync"}, `emergup kernel: unknown option "--force-sync"`},
		{"an argument", []string{commandKernel, "6.12"}, `emergup kernel: unexpected argument "6.12"`},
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

func TestKernelRefusesADistributionKernel(t *testing.T) {
	t.Parallel()

	for _, option := range []string{optionYes, optionPretend} {
		t.Run(option, func(t *testing.T) {
			t.Parallel()

			sess := newKernelSession(t)
			sess.root = kernelRoot(kernelHooksConfig, "kernel-build kernel-install\n")
			sess.keys.silent = true

			code, stdout, stderr := sess.run(t, commandKernel, option)
			assert.Equal(t, 1, code)
			assert.Empty(t, stderr)
			assert.True(t, strings.HasPrefix(stdout, "==> the running kernel, 6.12.5-gentoo, comes from "+
				kernelPackage+", a distribution kernel, which emergup run updates with the other packages: "+
				"emergup kernel upgrades a kernel built from sources\n"), stdout)
			assert.Empty(t, hookCommands(sess.runner.Commands()), "no hook runs")
			assert.Empty(t, asRoot(sess.runner.Commands()), "nothing as root")
			assert.NotContains(t, stdout, "sources:", "no step runs")
		})
	}
}

func TestKernelEndsWhenItCannotFindTheRunningKernel(t *testing.T) {
	t.Parallel()

	sess := newKernelSession(t)
	sess.runner.codes = map[string]int{kindUname: 1}
	sess.keys.silent = true

	code, stdout, _ := sess.run(t, commandKernel, optionYes)
	assert.Equal(t, 1, code)
	assert.Equal(t, "==> could not find the running kernel's release: uname exited with status 1\n"+logLine, stdout)
	assert.Empty(t, hookCommands(sess.runner.Commands()), "no hook runs")
}

// upgradeRoot returns a kernelRoot with a newer tree, 6.12.8-gentoo,
// configured by an earlier attempt and built, and an initramfs for each
// kernel, as installkernel would have made the new one.
func upgradeRoot() fstest.MapFS {
	root := kernelRoot(kernelHooksConfig, "kernel-2\n")
	root["usr/src/linux-6.12.5-gentoo/Makefile"] = &fstest.MapFile{Data: []byte("all:\n")}
	root["usr/src/linux-6.12.8-gentoo/Makefile"] = &fstest.MapFile{Data: []byte("all:\n")}
	root["usr/src/linux-6.12.8-gentoo/.config"] = &fstest.MapFile{Data: []byte("CONFIG_64BIT=y\nCONFIG_NEW=m\n")}
	root["usr/src/linux-6.12.8-gentoo/include/config/kernel.release"] = &fstest.MapFile{Data: []byte("6.12.8-gentoo\n")}
	root["var/db/pkg/sys-kernel/gentoo-sources-6.12.8/SLOT"] = &fstest.MapFile{Data: []byte("6.12.8\n")}
	root["boot/initramfs-6.12.5-gentoo.img"] = &fstest.MapFile{Data: []byte("running image")}
	root["boot/initramfs-6.12.8-gentoo.img"] = &fstest.MapFile{Data: []byte("new image")}

	return root
}

// TestKernelUpgradesUnderYes checks that --yes selects the newest tree,
// backs the running kernel up, configures the new one, a configuration of
// an earlier attempt kept, builds and installs it and checks its
// initramfs, listing the new options at the end.
func TestKernelUpgradesUnderYes(t *testing.T) {
	t.Parallel()

	sess := newKernelSession(t)
	sess.root = upgradeRoot()
	sess.runner.outputs[kindOwners] = kernelPackage + "\n\t" + kernelTree + "\n" +
		"sys-kernel/gentoo-sources-6.12.8\n\t/usr/src/linux-6.12.8-gentoo\n"
	sess.keys.silent = true

	code, stdout, stderr := sess.run(t, commandKernel, optionYes)
	assert.Equal(t, 0, code)
	assert.Empty(t, stderr)
	assert.Contains(t, stdout, "==> [2/8] select: choose the tree to build\n"+
		"==> 1 installed tree is newer than the running kernel, 6.12.5-gentoo\n"+
		"==> Select the newest, linux-6.12.8-gentoo? [Y/l/a/?] select it (--yes)\n")

	backup := "/var/lib/emergup/kernel-backups/2026-11-24T10-00-00"
	assert.Contains(t, stdout, "==> [3/8] backup: save what the revert needs\n"+
		"==> Run this step? [Y/s/a/?] run the step (--yes)\n"+
		"==> the running kernel's configuration and the record of the upgrade are in "+backup+"\n")
	assert.Contains(t, stdout, "==> [4/8] configure: configure the new kernel\n"+
		"==> linux-6.12.8-gentoo already has a configuration, from an earlier attempt: keep it? [Y/r/a/?] "+
		"keep it (--yes)\n")
	assert.Contains(t, stdout, "    configure  succeeded")
	assert.Contains(t, stdout, "==> [5/8] build: build the new kernel\n"+
		"==> Run this step? [Y/s/a/?] run the step (--yes)\n==> the release built is 6.12.8-gentoo\n")
	assert.Contains(t, stdout, "==> [6/8] modules: install the new kernel's modules\n"+
		"==> Run this step? [Y/s/a/?] run the step (--yes)\n"+
		"==> no package has modules for the running kernel, 6.12.5-gentoo: nothing to rebuild\n")
	assert.Contains(t, stdout, "==> [7/8] install: install the new kernel\n"+
		"==> Run this step? [Y/s/a/?] run the step (--yes)\n"+
		"==> the files under /boot are listed in "+backup+"/files-before-install\n"+
		"==> the new kernel, 6.12.8-gentoo, is installed\n")
	assert.Contains(t, stdout, "==> [8/8] initramfs: check the new kernel's initramfs\n"+
		"==> Run this step? [Y/s/a/?] run the step (--yes)\n"+
		"==> the new kernel's initramfs is /boot/initramfs-6.12.8-gentoo.img\n")
	assert.Contains(t, stdout, "==> 1 new option of linux-6.12.8-gentoo took the kernel's default:\n"+
		"    CONFIG_NEW=m\n", "the new options listed at the end")

	var elevated [][]string

	for _, command := range asRoot(sess.runner.Commands()) {
		if command.Args[1] != "-v" {
			elevated = append(elevated, command.Args)
		}
	}

	assert.Equal(t, [][]string{
		{sudo, "eselect", "kernel", "set", "linux-6.12.8-gentoo"},
		{sudo, "mkdir", "--parents", "--mode=0700", backup},
		savedAsRoot(backup + "/config"),
		savedAsRoot(backup + "/upgrade.toml"),
		{sudo, makeProgram, "olddefconfig"},
		{sudo, makeProgram, "-j6"},
		savedAsRoot(backup + "/upgrade.toml"),
		{sudo, makeProgram, "modules_install"},
		{sudo, "find", "/boot"},
		savedAsRoot(backup + "/files-before-install"),
		{sudo, makeProgram, "install"},
	}, elevated, "the backup after the tree is selected, the configuration, the build, the release recorded, "+
		"the modules, the files listed before the install")
}
