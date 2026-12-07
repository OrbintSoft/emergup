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
	kindOwners     = "qfile --verbose"
	kernelEclasses = "var/db/pkg/" + kernelPackage + "/INHERITED"
	makeProgram    = "make"
)

// newKernelSession returns a session, with the kernel hooks of
// kernelHooksConfig, whose running kernel was built from the sources of
// gentoo-sources, and whose user has qfile, which finds the packages that
// own files.
func newKernelSession(t *testing.T) *session {
	t.Helper()

	sess := newSession(t)
	sess.system.programs = append(sess.system.programs, "qfile")
	sess.root = kernelRoot("kernel-2\n")
	sess.runner.outputs[kindUname] = kernelRelease + "\n"
	sess.runner.outputs[kindOwners] = kernelPackage + ": " + kernelTree + "\n"
	sess.runner.outputs["portageq envvar"] = "-j6\n"

	return sess
}

// kernelRoot returns a root file system with the configuration file
// kernelHooksConfig, whose running kernel was built from the tree of a package that
// inherits eclasses, with its configuration in /boot, and that boots with
// GRUB, whose grub-mkconfig is where root's programs are.
func kernelRoot(eclasses string) fstest.MapFS {
	return fstest.MapFS{
		configFile:                              {Data: []byte(kernelHooksConfig)},
		"lib/modules/6.12.5-gentoo/build":       {Data: []byte(kernelTree), Mode: fs.ModeSymlink},
		kernelEclasses:                          {Data: []byte(eclasses)},
		"var/db/pkg/" + kernelPackage + "/SLOT": {Data: []byte("6.12.5\n")},
		"boot/config-6.12.5-gentoo":             {Data: []byte("CONFIG_64BIT=y\n")},
		sbinGrubMkconfig:                        {Data: []byte("#!/bin/sh\n"), Mode: 0o755},
		strings.TrimPrefix(grubConfig, "/"):     {Data: []byte("menuentry\n")},
	}
}

// sbinGrubMkconfig is where Gentoo installs grub-mkconfig.
const sbinGrubMkconfig = "usr/sbin/grub-mkconfig"

// grubConfig is GRUB's configuration, which the bootloader step makes and
// searches by default.
const grubConfig = "/boot/grub/grub.cfg"

// grepProgram searches the bootloader's files, and recursiveFlag makes it
// search the files under a directory.
const (
	grepProgram   = "grep"
	recursiveFlag = "--recursive"
)

// namingAsRoot returns the command line that lists, as root, the files of
// GRUB's configuration that name the release whose regular expression is
// release, and namingKind its kind, for portage.
func namingAsRoot(release string) []string {
	return []string{
		sudo, grepProgram, recursiveFlag, "--files-with-matches", "--extended-regexp", "--regexp=" + releaseAlone(release),
		"--", grubConfig,
	}
}

// namingKind is the kind, for portage, of the command line of namingAsRoot.
func namingKind(release string) string {
	return sudo + " grep " + releaseAlone(release)
}

// releaseAlone is the regular expression of grep that matches the release
// whose own regular expression is release alone: neither a letter, a digit
// nor a dot before it, nor a letter, a digit, '-', '_' or '+' after it.
func releaseAlone(release string) string {
	return "(^|[^[:alnum:].])" + release + "($|[^[:alnum:]_+-])"
}

// menuAsRoot returns the command line that reads, as root, GRUB's menu in
// file: the titles of its entries and the kernels it boots alone, as
// grubMenu matches them.
func menuAsRoot(file string) []string {
	return []string{
		sudo, grepProgram, recursiveFlag, "--no-filename", "--only-matching", "--binary-files=without-match",
		"--extended-regexp", "--regexp=" + grubMenu, "--", file,
	}
}

// grubMenu is the regular expression of grep that matches, in GRUB's
// configuration, the start of an entry up to its title, and of a line that
// boots a kernel up to the kernel's file.
const grubMenu = `^[[:space:]]*((menuentry|submenu)[[:space:]]+('([^']|'\\'')*'|"([^"\\]|\\.)*"|` +
	`[^[:space:]{;'"]+)|linux(16|efi)?[[:space:]]+[^[:space:]]+)`

// grepAsRoot returns the command line that lists, as root, the files of
// GRUB's configuration that hold text.
func grepAsRoot(text string) []string {
	return []string{
		sudo, grepProgram, recursiveFlag, "--files-with-matches", "--fixed-strings", "--regexp=" + text, "--", grubConfig,
	}
}

// madeAsRoot returns the command line that makes the directory dir, as
// root, for root alone.
func madeAsRoot(dir string) []string {
	return []string{sudo, "mkdir", "--parents", "--mode=0700", dir}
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

// kernelPretended is what `emergup kernel --pretend` says on the system of
// newKernelSession.
const kernelPretended = "    hook backup (before the run): /usr/local/bin/backup\n" +
	"==> [1/10] sources: update the kernel sources\n" +
	"    emerge --verbose --update --oneshot --pretend --color=n " +
	"sys-kernel/gentoo-sources sys-kernel/linux-headers\n" +
	"    then, once confirmed: emerge --verbose --update --oneshot --color=n " +
	"sys-kernel/gentoo-sources sys-kernel/linux-headers\n" +
	"==> [2/10] select: choose the tree to build\n" +
	"    no installed tree is newer than the running kernel, 6.12.5-gentoo: the run would end here\n" +
	"==> [3/10] backup: save what the revert needs\n" +
	"    would save, as root, in /var/lib/emergup/kernel-backups/2026-11-24T10-00-00: " +
	"the running kernel's configuration, from /boot/config-6.12.5-gentoo, and the record of the upgrade\n" +
	"==> [4/10] configure: configure the new kernel\n" +
	"    would copy the running kernel's configuration, from /boot/config-6.12.5-gentoo, into the chosen " +
	"tree, unless the tree has one, then run in the tree, as root: make olddefconfig\n" +
	"    then would ask whether to build with it\n" +
	"==> [5/10] build: build the new kernel\n" +
	"    would run in the chosen tree, as root: make -j6\n" +
	"==> [6/10] modules: install the new kernel's modules\n" +
	"    would run in the chosen tree, as root: make modules_install\n" +
	"    no package has modules for the running kernel, 6.12.5-gentoo: nothing to rebuild\n" +
	"==> [7/10] install: install the new kernel\n" +
	"    would list, as root, the files under /boot into the upgrade's backup\n" +
	"    would save, as root, the bootloader's files of /boot/grub/grub.cfg that are there into " +
	"the upgrade's backup; if it fails, would put them back at the end of the run, and, if initramfs, " +
	"bootloader or clean fails, would ask whether to: --yes would after initramfs or bootloader, not after " +
	"clean\n" +
	"    would run in the chosen tree, as root: make install\n" +
	"==> [8/10] initramfs: check the new kernel's initramfs, or make it with dracut\n" +
	"    the running kernel has no initramfs, /boot/initramfs-6.12.5-gentoo.img: " +
	"the new kernel would need none\n" +
	"==> [9/10] bootloader: update the bootloader's configuration\n" +
	"    would run, as root: grub-mkconfig -o /boot/grub/grub.cfg\n" +
	"    then would compare, as root, the titles of the entries of GRUB's menu with those of the copy " +
	"install saves, and ask when entries that are not a kernel's changed\n" +
	"    then would check, as root, that one of /boot/grub/grub.cfg names the new kernel's release, " +
	"and its initramfs when it has one, and the running kernel's release\n" +
	"==> [10/10] clean: clean up the older kernels\n" +
	"    would keep 3 of the kernels installed in /lib/modules: the new one, the running one, 6.12.5-gentoo, " +
	"and the newest older one\n" +
	"    would keep their trees in the world set, as root: emerge --noreplace <package>:<slot>..., " +
	"and take out those of the other trees older than the new kernel, built or not: emerge --deselect " +
	"<package>:<slot>...\n" +
	"    then would show what emerge --depclean --deselect=n --pretend --color=n <package>:<slot>... " +
	"would remove, and ask; once confirmed, as root: emerge --depclean --deselect=n --color=n " +
	"<package>:<slot>...\n" +
	"    then would list what is left of the kernels not kept, in /lib/modules, /boot and their trees, " +
	"but what a package owns, and ask; once confirmed, as root: rm --recursive --one-file-system -- <file>...\n" +
	"    then, once kernels are removed or a removal failed, would run again, as root: grub-mkconfig -o " +
	"/boot/grub/grub.cfg, say how GRUB's menu changed, and check, as root, that one of /boot/grub/grub.cfg " +
	"names the kernels kept and none of those removed\n" +
	"    would not run once install or a later step failed\n" +
	"    hook notify (after the run): /usr/local/bin/notify kernel\n"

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
			assert.Equal(t, kernelPretended, stdout)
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
			sess.root = kernelRoot("kernel-build kernel-install\n")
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

func TestKernelRefusesABootloaderThatIsNotSetUp(t *testing.T) {
	t.Parallel()

	for _, option := range []string{optionYes, optionPretend} {
		t.Run(option, func(t *testing.T) {
			t.Parallel()

			root := kernelRoot("kernel-2\n")
			delete(root, sbinGrubMkconfig)

			sess := newKernelSession(t)
			sess.root = root
			sess.keys.silent = true

			code, stdout, stderr := sess.run(t, commandKernel, option)
			assert.Equal(t, 1, code)
			assert.Empty(t, stderr)
			assert.True(t, strings.HasPrefix(stdout, "==> the bootloader's command, grub-mkconfig, is not installed: "+
				"set up [kernel.steps.bootloader] for the system's bootloader, or turn the step off\n"), stdout)
			assert.Empty(t, hookCommands(sess.runner.Commands()), "no hook runs")
			assert.Empty(t, asRoot(sess.runner.Commands()), "nothing as root")
			assert.NotContains(t, stdout, "sources:", "no step runs")
		})
	}
}

func TestKernelRefusesAnInitramfsThatNothingWouldMake(t *testing.T) {
	t.Parallel()

	for _, option := range []string{optionYes, optionPretend} {
		t.Run(option, func(t *testing.T) {
			t.Parallel()

			root := upgradeRoot()
			delete(root, sbinDracut)
			root["var/db/pkg/sys-kernel/installkernel-70/USE"] = &fstest.MapFile{Data: []byte("amd64 grub\n")}

			sess := newKernelSession(t)
			sess.root = root
			sess.keys.silent = true

			code, stdout, stderr := sess.run(t, commandKernel, option)
			assert.Equal(t, 1, code)
			assert.Empty(t, stderr)
			assert.True(t, strings.HasPrefix(stdout, "==> nothing would make the new kernel's initramfs, which it "+
				"needs, as the running kernel has one, /boot/initramfs-6.12.5-gentoo.img: neither dracut nor "+
				"sys-kernel/installkernel with USE dracut or ugrd is installed: install dracut, turn on the USE flag "+
				"dracut or ugrd of sys-kernel/installkernel, or set the command of [kernel.steps.initramfs]\n"), stdout)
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
// configured by an earlier attempt and built, an initramfs for each
// kernel, as installkernel would have made the new one, and dracut where
// root's programs are.
func upgradeRoot() fstest.MapFS {
	root := kernelRoot("kernel-2\n")
	root["usr/src/linux-6.12.5-gentoo/Makefile"] = &fstest.MapFile{Data: []byte("all:\n")}
	root["usr/src/linux-6.12.8-gentoo/Makefile"] = &fstest.MapFile{Data: []byte("all:\n")}
	root["usr/src/linux-6.12.8-gentoo/.config"] = &fstest.MapFile{Data: []byte("CONFIG_64BIT=y\nCONFIG_NEW=m\n")}
	root["usr/src/linux-6.12.8-gentoo/include/config/kernel.release"] = &fstest.MapFile{Data: []byte("6.12.8-gentoo\n")}
	root["var/db/pkg/sys-kernel/gentoo-sources-6.12.8/SLOT"] = &fstest.MapFile{Data: []byte("6.12.8\n")}
	root["boot/initramfs-6.12.5-gentoo.img"] = &fstest.MapFile{Data: []byte("running image")}
	root["boot/initramfs-6.12.8-gentoo.img"] = &fstest.MapFile{Data: []byte("new image")}
	root[sbinDracut] = &fstest.MapFile{Data: []byte("#!/bin/sh\n"), Mode: 0o755}

	return root
}

// sbinDracut is where Gentoo installs dracut.
const sbinDracut = "usr/sbin/dracut"

// TestKernelUpgradesUnderYes checks that --yes selects the newest tree,
// backs the running kernel up, configures the new one, a configuration of
// an earlier attempt kept, builds and installs it, checks its initramfs,
// updates the bootloader's configuration and keeps the two kernels' trees
// in the world set, listing the new options at the end.
func TestKernelUpgradesUnderYes(t *testing.T) {
	t.Parallel()

	sess := newKernelSession(t)
	sess.root = upgradeRoot()
	sess.runner.outputs[kindOwners] = kernelPackage + ": " + kernelTree + "\n" +
		"sys-kernel/gentoo-sources-6.12.8: /usr/src/linux-6.12.8-gentoo\n"
	sess.runner.outputs[namingKind(`6\.12\.8-gentoo`)] = grubConfig + "\n"
	sess.runner.outputs[namingKind(`6\.12\.5-gentoo`)] = grubConfig + "\n"
	sess.runner.outputs["sudo grep"] = grubConfig + "\n"
	sess.keys.silent = true

	code, stdout, stderr := sess.run(t, commandKernel, optionYes)
	assert.Equal(t, 0, code)
	assert.Empty(t, stderr)
	assert.Contains(t, stdout, "==> [2/10] select: choose the tree to build\n"+
		"==> 1 installed tree is newer than the running kernel, 6.12.5-gentoo\n"+
		"==> Select the newest, linux-6.12.8-gentoo? [Y/l/a/?] select it (--yes)\n")

	backup := "/var/lib/emergup/kernel-backups/2026-11-24T10-00-00"
	assert.Contains(t, stdout, "==> [3/10] backup: save what the revert needs\n"+
		"==> Run this step? [Y/s/a/?] run the step (--yes)\n"+
		"==> the running kernel's configuration and the record of the upgrade are in "+backup+"\n")
	assert.Contains(t, stdout, "==> [4/10] configure: configure the new kernel\n"+
		"==> linux-6.12.8-gentoo already has a configuration, from an earlier attempt: keep it? [Y/r/a/?] "+
		"keep it (--yes)\n")
	assert.Contains(t, stdout, "    configure   succeeded")
	assert.Contains(t, stdout, "==> [5/10] build: build the new kernel\n"+
		"==> Run this step? [Y/s/a/?] run the step (--yes)\n==> the release built is 6.12.8-gentoo\n")
	assert.Contains(t, stdout, "==> [6/10] modules: install the new kernel's modules\n"+
		"==> Run this step? [Y/s/a/?] run the step (--yes)\n"+
		"==> no package has modules for the running kernel, 6.12.5-gentoo: nothing to rebuild\n")
	assert.Contains(t, stdout, "==> [7/10] install: install the new kernel\n"+
		"==> Run this step? [Y/s/a/?] run the step (--yes)\n"+
		"==> the files under /boot are listed in "+backup+"/files-before-install\n"+
		"==> the bootloader's files are saved in "+backup+"/bootloader: "+grubConfig+"\n"+
		"==> the new kernel, 6.12.8-gentoo, is installed\n")
	assert.Contains(t, stdout, "==> [8/10] initramfs: check the new kernel's initramfs, or make it with dracut\n"+
		"==> Run this step? [Y/s/a/?] run the step (--yes)\n"+
		"==> the new kernel's initramfs is /boot/initramfs-6.12.8-gentoo.img\n")
	assert.Contains(t, stdout, "==> [9/10] bootloader: update the bootloader's configuration\n"+
		"==> Run this step? [Y/s/a/?] run the step (--yes)\n"+
		"==> the bootloader's configuration names the new kernel, 6.12.8-gentoo, and its initramfs, "+
		"initramfs-6.12.8-gentoo.img: "+grubConfig+"\n"+
		"==> the bootloader's configuration names the running kernel too, "+kernelRelease+": "+grubConfig+"\n")
	assert.Contains(t, stdout, "==> [10/10] clean: clean up the older kernels\n"+
		"==> Run this step? [Y/s/a/?] run the step (--yes)\n"+
		"==> the trees kept in the world set: sys-kernel/gentoo-sources:6.12.8, sys-kernel/gentoo-sources:6.12.5\n"+
		"==> no other tree is older than the new kernel: nothing to take out of the world set\n"+
		"==> nothing is left of the kernels not kept\n")
	assert.Contains(t, stdout, "==> 1 new option of linux-6.12.8-gentoo took the kernel's default:\n"+
		"    CONFIG_NEW=m\n"+
		"==> reboot to boot the new kernel, 6.12.8-gentoo: emergup never reboots\n"+
		"    if it does not boot, boot the old one, "+kernelRelease+", and run emergup kernel revert\n"+
		"==> The run finished in ", "the new options listed at the end, then how to go on")

	assert.Equal(t, upgradeElevated(backup), elevatedArgs(sess.runner.Commands()),
		"the backup after the tree is selected, the configuration, the build, the release recorded, "+
			"the modules, the files listed and the bootloader's saved before the install, its configuration and search")
}

// elevatedArgs returns the command lines of the commands run as root, but
// for sudo's authentication.
func elevatedArgs(commands []runner.Command) [][]string {
	var elevated [][]string

	for _, command := range asRoot(commands) {
		if command.Args[1] != "-v" {
			elevated = append(elevated, command.Args)
		}
	}

	return elevated
}

// upgradeElevated returns the command lines that an upgrade under --yes
// runs as root, its backup in backup.
func upgradeElevated(backup string) [][]string {
	return [][]string{
		{sudo, "eselect", "kernel", "set", "linux-6.12.8-gentoo"},
		madeAsRoot(backup),
		savedAsRoot(backup + "/config"),
		savedAsRoot(backup + "/upgrade.toml"),
		{sudo, makeProgram, "olddefconfig"},
		{sudo, makeProgram, "-j6"},
		savedAsRoot(backup + "/upgrade.toml"),
		{sudo, makeProgram, "modules_install"},
		{sudo, "find", "/boot"},
		savedAsRoot(backup + "/files-before-install"),
		madeAsRoot(backup + "/bootloader"),
		{sudo, "cp", "--archive", "--parents", "--", grubConfig, backup + "/bootloader"},
		{sudo, makeProgram, "install"},
		{sudo, "grub-mkconfig", "-o", grubConfig},
		menuAsRoot(backup + "/bootloader" + grubConfig),
		menuAsRoot(grubConfig),
		namingAsRoot(`6\.12\.8-gentoo`),
		grepAsRoot("initramfs-6.12.8-gentoo.img"),
		namingAsRoot(`6\.12\.5-gentoo`),
		{sudo, "emerge", "--noreplace", "sys-kernel/gentoo-sources:6.12.8", "sys-kernel/gentoo-sources:6.12.5"},
	}
}

// TestKernelPutsTheBootloadersFilesBackAfterAFailure checks that, once a
// step after the install failed, the bootloader's files saved before the
// install are put back, root to root, before the hooks after the run.
// TestKernelExplainsWhatIsNewInTheNewestTree checks that, with the AI on,
// select's question offers to explain what is new in the newest tree, and
// that the AI, run as the invoking user, is sent the two kernels, the
// ebuilds of their packages and the options set in the running
// configuration.
func TestKernelExplainsWhatIsNewInTheNewestTree(t *testing.T) {
	t.Parallel()

	sess := newKernelSession(t)
	sess.keys.keys = []rune{'e', 'y', 'a'}
	root := upgradeRoot()
	root[configFile] = &fstest.MapFile{Data: []byte(kernelHooksConfig + withAI)}
	root["var/db/pkg/"+kernelPackage+"/gentoo-sources-6.12.5.ebuild"] = &fstest.MapFile{
		Data: []byte("K_GENPATCHES_VER=\"6\"\n"),
	}
	root["var/db/pkg/sys-kernel/gentoo-sources-6.12.8/gentoo-sources-6.12.8.ebuild"] = &fstest.MapFile{
		Data: []byte("K_GENPATCHES_VER=\"9\"\n"),
	}
	sess.root = root
	sess.runner.outputs[kindOwners] = kernelPackage + ": " + kernelTree + "\n" +
		"sys-kernel/gentoo-sources-6.12.8: /usr/src/linux-6.12.8-gentoo\n"
	sess.runner.outputs["emerge --version"] = emergeVersion + "\n"

	_, stdout, stderr := sess.run(t, commandKernel)
	assert.Empty(t, stderr)
	assert.Contains(t, stdout, "==> 1 installed tree is newer than the running kernel, 6.12.5-gentoo\n"+
		"==> Select the newest, linux-6.12.8-gentoo? [Y/l/a/e/?] explain what is new in "+
		"linux-6.12.8-gentoo\n==> To send to ask-ai:\n")
	assert.Contains(t, stdout, "==> Send them to ask-ai? [Y/v/p/i/n/?] send them\n==> The answer of ask-ai:\n"+
		"==> Select the newest, linux-6.12.8-gentoo? [Y/l/a/e/?] abort the run\n")

	command, input := askedAI(t, sess)
	assert.False(t, command.Root, "the AI runs as the invoking user")
	assert.Contains(t, input, "what is\nnew from the running release to the newest one")
	assert.Contains(t, input, "\n## The running kernel\n\nRelease:  "+kernelRelease+"\nTree:     "+kernelTree+
		"\nPackage:  "+kernelPackage+"\n\n## The newest tree\n\nTree:     /usr/src/linux-6.12.8-gentoo\n"+
		"Version:  6.12.8\nPackage:  sys-kernel/gentoo-sources-6.12.8\n\n"+
		"## The ebuild of "+kernelPackage+"\n\nK_GENPATCHES_VER=\"6\"\n\n"+
		"## The ebuild of sys-kernel/gentoo-sources-6.12.8\n\nK_GENPATCHES_VER=\"9\"\n\n"+
		"## The options set in the running configuration, /boot/config-"+kernelRelease+"\n\nCONFIG_64BIT=y\n\n"+
		"## The system (emerge --version)\n\n"+emergeVersion+"\n")
}

func TestKernelPutsTheBootloadersFilesBackAfterAFailure(t *testing.T) {
	t.Parallel()

	root := upgradeRoot()
	delete(root, "boot/initramfs-6.12.8-gentoo.img")

	sess := newKernelSession(t)
	sess.root = root
	sess.runner.outputs[kindOwners] = kernelPackage + ": " + kernelTree + "\n" +
		"sys-kernel/gentoo-sources-6.12.8: /usr/src/linux-6.12.8-gentoo\n"

	saved := "/var/lib/emergup/kernel-backups/2026-11-24T10-00-00/bootloader" + grubConfig
	sess.runner.outputs["sudo find"] = "f " + saved + "\n"
	sess.keys.silent = true

	code, stdout, stderr := sess.run(t, commandKernel, optionYes)
	assert.Equal(t, 1, code)
	assert.Empty(t, stderr)

	putBack := "==> the bootloader's files saved before the install are put back, so that the old kernel, " +
		"6.12.5-gentoo, boots: " + grubConfig + "; once the failure is fixed, run emergup kernel again\n"

	assert.Contains(t, stdout, "==> the install has not made the new kernel's initramfs, "+
		"/boot/initramfs-6.12.8-gentoo.img: dracut makes it\n", "dracut makes none")
	assert.Contains(t, stdout, "==> initramfs failed after <1s: the new kernel has no initramfs, "+
		"/boot/initramfs-6.12.8-gentoo.img\n==> initramfs failed once the new kernel was installed: the bootloader's "+
		"files saved before the install, "+grubConfig+", can be put back, so that the old kernel, 6.12.5-gentoo, "+
		"boots\n==> Put them back? [Y/s/?] put them back (--yes)\n"+putBack+
		"==> hook notify (after the run): /usr/local/bin/notify kernel\n")
	assert.NotContains(t, stdout, "reboot", "the old kernel boots")

	elevated := elevatedArgs(sess.runner.Commands())
	assert.Equal(t, [][]string{
		{sudo, "find", saved, "-maxdepth", "0", "-printf", "%y %p\n"},
		{sudo, "cp", "--archive", "--", saved, grubConfig},
	}, elevated[len(elevated)-2:], "the kind of the saved copy asked, then the copy put back, as root")
}

func TestKernelExplainsTheOptionsOfTheNewConfiguration(t *testing.T) {
	t.Parallel()

	sess := newKernelSession(t)
	// Enter at select, backup and the configuration kept; e and y at
	// configure's question, then a.
	sess.keys.keys = []rune{'\n', '\n', '\n', 'e', 'y', 'a'}
	root := upgradeRoot()
	root[configFile] = &fstest.MapFile{Data: []byte(kernelHooksConfig + withAI)}
	sess.root = root
	sess.runner.outputs[kindOwners] = kernelPackage + ": " + kernelTree + "\n" +
		"sys-kernel/gentoo-sources-6.12.8: /usr/src/linux-6.12.8-gentoo\n"
	sess.runner.outputs["emerge --version"] = emergeVersion + "\n"

	_, stdout, stderr := sess.run(t, commandKernel)
	assert.Empty(t, stderr)

	question := "==> Build with this configuration? [B/o/v/t/l/a/e/d/?] "
	assert.Contains(t, stdout, question+"explain the options of linux-6.12.8-gentoo\n==> To send to ask-ai:\n")
	assert.Contains(t, stdout, "==> Send them to ask-ai? [Y/v/p/i/h/n/?] send them\n==> The answer of ask-ai:\n"+
		question+"abort the run\n", "the hardware besides the packages and emerge --info")

	command, input := askedAI(t, sess)
	assert.False(t, command.Root, "the AI runs as the invoking user")
	assert.Contains(t, input, "- each new option: what it does")
	assert.Contains(t, input, "\n## The new tree\n\nTree:     /usr/src/linux-6.12.8-gentoo\n")
	assert.Contains(t, input, "\n## The options set in the new configuration, /usr/src/linux-6.12.8-gentoo/.config\n")
}
