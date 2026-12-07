// SPDX-License-Identifier: GPL-3.0-or-later

//go:build integration

package integration_test

import (
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The running kernel of the kernel tests, built from the sources of
// emergup-test/kernel-sources-6.12.5, which the image installs.
const (
	kernelRelease = "6.12.5-emergup"
	kernelTree    = "/usr/src/linux-6.12.5-emergup"
)

// The kernel command, the file in which the uname of the tests finds the
// release of the running kernel, and where the kernel backups go.
const (
	commandKernel = "kernel"
	releaseFile   = "/etc/emergup-test-release"
	kernelBackups = "/var/lib/emergup/kernel-backups"
	newConfig     = "/usr/src/linux-6.12.8-emergup/.config"
	newRelease    = "6.12.8-emergup"
)

// skipStep answers the question of a step that is not the test's: skip it.
const skipStep = "s\n"

// runKernel makes release the running kernel, built from the tree at tree:
// uname -r says release, the modules of release link to the tree, as make
// modules_install links them, its image is in /boot, and GRUB's menu boots
// it, as the image's grub-mkconfig writes the menu.
func (c *container) runKernel(release, tree string) {
	c.t.Helper()

	const uname = "/usr/local/bin/uname"

	c.install("testdata/uname-script/uname.sh", uname)
	c.root("chmod", "0755", uname)

	c.installText(release+"\n", releaseFile)

	c.root("mkdir", "-p", "/lib/modules/"+release)
	c.root("ln", "-s", tree, "/lib/modules/"+release+"/build")
	c.installText("the kernel "+release+"\n", "/boot/vmlinuz-"+release)
	c.root("grub-mkconfig", "-o", grubConfig)
}

// bootConfig is the configuration of the running kernel in /boot, which
// emergup reads when the kernel has none in /proc/config.gz, and
// runningConfig what withRunningConfig writes there.
const (
	bootConfig    = "/boot/config-" + kernelRelease
	runningConfig = "CONFIG_EMERGUP_TEST=y\n"
)

// runningImage is the running kernel's image in /boot, as runKernel puts
// it there.
const runningImage = "/boot/vmlinuz-" + kernelRelease

// withRunningConfig writes runningConfig into bootConfig, the running
// kernel's configuration when the kernel of the host has none in
// /proc/config.gz, which the containers see.
func (c *container) withRunningConfig() {
	c.t.Helper()

	c.root("mkdir", "-p", "/boot")
	c.installText(runningConfig, bootConfig)
}

// theRunningConfig returns the configuration of the running kernel, as
// emergup finds it: in /proc/config.gz when the container has it, in
// bootConfig otherwise; and where it found it.
func (c *container) theRunningConfig() (string, string) {
	c.t.Helper()

	if c.exists("/proc/config.gz") {
		return c.exec(root, "", "gzip", "--decompress", "--stdout", "/proc/config.gz").stdout, "/proc/config.gz"
	}

	return runningConfig, bootConfig
}

// withNewerSources publishes the kernel sources 6.12.7 and 6.12.8, newer
// than the running kernel's, and syncs them.
func (c *container) withNewerSources() {
	c.t.Helper()

	c.publishTree("snapshot-kernel")
	c.syncRepository()
}

// world returns the world set of the container.
func (c *container) world() string {
	c.t.Helper()

	got := c.exec(root, "", "cat", "/var/lib/portage/world")
	require.Equal(c.t, 0, got.code, "the world set cannot be read: %s", got.stderr)

	return got.stdout
}

// KRN-1: `emergup kernel` runs its own hooks, those of [kernel.hooks], as
// those of a run work, and not the hooks of `emergup run`; --pretend shows
// them, runs none and elevates nothing (KRN-13).
func TestKRN1_TheKernelRunsItsOwnHooks(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	ctr.runKernel(kernelRelease, kernelTree)
	ctr.installHook()
	ctr.dropIns("kernel-alone")
	ctr.dropIns("kernel-hooks")

	pretend := ctr.emergup(commandKernel, "--pretend")
	assert.Equal(t, 0, pretend.code, "the exit status, with the output:\n%s%s", pretend.stdout, pretend.stderr)
	assertInOrder(t, pretend.stdout,
		"    "+hookLine("backup", "before the run"), "==> [1/10] sources: update the kernel sources\n",
		"    emerge --verbose --update --oneshot --pretend --color=n emergup-test/kernel-sources\n",
		"==> [2/10] select: choose the tree to build\n",
		"    no installed tree is newer than the running kernel, 6.12.5-emergup: the run would end here\n",
		"    "+hookLine("chosen", "after select"), "==> [3/10] backup: save what the revert needs\n",
		"    "+hookLine("notify", "after the run"))
	assert.NotContains(t, pretend.stdout, "hook check", "the hooks of a run are not the kernel's")
	assert.Empty(t, ctr.hooksRan(), "a pretend runs no hook")

	got := ctr.emergup(commandKernel, "--yes")
	require.Equal(t, 0, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
	assert.Equal(t, []string{"backup before run", "chosen after select", "notify after run"}, places(ctr.hooksRan()),
		"the kernel's hooks, as the invoking user, not those of a run")
	assert.NotContains(t, got.stdout, "hook check")
}

// KRN-1: a distribution kernel, a package that inherits kernel-install, is
// not for `emergup kernel`: it says so and ends with status 1, before any
// hook or step, --pretend too.
func TestKRN1_ADistributionKernelIsRefused(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	ctr.installHook()
	ctr.dropIns("kernel-hooks")
	ctr.publishTree("snapshot-dist-kernel")
	ctr.syncRepository()
	ctr.root("emerge", "--quiet", "emergup-test/dist-kernel")
	ctr.runKernel("6.12.5-dist", "/usr/src/linux-6.12.5-dist")

	for _, option := range askingNothing() {
		got := ctr.emergup(commandKernel, option)
		assert.Equal(t, 1, got.code, "%s: the exit status, with the output:\n%s%s", option, got.stdout, got.stderr)
		assert.True(t, strings.HasPrefix(got.stdout, "==> the running kernel, 6.12.5-dist, comes from "+
			"emergup-test/dist-kernel-6.12.5, a distribution kernel, which emergup run updates with the other "+
			"packages: emergup kernel upgrades a kernel built from sources\n"), "%s:\n%s", option, got.stdout)
		assert.NotContains(t, got.stdout, "sources:", "%s: no step", option)
	}

	assert.Empty(t, ctr.hooksRan(), "no hook")
}

// KRN-2: sources updates the package of the running kernel's sources,
// which emergup finds from its tree, to its newest version, and the
// packages of the configuration, after a pretend and its question, and
// keeps them out of the world set.
func TestKRN2_SourcesUpdatesTheRunningKernelsPackage(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	ctr.runKernel(kernelRelease, kernelTree)
	ctr.dropIns("kernel-with-upgrade")
	ctr.publishTree("snapshot-updates")
	ctr.withNewerSources()

	world := ctr.world()

	got := ctr.emergupInput("\na\n", commandKernel)
	assert.Equal(t, 130, got.code, "aborted at select, with the output:\n%s%s", got.stdout, got.stderr)
	assertInOrder(t, got.stdout,
		"==> [1/10] sources: update the kernel sources\n",
		"emergup-test/kernel-sources-6.12.8", "==> Update these packages? [Y/s/a/?] update them\n",
		"==> [2/10] select: choose the tree to build\n",
		"==> 1 installed tree is newer than the running kernel, 6.12.5-emergup\n")
	assert.Contains(t, ctr.runLog(tester, got.stdout), " emerge --verbose --update --oneshot --pretend --color=n "+
		"emergup-test/kernel-sources emergup-test/upgrade\n", "the package of the running kernel, then the others")

	assert.True(t, ctr.exists("/usr/src/linux-6.12.8-emergup"), "the newest sources are installed")
	assert.False(t, ctr.exists("/usr/src/linux-6.12.7-emergup"), "only the newest")
	assert.Equal(t, "1.1", ctr.version("upgrade"), "the package of the configuration is updated too")
	assert.Equal(t, world, ctr.world(), "the world set is left as it was")
}

// KRN-3: select offers the newest of the installed trees newer than the
// running kernel, lists the installed trees, offers the other newer ones,
// and makes the chosen one the tree of eselect kernel, elevated. KRN-4:
// the backup, passed over at its question, saves nothing.
func TestKRN3_SelectMakesTheChosenTreeTheKernels(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	ctr.runKernel(kernelRelease, kernelTree)
	ctr.dropIns("kernel-alone")
	ctr.withNewerSources()
	ctr.root("emerge", "--quiet", "--oneshot",
		"=emergup-test/kernel-sources-6.12.7", "=emergup-test/kernel-sources-6.12.8")
	ctr.withRunningConfig()

	got := ctr.emergupInput("l\no\n2\n"+skipStep+"\n"+strings.Repeat(skipStep, 6), commandKernel)
	require.Equal(t, 0, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
	assertInOrder(t, got.stdout,
		"==> 2 installed trees are newer than the running kernel, 6.12.5-emergup\n",
		"==> Select the newest, linux-6.12.8-emergup? [Y/o/l/a/?] list the installed trees\n",
		"    linux-6.12.5-emergup  6.12.5  emergup-test/kernel-sources-6.12.5, running\n",
		"    linux-6.12.7-emergup  6.12.7  emergup-test/kernel-sources-6.12.7, newer\n",
		"    linux-6.12.8-emergup  6.12.8  emergup-test/kernel-sources-6.12.8, newer\n",
		"==> Select the newest, linux-6.12.8-emergup? [Y/o/l/a/?] choose another newer tree\n",
		"    2  linux-6.12.7-emergup  6.12.7  emergup-test/kernel-sources-6.12.7\n",
		"==> Which newer tree to select? [1/2/b/?] linux-6.12.7-emergup\n",
		"==> [3/10] backup: save what the revert needs\n", "==> Run this step? [Y/s/a/?] skip the step\n")

	link := ctr.exec(root, "", "readlink", "/usr/src/linux")
	assert.Equal(t, "linux-6.12.7-emergup\n", link.stdout, "the tree of eselect kernel")
	assert.Contains(t, ctr.runLog(tester, got.stdout), "sudo eselect kernel set linux-6.12.7-emergup\n")
	assert.False(t, ctr.exists(kernelBackups), "the backup was passed over")
}

// KRN-3: with tree = "eselect", select asks nothing and leaves eselect
// kernel as it is: the tree to build is the one its link names, and the run
// ends there when that tree is not newer than the running kernel.
func TestKRN3_WithTreeEselectTheTreeOfTheLinkIsBuilt(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	ctr.runKernel(kernelRelease, kernelTree)
	ctr.dropIns("kernel-eselect")
	ctr.withNewerSources()
	ctr.root("emerge", "--quiet", "--oneshot",
		"=emergup-test/kernel-sources-6.12.7", "=emergup-test/kernel-sources-6.12.8")
	ctr.root("eselect", "kernel", "set", "linux-6.12.7-emergup")
	ctr.withRunningConfig()

	got := ctr.emergupInput(skipStep+"\n"+strings.Repeat(skipStep, 6), commandKernel)
	require.Equal(t, 0, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
	assertInOrder(t, got.stdout,
		"==> [2/10] select: choose the tree to build\n",
		"==> the tree of eselect kernel, linux-6.12.7-emergup, is newer than the running kernel, 6.12.5-emergup\n",
		"==> select succeeded", "==> [3/10] backup: save what the revert needs\n")
	assert.NotContains(t, got.stdout, "Select the newest", "no question")
	assert.NotContains(t, ctr.runLog(tester, got.stdout), "eselect kernel set", "eselect kernel left as it is")

	ctr.root("eselect", "kernel", "set", "linux-6.12.5-emergup")

	ended := ctr.emergup(commandKernel, "--yes")
	require.Equal(t, 0, ended.code, "the exit status, with the output:\n%s%s", ended.stdout, ended.stderr)
	assert.Contains(t, ended.stdout, "==> select skipped: the tree of eselect kernel, linux-6.12.5-emergup, "+
		"is not newer than the running kernel, 6.12.5-emergup\n")
	assert.NotContains(t, ended.stdout, "backup:", "the run ends at select")
}

// KRN-4: the backup saves the running kernel's configuration, from
// /proc/config.gz when the kernel has it, or else from /boot, and the
// record of the upgrade, in a directory of the upgrade that only root can
// read.
func TestKRN4_BackupSavesTheRunningConfigurationAndTheRecordOfTheUpgrade(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	ctr.runKernel(kernelRelease, kernelTree)
	ctr.dropIns("kernel-alone")
	ctr.withNewerSources()
	ctr.withRunningConfig()

	got := ctr.emergup(commandKernel, "--yes")
	require.Equal(t, 0, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
	assertInOrder(t, got.stdout, "==> [3/10] backup: save what the revert needs\n",
		"==> the running kernel's configuration and the record of the upgrade are in "+kernelBackups+"/")

	dir := ctr.upgradeBackup()
	modes := ctr.exec(root, "", "stat", "--format=%a %U", dir, dir+"/config", dir+"/upgrade.toml")
	assert.Equal(t, "700 root\n600 root\n600 root\n", modes.stdout, "only root can read them")

	var record struct {
		Config  string            `toml:"config"`
		Running map[string]string `toml:"running"`
		New     map[string]string `toml:"new"`
	}

	require.NoError(t, toml.Unmarshal([]byte(ctr.exec(root, "", "cat", dir+"/upgrade.toml").stdout), &record))
	assert.Equal(t, map[string]string{
		"release": kernelRelease, "tree": kernelTree, "package": "emergup-test/kernel-sources-6.12.5", "slot": "6.12.5",
	}, record.Running)
	assert.Equal(t, map[string]string{
		"release": newRelease, "tree": "/usr/src/linux-6.12.8-emergup", "package": "emergup-test/kernel-sources-6.12.8",
		"slot": "6.12.8",
	}, record.New, "the release added by the build, after the backup")

	want, source := ctr.theRunningConfig()
	assert.Equal(t, source, record.Config, "the kernel's own configuration first")
	assert.Equal(t, want, ctr.exec(root, "", "cat", dir+"/config").stdout, "the running configuration")
	assert.Contains(t, ctr.runLog(tester, got.stdout), "sudo mkdir --parents --mode=0700 "+dir+"\n")
}

// KRN-3: with no installed tree newer than the running kernel, the run
// ends at select, saying so, and eselect kernel is left as it was.
func TestKRN3_WithoutANewerTreeTheRunEndsThere(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	ctr.runKernel(kernelRelease, kernelTree)
	ctr.dropIns("kernel-alone")

	got := ctr.emergup(commandKernel, "--yes")
	require.Equal(t, 0, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
	assert.Contains(t, got.stdout, "no installed tree is newer than the running kernel, 6.12.5-emergup")
	assert.False(t, ctr.exists("/usr/src/linux"), "no tree is selected")
}

// KRN-5, KRN-13: under --yes, configure copies the running kernel's
// configuration into the new tree, gives the new options their defaults
// with olddefconfig in the tree, as root, builds with it, and the summary
// lists the new options so taken.
func TestKRN5_ConfigureMakesTheConfigurationFromTheRunningKernels(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	ctr.runKernel(kernelRelease, kernelTree)
	ctr.dropIns("kernel-alone")
	ctr.withNewerSources()
	ctr.withRunningConfig()

	got := ctr.emergup(commandKernel, "--yes")
	require.Equal(t, 0, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
	assertInOrder(t, got.stdout, "==> [4/10] configure: configure the new kernel\n",
		"==> 1 new option, 0 removed and 0 changed, against the running kernel's configuration\n",
		"==> Build with this configuration? [B/o/v/t/l/a/?] build with it (--yes)\n",
		"==> 1 new option of linux-6.12.8-emergup took the kernel's default:\n    CONFIG_EMERGUP_NEW=y\n")

	want, _ := ctr.theRunningConfig()
	assert.Equal(t, want+"CONFIG_EMERGUP_NEW=y\n", ctr.exec(root, "", "cat", newConfig).stdout,
		"the running configuration, with the new option")
	assert.Equal(t, "644 root\n", ctr.exec(root, "", "stat", "--format=%a %U", newConfig).stdout)
	assert.Contains(t, ctr.runLog(tester, got.stdout), "sudo make olddefconfig\n")
}

// KRN-5: configure keeps the configuration of an earlier attempt, shows
// the differences as the invoking user, opens the configuration tool and
// counts the options again, lists the files of the tree; another run
// starts again from the running kernel's configuration.
func TestKRN5_ConfigureAsksWhatToDoWithTheConfiguration(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	ctr.runKernel(kernelRelease, kernelTree)
	ctr.dropIns("kernel-alone")
	ctr.withNewerSources()
	ctr.withRunningConfig()
	ctr.root("emerge", "--quiet", "--oneshot", "=emergup-test/kernel-sources-6.12.8")

	ctr.installText("CONFIG_EMERGUP_KEPT=y\n", newConfig)

	got := ctr.emergupInput("\ns\n\nv\nt\nl\n\n"+strings.Repeat(skipStep, 6), commandKernel)
	require.Equal(t, 0, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
	assertInOrder(t, got.stdout,
		"==> linux-6.12.8-emergup already has a configuration, from an earlier attempt: keep it? [Y/r/a/?] keep it\n",
		"==> 2 new options, ", "view the differences\n", "+CONFIG_EMERGUP_KEPT=y\n",
		"open the configuration tool\n", "==> 3 new options, ",
		"list the files of the tree\n    .config  .config.old  Makefile  scripts/\n", "build with it\n")
	assert.Equal(t, "CONFIG_EMERGUP_KEPT=y\nCONFIG_EMERGUP_NEW=y\nCONFIG_EMERGUP_TOOL=y\n",
		ctr.exec(root, "", "cat", newConfig).stdout, "the configuration kept, then the tool's option")

	again := ctr.emergupInput("\ns\nr\n\n"+strings.Repeat(skipStep, 6), commandKernel)
	require.Equal(t, 0, again.code, "the exit status, with the output:\n%s%s", again.stdout, again.stderr)
	assertInOrder(t, again.stdout, "start again from the running kernel's\n",
		"==> 1 new option, 0 removed and 0 changed, against the running kernel's configuration\n")

	want, _ := ctr.theRunningConfig()
	assert.Equal(t, want+"CONFIG_EMERGUP_NEW=y\n", ctr.exec(root, "", "cat", newConfig).stdout)
}

// KRN-5: o lists the options that are new, removed and changed against the
// running kernel's configuration, the new ones with their help from the
// new tree, on the running kernel's configuration, the removed ones with
// theirs from the running kernel's tree, on the new configuration, both
// written by make helpnewconfig as root, in a file of the invoking user in
// the run directory, which their pager, less, shows.
func TestKRN5_ConfigureShowsTheOptionsWithTheirHelp(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	ctr.runKernel(kernelRelease, kernelTree)
	ctr.dropIns("kernel-alone")
	ctr.withNewerSources()
	ctr.withRunningConfig()
	ctr.root("emerge", "--quiet", "--oneshot", "=emergup-test/kernel-sources-6.12.8")

	running, _ := ctr.theRunningConfig()
	removed, kept := withoutFirstOption(t, running)
	ctr.installText(running, kernelTree+"/.config")
	ctr.installText(kept, newConfig)

	got := ctr.emergupInput("\ns\n\no\n\n"+strings.Repeat(skipStep, 6), commandKernel)
	require.Equal(t, 0, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)

	removedName, _, _ := strings.Cut(removed, "=")
	assertInOrder(t, got.stdout,
		"==> 1 new option, 1 removed and 0 changed, against the running kernel's configuration\n",
		"[B/o/v/t/l/a/?] show the options with their help\n==> the options are in ",
		"/options-linux-6.12.8-emergup\n"+
			"The options of linux-6.12.8-emergup against the running kernel's configuration (6.12.5-emergup).\n\n"+
			"1 new option:\n\nCONFIG_EMERGUP_NEW=y\n"+standInHelp("CONFIG_EMERGUP_NEW")+
			"\n1 removed option:\n\n"+removed+"\n"+standInHelp(removedName),
		"build with it\n")

	_, file, _ := strings.Cut(got.stdout, "==> the options are in ")
	file, _, _ = strings.Cut(file, "\n")
	assert.Equal(t, "600 tester\n", ctr.exec(root, "", "stat", "--format=%a %U", file).stdout)
	assertInOrder(t, ctr.runLog(tester, got.stdout),
		"sudo make helpnewconfig KCONFIG_CONFIG="+path.Dir(file)+"/config-"+kernelRelease+"\n",
		"sudo make helpnewconfig KCONFIG_CONFIG="+newConfig+"\n", "less "+file+"\n")
}

// withoutFirstOption returns the first line of the kernel configuration
// config that sets an option, and config without it.
func withoutFirstOption(t *testing.T, config string) (string, string) {
	t.Helper()

	lines := strings.SplitAfter(config, "\n")
	for index, line := range lines {
		if strings.HasPrefix(line, "CONFIG_") {
			return strings.TrimSuffix(line, "\n"), strings.Join(slices.Delete(lines, index, index+1), "")
		}
	}

	t.Fatal("the running kernel's configuration sets no option")

	return "", ""
}

// standInHelp is the help of the option name as the listing of the options
// shows what the image's stand-in of make helpnewconfig writes.
func standInHelp(name string) string {
	return "    The help of " + name + ".\n\n    Symbol: " + strings.TrimPrefix(name, "CONFIG_") + " [=n]\n" +
		"    Type  : bool\n"
}

// KRN-6: build runs make in the new tree, as root, with Portage's MAKEOPTS,
// and says the release it built, which the tree's build wrote.
func TestKRN6_BuildBuildsTheKernelInTheTreeWithPortagesMakeopts(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	ctr.runKernel(kernelRelease, kernelTree)
	ctr.dropIns("kernel-alone")
	ctr.withNewerSources()
	ctr.withRunningConfig()

	const makeConf = "/etc/portage/make.conf"

	ctr.installText(ctr.exec(root, "", "cat", makeConf).stdout+"MAKEOPTS=\"-j2 -l2\"\n", makeConf)

	got := ctr.emergup(commandKernel, "--yes")
	require.Equal(t, 0, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
	assertInOrder(t, got.stdout, "==> [5/10] build: build the new kernel\n",
		"==> the release built is "+newRelease+"\n", "==> build succeeded")
	assert.Contains(t, ctr.runLog(tester, got.stdout), "sudo make -j2 -l2\n")

	release := "/usr/src/linux-6.12.8-emergup/include/config/kernel.release"
	assert.Equal(t, "root\n", ctr.exec(root, "", "stat", "--format=%U", release).stdout, "built as root")
	assert.Equal(t, newRelease+"\n", ctr.exec(root, "", "cat", release).stdout)
}

// KRN-7: modules installs the new kernel's modules in its tree, as root,
// then rebuilds the external modules of the packages that have modules for
// the running kernel, with emerge @module-rebuild, and checks that each
// has modules for the new kernel. Portage leaves those of the running
// kernel in place, as UNINSTALL_IGNORE says by default, but no longer owns
// them.
func TestKRN7_ModulesRebuildsTheExternalModulesForTheNewKernel(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	ctr.runKernel(kernelRelease, kernelTree)
	ctr.dropIns("kernel-alone")
	ctr.withRunningConfig()
	ctr.root("make", "--directory="+kernelTree)
	ctr.root("eselect", "kernel", "set", "linux-"+kernelRelease)
	ctr.publishTree("snapshot-module")
	ctr.withNewerSources()
	ctr.root("emerge", "--quiet", "emergup-test/kernel-module")

	const module = "/extra/emergup-test.ko"

	require.Equal(t, "the module of "+kernelRelease+"\n",
		ctr.exec(root, "", "cat", "/lib/modules/"+kernelRelease+module).stdout, "a module for the running kernel")

	got := ctr.emergup(commandKernel, "--yes")
	require.Equal(t, 0, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
	assertInOrder(t, got.stdout, "==> [6/10] modules: install the new kernel's modules\n",
		"==> the external modules of 1 package are built for "+newRelease+": emergup-test/kernel-module\n",
		"==> modules succeeded")
	assertInOrder(t, ctr.runLog(tester, got.stdout), "sudo make modules_install\n",
		"sudo emerge --oneshot --usepkg=n @module-rebuild\n")

	assert.Equal(t, "the module of "+newRelease+"\n", ctr.exec(root, "", "cat", "/lib/modules/"+newRelease+module).stdout)
	assert.True(t, ctr.exists("/lib/modules/"+newRelease+"/modules.dep"), "the kernel's own modules installed")
	assert.Equal(t, "the module of "+kernelRelease+"\n",
		ctr.exec(root, "", "cat", "/lib/modules/"+kernelRelease+module).stdout, "the running kernel's module left in place")
	assert.Equal(t, 1, ctr.exec(tester, "", "portageq", "owners", "/", "/lib/modules/"+kernelRelease+module).code,
		"no package owns it any more")
}

// upgradeBackup returns the directory of the backup of the one upgrade of
// the container.
func (c *container) upgradeBackup() string {
	c.t.Helper()

	listed := c.exec(root, "", "ls", kernelBackups)
	require.Equal(c.t, 0, listed.code, listed.stderr)

	names := strings.Fields(listed.stdout)
	require.Len(c.t, names, 1, "a directory for the upgrade")

	return kernelBackups + "/" + names[0]
}

// filesBeforeInstall names the listing, in the upgrade's backup, of the
// files under the listed directories before the install.
const filesBeforeInstall = "/files-before-install"

// KRN-8: install lists, as root, the files under /boot into the upgrade's
// backup, for root alone, saves there the bootloader's files, copied root
// to root, then installs the new kernel with make install in its tree, as
// root.
func TestKRN8_InstallListsTheFilesUnderBootThenInstallsTheKernel(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	ctr.runKernel(kernelRelease, kernelTree)
	ctr.dropIns("kernel-alone")
	ctr.withNewerSources()
	ctr.withRunningConfig()

	got := ctr.emergup(commandKernel, "--yes")
	require.Equal(t, 0, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)

	backup := ctr.upgradeBackup()
	listing := backup + filesBeforeInstall
	saved := backup + "/bootloader"
	assertInOrder(t, got.stdout, "==> [7/10] install: install the new kernel\n",
		"==> the files under /boot are listed in "+listing+"\n",
		"==> the bootloader's files are saved in "+saved+": "+grubConfig+"\n",
		"==> the new kernel, "+newRelease+", is installed\n", "==> install succeeded")
	assertInOrder(t, ctr.runLog(tester, got.stdout), "sudo find /boot\n",
		"sudo cp --archive --parents -- "+grubConfig+" "+saved+"\n", "sudo make install\n")

	assert.Equal(t, "600 root\n", ctr.exec(root, "", "stat", "--format=%a %U", listing).stdout,
		"only root can read it")
	assert.Equal(t, sortedLines("/boot\n"+bootConfig+"\n/boot/grub\n"+grubConfig+"\n"+runningImage+"\n"),
		sortedLines(ctr.exec(root, "", "cat", listing).stdout), "the files before the install")
	assert.Equal(t, "700 root\n600 root\n",
		ctr.exec(root, "", "stat", "--format=%a %U", saved, saved+grubConfig).stdout, "only root can read them")
	assert.NotContains(t, ctr.exec(root, "", "cat", saved+grubConfig).stdout, newRelease,
		"GRUB's configuration as it was before the install")
	assert.Equal(t, "the kernel "+newRelease+"\n", ctr.exec(root, "", "cat", "/boot/vmlinuz-"+newRelease).stdout,
		"installed by the tree's make install")
	assertInOrder(t, got.stdout, "==> [8/10] initramfs: check the new kernel's initramfs, or make it with dracut\n",
		"==> the running kernel, "+kernelRelease+", has no initramfs, "+initramfsOf("/boot", kernelRelease)+
			": the new kernel needs none\n", "==> initramfs succeeded")
}

// withEarlierBuild puts in /boot the image and the System.map of an
// earlier build of the new kernel's release, as an earlier attempt of the
// upgrade leaves them.
func (c *container) withEarlierBuild() {
	c.t.Helper()

	c.installText(earlierBuild, "/boot/vmlinuz-"+newRelease)
	c.installText(earlierBuild, "/boot/System.map-"+newRelease)
}

// earlierBuild is what the files of withEarlierBuild hold.
const earlierBuild = "an earlier build\n"

// KRN-8: when the new kernel's release was installed before, as by an
// earlier attempt, make install keeps the earlier build as .old, which
// install names, and which GRUB's menu lists as a kernel of its own.
func TestKRN8_InstallSaysTheEarlierBuildOfTheReleaseItKeptAsOld(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	ctr.runKernel(kernelRelease, kernelTree)
	ctr.dropIns("kernel-alone")
	ctr.withNewerSources()
	ctr.withRunningConfig()
	ctr.withEarlierBuild()

	got := ctr.emergup(commandKernel, "--yes")
	require.Equal(t, 0, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
	assertInOrder(t, got.stdout, "==> the new kernel, "+newRelease+", is installed\n",
		"==> the install kept the earlier build of "+newRelease+", which a boot menu such as GRUB's lists as a "+
			"kernel of its own: /boot/System.map-"+newRelease+".old, /boot/vmlinuz-"+newRelease+".old\n",
		"==> install succeeded")
	assert.Equal(t, earlierBuild, ctr.exec(root, "", "cat", "/boot/vmlinuz-"+newRelease+".old").stdout)
	assert.Contains(t, ctr.exec(root, "", "cat", grubConfig).stdout, "linux /vmlinuz-"+newRelease+".old\n",
		"GRUB's menu lists the earlier build too")
}

// KRN-12: without --yes, once initramfs failed, here as its dracut fails,
// and the run ended at its question, the user may leave GRUB's
// configuration as the install made it, such as to make the initramfs by
// hand: nothing is put back, and the end says where the saved files are,
// and how to go back if the new kernel does not boot.
func TestKRN12_GrubsConfigurationIsLeftAsItIsWhenTheUserSaysSo(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	ctr.runKernel(kernelRelease, kernelTree)
	ctr.dropIns("kernel-alone")
	ctr.dropIns("kernel-installkernel-grub")
	ctr.withNewerSources()
	ctr.withRunningConfig()
	ctr.installText("the initramfs of "+kernelRelease+"\n", initramfsOf("/boot", kernelRelease))
	ctr.withFailingDracut()

	got := ctr.emergupInput(strings.Repeat("\n", 8)+"a\ns\n", commandKernel)
	require.Equal(t, 1, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
	assertInOrder(t, got.stdout, "==> initramfs failed after ", ": dracut exited with status 1\n",
		"end the run\n",
		"==> initramfs failed once the new kernel was installed: the bootloader's files saved before the install, "+
			grubConfig+", can be put back, so that the old kernel, "+kernelRelease+", boots\n",
		"==> Put them back? [Y/s/?] leave the configuration as it is\n",
		"==> the bootloader's files saved before the install are not put back: the bootloader may boot the new "+
			"kernel, which initramfs failed for; they are in "+ctr.upgradeBackup()+"/bootloader\n",
		"==> if the new kernel, "+newRelease+", does not boot, boot the old one, "+kernelRelease+", and run emergup "+
			"kernel revert\n")
	assert.NotContains(t, got.stdout, "are put back")
	assert.Contains(t, ctr.exec(root, "", "cat", grubConfig).stdout, "linux /vmlinuz-"+newRelease+"\n",
		"GRUB's configuration as the install made it")
}

// initramfsOf returns the initramfs, in dir, of the kernel of release.
func initramfsOf(dir, release string) string {
	return dir + "/initramfs-" + release + ".img"
}

// dracut is the image's stand-in of dracut.
const dracut = "/usr/local/sbin/dracut"

// KRN-8: when the running kernel has an initramfs, the new kernel needs
// one too: when the install made none, initramfs makes it with dracut, as
// root, where the step looks, then checks it.
func TestKRN8_DracutMakesTheInitramfsThatTheInstallDidNotMake(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	ctr.runKernel(kernelRelease, kernelTree)
	ctr.dropIns("kernel-alone")
	ctr.withNewerSources()
	ctr.withRunningConfig()
	ctr.installText("the initramfs of "+kernelRelease+"\n", initramfsOf("/boot", kernelRelease))

	image := initramfsOf("/boot", newRelease)

	got := ctr.emergup(commandKernel, "--yes")
	require.Equal(t, 0, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
	assertInOrder(t, got.stdout, "==> install succeeded",
		"==> [8/10] initramfs: check the new kernel's initramfs, or make it with dracut\n",
		"==> the install has not made the new kernel's initramfs, "+image+": dracut makes it\n",
		"==> the new kernel's initramfs is "+image+"\n", "==> initramfs succeeded")
	assert.Contains(t, ctr.runLog(tester, got.stdout), "sudo dracut --force --kver "+newRelease+" "+image+"\n")

	assert.Equal(t, "root\n", ctr.exec(root, "", "stat", "--format=%U", image).stdout, "made as root")
	assert.Equal(t, "the initramfs of "+newRelease+"\n", ctr.exec(root, "", "cat", image).stdout)
}

// KRN-8: when the run starts, an initramfs that the new kernel needs, as
// the running kernel has one, and that nothing would make, neither dracut
// nor installkernel, ends the run with status 1, before any hook or step,
// and says how to have it made.
func TestKRN8_AnInitramfsThatNothingWouldMakeEndsTheRunAtTheStart(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	ctr.runKernel(kernelRelease, kernelTree)
	ctr.dropIns("kernel-alone")
	ctr.dropIns("kernel-hooks")
	ctr.installText("the initramfs of "+kernelRelease+"\n", initramfsOf("/boot", kernelRelease))
	ctr.root("rm", dracut)

	for _, option := range askingNothing() {
		got := ctr.emergup(commandKernel, option)
		assert.Equal(t, 1, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
		assert.True(t, strings.HasPrefix(got.stdout, "==> nothing would make the new kernel's initramfs, which it "+
			"needs, as the running kernel has one, "+initramfsOf("/boot", kernelRelease)+": neither dracut nor "+
			"sys-kernel/installkernel with USE dracut or ugrd is installed: install dracut, turn on the USE flag "+
			"dracut or ugrd of sys-kernel/installkernel, or set the command of [kernel.steps.initramfs]\n"),
			got.stdout)
		assert.NotContains(t, got.stdout, "hook ", "no hook runs")
		assert.NotContains(t, got.stdout, "sources:", "no step runs")
	}
}

// withFailingDracut puts in place of the image's dracut a stand-in that
// fails, as a dracut set up wrongly does.
func (c *container) withFailingDracut() {
	c.t.Helper()

	c.install("testdata/dracut-failing/dracut.sh", dracut)
	c.root("chmod", "0755", dracut)
}

// KRN-8: initramfs makes the new kernel's initramfs with its command, as
// root, the new release in place of {release} in each argument, then
// checks the image, as root where only root can look into its directory.
func TestKRN8_InitramfsMakesTheImageWithItsCommand(t *testing.T) {
	t.Parallel()

	const tool = "/usr/local/bin/emergup-test-initramfs"

	ctr := start(t)
	ctr.runKernel(kernelRelease, kernelTree)
	ctr.dropIns("kernel-alone")
	ctr.dropIns("kernel-initramfs")
	ctr.dropIns("kernel-no-bootloader")
	ctr.withNewerSources()
	ctr.withRunningConfig()
	ctr.install("testdata/initramfs-script/initramfs.sh", tool)
	ctr.root("chmod", "0755", tool)
	ctr.root("mkdir", "--mode=0700", "/efi")

	image := initramfsOf("/efi", newRelease)

	got := ctr.emergup(commandKernel, "--yes")
	require.Equal(t, 0, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
	assertInOrder(t, got.stdout, "==> [8/9] initramfs: make the new kernel's initramfs\n",
		"==> the new kernel's initramfs is "+image+"\n", "==> initramfs succeeded")
	assertInOrder(t, ctr.runLog(tester, got.stdout), "sudo "+tool+" "+newRelease+" "+image+"\n",
		"sudo find -L /efi -maxdepth 1 -name initramfs-"+newRelease+".img -type f -printf '%s\\n'\n")

	assert.Equal(t, "root\n", ctr.exec(root, "", "stat", "--format=%U", image).stdout, "made as root")
	assert.Equal(t, "the initramfs of "+newRelease+"\n", ctr.exec(root, "", "cat", image).stdout)
}

// KRN-8: when backup did not run, install makes the upgrade's backup
// directory itself, for root alone, and says that the upgrade has no
// record; it lists the directories configured, as root, which reads one
// that only root can read.
func TestKRN8_WithoutBackupInstallMakesTheDirectoryOfItsListing(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	ctr.runKernel(kernelRelease, kernelTree)
	ctr.dropIns("kernel-alone")
	ctr.dropIns("kernel-no-backup")
	ctr.withNewerSources()
	ctr.withRunningConfig()
	ctr.root("mkdir", "--mode=0700", "/efi")
	ctr.installText("timeout 3\n", "/efi/loader.conf")

	got := ctr.emergup(commandKernel, "--yes")
	require.Equal(t, 0, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)

	dir := ctr.upgradeBackup()
	listing := dir + filesBeforeInstall
	assertInOrder(t, got.stdout, "==> backup did not run, so there is no record of the upgrade, which the revert "+
		"needs: what install saves goes in "+dir+"\n", "==> the files under /boot, /efi are listed in "+listing+"\n")
	assert.Contains(t, ctr.runLog(tester, got.stdout), "sudo mkdir --parents --mode=0700 "+dir+"\n")

	assert.Equal(t, "700 root\n600 root\n", ctr.exec(root, "", "stat", "--format=%a %U", dir, listing).stdout,
		"only root can read them")
	assert.Equal(t,
		sortedLines("/boot\n"+bootConfig+"\n/boot/grub\n"+grubConfig+"\n"+runningImage+"\n/efi\n/efi/loader.conf\n"),
		sortedLines(ctr.exec(root, "", "cat", listing).stdout))
	assert.False(t, ctr.exists(dir+"/upgrade.toml"), "no record")
	assert.True(t, ctr.exists("/boot/vmlinuz-"+newRelease), "the kernel installed")
}

// grubConfig is GRUB's configuration, which the image makes with its
// stand-in of grub-mkconfig, with the synthetic password hash grubHash,
// which only root may read.
const (
	grubConfig = "/boot/grub/grub.cfg"
	grubHash   = "grub.pbkdf2.sha512.10000.EMERGUP-TEST-HASH"
)

// askingNothing returns the options of the kernel runs that ask nothing:
// --yes, which takes every usual answer, and --pretend.
func askingNothing() []string {
	return []string{"--yes", "--pretend"}
}

// sortedLines returns the lines of text, in order: find lists a
// directory's files in no order of its own.
func sortedLines(text string) []string {
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	slices.Sort(lines)

	return lines
}

// userPath is the PATH Gentoo gives an ordinary user, without the
// directories of the programs root runs, such as /usr/local/sbin, where
// the image has grub-mkconfig.
const userPath = "PATH=/usr/local/bin:/usr/bin:/bin"

// KRN-9: bootloader makes GRUB's configuration again, as root, then finds
// as root that it names the new kernel; only the file's name reaches the
// terminal and the log, never what it holds. grub-mkconfig is found in a
// directory of root's programs, which the user's PATH does not have.
func TestKRN9_BootloaderUpdatesGrubsConfigurationForTheNewKernel(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	ctr.runKernel(kernelRelease, kernelTree)
	ctr.dropIns("kernel-alone")
	ctr.withNewerSources()
	ctr.withRunningConfig()

	got := ctr.emergupWith([]string{userPath}, commandKernel, "--yes")
	require.Equal(t, 0, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
	assertInOrder(t, got.stdout, "==> [9/10] bootloader: update the bootloader's configuration\n",
		"==> the bootloader's configuration names the new kernel, "+newRelease+": "+grubConfig+"\n",
		"==> bootloader succeeded")

	log := ctr.runLog(tester, got.stdout)
	assertInOrder(t, log, "sudo grub-mkconfig -o "+grubConfig+"\n",
		"sudo grep --recursive --files-with-matches --extended-regexp "+
			"'--regexp=(^|[^[:alnum:].])6\\.12\\.8-emergup($|[^[:alnum:]_+-])' -- "+grubConfig+"\n")
	assert.NotContains(t, got.stdout, grubHash)
	assert.NotContains(t, log, grubHash, "GRUB's configuration never through emergup")
	assert.Contains(t, ctr.exec(root, "", "cat", grubConfig).stdout, "linux /vmlinuz-"+newRelease+"\n")
}

// KRN-9: after the command, bootloader compares GRUB's menu with the copy
// install saved, read as root with grep --only-matching: it says the
// kernels' entries added, and asks of an entry that is not a kernel's,
// gone, which --yes keeps; then it finds the new kernel and the running
// one. The end of the run says the changes again. Only the titles reach
// the terminal and the log, never the password hash.
func TestKRN9_BootloaderComparesGrubsMenuWithTheOneBeforeTheInstall(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	ctr.runKernel(kernelRelease, kernelTree)
	ctr.dropIns("kernel-alone")
	ctr.withNewerSources()
	ctr.withRunningConfig()
	ctr.installText(ctr.exec(root, "", "cat", grubConfig).stdout+
		"menuentry 'Emergup'\\''s rescue disk' --class rescue {\n}\n", grubConfig)

	pretended := ctr.emergup(commandKernel, "--pretend")
	require.Equal(t, 0, pretended.code, "the exit status, with the output:\n%s%s", pretended.stdout, pretended.stderr)
	assert.Contains(t, pretended.stdout, "    then would compare, as root, the titles of the entries of GRUB's menu "+
		"with those of the copy install saves, and ask when entries that are not a kernel's changed\n")

	got := ctr.emergup(commandKernel, "--yes")
	require.Equal(t, 0, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
	assert.Contains(t, got.stdout, "==> [9/10] bootloader: update the bootloader's configuration\n"+
		"==> Run this step? [Y/s/a/?] run the step (--yes)\n"+
		"==> the kernels' entries of GRUB's menu changed since the install:\n"+
		"    added    Gentoo GNU/Linux, with Linux "+newRelease+"\n"+
		"==> entries of GRUB's menu that are not a kernel's changed since the install:\n"+
		"    removed  Emergup's rescue disk\n"+
		"==> they come from the scripts of /etc/grub.d, which the settings of /etc/default/grub turn on and off\n"+
		"==> Keep GRUB's menu with these entries? [Y/r/f/?] keep the menu as it is (--yes)\n"+
		"==> the bootloader's configuration names the new kernel, "+newRelease+": "+grubConfig+"\n"+
		"==> the bootloader's configuration names the running kernel too, "+kernelRelease+": "+grubConfig+"\n")
	assert.Contains(t, got.stdout, "==> reboot to boot the new kernel, "+newRelease+": emergup never reboots\n"+
		"    if it does not boot, boot the old one, "+kernelRelease+", and run emergup kernel revert\n"+
		"    the kernels' entries of GRUB's menu changed since the install: added \"Gentoo GNU/Linux, with Linux "+
		newRelease+"\"\n"+
		"    entries of GRUB's menu that are not a kernel's changed since the install, and were kept: "+
		"removed \"Emergup's rescue disk\"\n")

	log := ctr.runLog(tester, got.stdout)
	assert.Contains(t, log, "sudo grep --recursive --no-filename --only-matching --binary-files=without-match "+
		"--extended-regexp ")
	assert.NotContains(t, got.stdout, grubHash)
	assert.NotContains(t, log, grubHash, "only the titles and the kernels' files leave root")
}

// KRN-9: when the new kernel has an initramfs, the file that names the new
// release must name the image too.
func TestKRN9_TheBootloaderNamesTheNewKernelsInitramfs(t *testing.T) {
	t.Parallel()

	const tool = "/usr/local/bin/emergup-test-initramfs"

	ctr := start(t)
	ctr.runKernel(kernelRelease, kernelTree)
	ctr.dropIns("kernel-alone")
	ctr.dropIns("kernel-initramfs-boot")
	ctr.withNewerSources()
	ctr.withRunningConfig()
	ctr.install("testdata/initramfs-script/initramfs.sh", tool)
	ctr.root("chmod", "0755", tool)

	image := "initramfs-" + newRelease + ".img"

	got := ctr.emergup(commandKernel, "--yes")
	require.Equal(t, 0, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
	assert.Contains(t, got.stdout, "==> the bootloader's configuration names the new kernel, "+newRelease+
		", and its initramfs, "+image+": "+grubConfig+"\n")
	assert.Contains(t, ctr.runLog(tester, got.stdout),
		"sudo grep --recursive --files-with-matches --fixed-strings --regexp="+image+" -- "+grubConfig+"\n")
}

// KRN-9: a bootloader step without a command only checks, and fails when
// no check file names the new kernel: a longer release, such as
// <release>-r1, does not name it.
func TestKRN9_TheCheckFailsWhenNoCheckFileNamesTheNewKernel(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	ctr.runKernel(kernelRelease, kernelTree)
	ctr.dropIns("kernel-alone")
	ctr.dropIns("kernel-bootloader-check")
	ctr.withNewerSources()
	ctr.withRunningConfig()
	ctr.installText("menuentry 'Gentoo GNU/Linux, with Linux "+newRelease+"-r1' {\n\tlinux /vmlinuz-"+newRelease+
		"-r1\n}\n", grubConfig)

	got := ctr.emergup(commandKernel, "--yes")
	require.Equal(t, 1, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
	assertInOrder(t, got.stdout, "==> [9/10] bootloader: check the bootloader's configuration\n",
		"==> bootloader failed after ", ": no check file names the new kernel, "+newRelease+": "+grubConfig+"\n",
		"==> The run failed after ")
	assert.NotContains(t, ctr.runLog(tester, got.stdout), "grub-mkconfig", "nothing made")
}

// KRN-9: when the run starts, a bootloader step whose command is not
// installed, or none of whose check files is there, ends the run with
// status 1, before any hook or step, and says to set the step up or turn
// it off.
func TestKRN9_ABootloaderThatIsNotSetUpEndsTheRunAtTheStart(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	ctr.runKernel(kernelRelease, kernelTree)
	ctr.dropIns("kernel-alone")
	ctr.dropIns("kernel-hooks")
	ctr.root("rm", grubConfig)

	for _, option := range askingNothing() {
		got := ctr.emergup(commandKernel, option)
		assert.Equal(t, 1, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
		assert.True(t, strings.HasPrefix(got.stdout, "==> none of the bootloader's check files is there, "+
			grubConfig+": set up [kernel.steps.bootloader] for the system's bootloader, or turn the step off\n"),
			got.stdout)
		assert.NotContains(t, got.stdout, "hook ", "no hook runs")
		assert.NotContains(t, got.stdout, "sources:", "no step runs")
	}
}

// putBack is what the end of a run says once it has put the bootloader's
// files back.
const putBack = "==> the bootloader's files saved before the install are put back, so that the old kernel, " +
	kernelRelease + ", boots: "

// KRN-8, KRN-12: when a step after the install fails, here initramfs
// under --yes, whose dracut fails, GRUB's configuration, which the install
// made again for the new kernel, is put back as install saved it, at the
// end of the run, so that the old kernel boots.
func TestKRN12_AFailureAfterTheInstallPutsGrubsConfigurationBack(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	ctr.runKernel(kernelRelease, kernelTree)
	ctr.dropIns("kernel-alone")
	ctr.dropIns("kernel-installkernel-grub")
	ctr.withNewerSources()
	ctr.withRunningConfig()
	ctr.installText("the initramfs of "+kernelRelease+"\n", initramfsOf("/boot", kernelRelease))
	ctr.withFailingDracut()

	got := ctr.emergup(commandKernel, "--yes")
	require.Equal(t, 1, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)

	saved := ctr.upgradeBackup() + "/bootloader" + grubConfig
	assertInOrder(t, got.stdout, "==> hook installkernel (after install), as root: grub-mkconfig -o "+grubConfig+"\n",
		"==> the install has not made the new kernel's initramfs, "+initramfsOf("/boot", newRelease)+
			": dracut makes it\n", "==> initramfs failed after ", ": dracut exited with status 1\n",
		putBack+grubConfig+"; once the failure is fixed, run emergup kernel again\n", "==> The run failed after ")
	assertInOrder(t, ctr.runLog(tester, got.stdout), "sudo dracut --force --kver "+newRelease+" ",
		"dracut: the stand-in of a dracut that fails makes no initramfs\n",
		"sudo cp --archive -- "+saved+" "+grubConfig+"\n")

	assert.NotContains(t, got.stdout, "reboot", "the old kernel boots (KRN-11)")

	restored := ctr.exec(root, "", "cat", grubConfig).stdout
	assert.Equal(t, ctr.exec(root, "", "cat", saved).stdout, restored, "as install saved it")
	assert.NotContains(t, restored, newRelease, "the new kernel is not the one GRUB boots")
	assert.Equal(t, "600 root\n", ctr.exec(root, "", "stat", "--format=%a %U", grubConfig).stdout)
}

// KRN-12: a directory of the bootloader's files is put back as it was:
// the entry the install added is gone, the old kernel's is there.
func TestKRN12_ADirectoryIsPutBackWithoutWhatTheInstallAdded(t *testing.T) {
	t.Parallel()

	const entries = "/boot/loader/entries"

	ctr := start(t)
	ctr.runKernel(kernelRelease, kernelTree)
	ctr.dropIns("kernel-alone")
	ctr.dropIns("kernel-entries")
	ctr.withNewerSources()
	ctr.withRunningConfig()
	ctr.root("mkdir", "--parents", entries)
	ctr.installText("title Gentoo "+kernelRelease+"\n", entries+"/gentoo-"+kernelRelease+".conf")
	ctr.installText("the initramfs of "+kernelRelease+"\n", initramfsOf("/boot", kernelRelease))
	ctr.withFailingDracut()

	got := ctr.emergup(commandKernel, "--yes")
	require.Equal(t, 1, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
	assert.Contains(t, got.stdout, putBack+entries+"; once the failure is fixed, run emergup kernel again\n")
	assert.Contains(t, ctr.runLog(tester, got.stdout), "sudo rm --recursive --force -- "+entries+"\n")

	assert.Equal(t, "gentoo-"+kernelRelease+".conf\n", ctr.exec(root, "", "ls", entries).stdout,
		"the new kernel's entry gone")
}

// KRN-12: a run stopped once the bootloader's files were saved, here at
// the end of its input at the question of initramfs, puts nothing back,
// and says where the files are; KRN-11: the new kernel installed, its
// summary says how to go back.
func TestKRN12_AStoppedRunSaysWhereTheBootloadersFilesAre(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	ctr.runKernel(kernelRelease, kernelTree)
	ctr.dropIns("kernel-alone")
	ctr.withNewerSources()
	ctr.root("emerge", "--quiet", "--oneshot", "=emergup-test/kernel-sources-6.12.8")
	ctr.withRunningConfig()

	// Enter at select, backup, configure, build, modules and install; the
	// input ends at the question of initramfs.
	got := ctr.emergupInput(strings.Repeat("\n", 6), commandKernel)
	require.Equal(t, 130, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)

	dir := ctr.upgradeBackup() + "/bootloader"
	assertInOrder(t, got.stdout, "==> [8/10] initramfs: check the new kernel's initramfs, or make it with dracut\n",
		"==> the run stopped once the bootloader's files were saved: the bootloader may boot the new kernel; "+
			"its files from before the install are in "+dir+"\n", "==> Summary\n",
		"==> if the new kernel, "+newRelease+", does not boot, boot the old one, "+kernelRelease+", and run emergup "+
			"kernel revert\n==> The run was stopped after ")
	assert.NotContains(t, ctr.runLog(tester, got.stdout), "sudo cp --archive -- ", "nothing put back")
}

// The kernel older than the running one of the tests of clean, and the
// slots of the kernel sources.
const (
	olderRelease = "6.12.3-emergup"
	olderTree    = "/usr/src/linux-6.12.3-emergup"
	sourcesSlot  = "emergup-test/kernel-sources:"
)

// withOlderKernels installs, beside the running kernel's sources, those of
// 6.12.3, older, in the world set by its slot, and of 6.12.7, newer, out
// of it, never built, then publishes 6.12.8, which sources installs; and
// it leaves of 6.12.3 what a kernel built and installed leaves: its
// modules, its image in /boot, a file built in its tree, and its entry in
// GRUB's menu. The running kernel's ebuild is gone from the repository, as
// an old kernel's is.
func (c *container) withOlderKernels() {
	c.t.Helper()

	c.publishTree("snapshot-kernel")
	c.publishTree("snapshot-kernel-older")
	c.root("rm", upstream+"/emergup-test/kernel-sources/kernel-sources-6.12.5.ebuild")
	c.stamp()
	c.syncRepository()
	c.root("emerge", "--quiet", "--oneshot",
		"=emergup-test/kernel-sources-6.12.3", "=emergup-test/kernel-sources-6.12.7")
	c.root("emerge", "--quiet", "--noreplace", sourcesSlot+"6.12.3")

	c.root("mkdir", "--parents", "/lib/modules/"+olderRelease)
	c.root("ln", "-s", olderTree, "/lib/modules/"+olderRelease+"/build")
	c.installText("built\n", olderTree+"/vmlinux")
	c.installText("the kernel "+olderRelease+"\n", "/boot/vmlinuz-"+olderRelease)
	c.root("grub-mkconfig", "-o", grubConfig)
}

// KRN-12, KRN-10, KRN-11: a clean that fails under --yes, here as its
// cleaner fails once it removed the kernel 6.12.3, leaves GRUB's
// configuration, which bootloader checked for the new kernel: clean runs
// grub-mkconfig again for the kernel the cleaner removed, the usual answer
// leaves the configuration as it is, and the end says to reboot into the
// new kernel, and what clean left.
func TestKRN12_ACleanThatFailsLeavesTheMenuOfTheNewKernel(t *testing.T) {
	t.Parallel()

	const cleaner = "/usr/local/sbin/emergup-test-cleaner"

	ctr := start(t)
	ctr.runKernel(kernelRelease, kernelTree)
	ctr.dropIns("kernel-alone")
	ctr.dropIns("kernel-keep-two")
	ctr.dropIns("kernel-cleaner-failing")
	ctr.withOlderKernels()
	ctr.withRunningConfig()
	ctr.install("testdata/cleaner-failing/cleaner.sh", cleaner)
	ctr.root("chmod", "0755", cleaner)

	got := ctr.emergup(commandKernel, "--yes")
	require.Equal(t, 1, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
	assertInOrder(t, got.stdout, "==> Run the cleaner? [Y/s/a/?] run it (--yes)\n",
		"==> the kernels' entries of GRUB's menu changed once the kernels not kept were removed:\n"+
			"    removed  Gentoo GNU/Linux, with Linux "+olderRelease+"\n",
		"==> the bootloader's configuration names the kernels kept, "+newRelease+", "+kernelRelease+
			", and none of those removed: "+grubConfig+"\n",
		"==> clean failed after ", ": emergup-test-cleaner exited with status 1\n",
		"==> clean failed once the new kernel was installed: the bootloader's files saved before the install, "+
			grubConfig+", can be put back, so that the old kernel, "+kernelRelease+", boots\n",
		"==> Put them back? [S/y/?] leave the configuration as it is (--yes)\n",
		rebootInto, "    the kernels not kept were removed: "+olderRelease+"\n",
		"    clean failed: what it did not take out of the world set or remove stays installed, which the clean of "+
			"the next upgrade takes care of\n")
	assert.NotContains(t, got.stdout, "are put back")
	assert.Contains(t, ctr.runLog(tester, got.stdout), "sudo grub-mkconfig -o "+grubConfig+"\n")

	menu := ctr.exec(root, "", "cat", grubConfig).stdout
	assert.Contains(t, menu, "with Linux "+newRelease+"'", "the menu boots the new kernel")
	assert.Contains(t, menu, "with Linux "+kernelRelease+"'")
	assert.NotContains(t, menu, olderRelease, "and no longer the kernel the cleaner removed")
}

// installedSources reports whether the kernel sources of version are
// installed.
func (c *container) installedSources(version string) bool {
	c.t.Helper()

	return c.exists("/var/db/pkg/emergup-test/kernel-sources-" + version)
}

// KRN-10: clean keeps 3 of the kernels installed by default: in the world
// set it keeps the slots of the new kernel's tree, of the running one's,
// whose ebuild is gone, and of the newest older kernel, 6.12.3, and takes
// out the slot of 6.12.7, never built, leaving the bare atom; the depclean
// of that slot alone removes it. Nothing is left of a kernel not kept.
func TestKRN10_CleanKeepsTheNewestKernelsInstalledAndTakesOutATreeNeverBuilt(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	ctr.runKernel(kernelRelease, kernelTree)
	ctr.dropIns("kernel-alone")
	ctr.withOlderKernels()
	ctr.withRunningConfig()

	got := ctr.emergup(commandKernel, "--yes")
	require.Equal(t, 0, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
	assertInOrder(t, got.stdout, "==> [10/10] clean: clean up the older kernels\n",
		"==> the trees kept in the world set: "+sourcesSlot+"6.12.8, "+sourcesSlot+"6.12.5, "+sourcesSlot+"6.12.3\n",
		"==> the trees older than the new kernel taken out of it: "+sourcesSlot+"6.12.7\n",
		"==> Remove these kernel sources? [Y/s/a/?] remove them (--yes)\n",
		"==> nothing is left of the kernels not kept\n", "==> clean succeeded")
	assertInOrder(t, ctr.runLog(tester, got.stdout),
		"sudo emerge --noreplace "+sourcesSlot+"6.12.8 "+sourcesSlot+"6.12.5 "+sourcesSlot+"6.12.3\n",
		"sudo emerge --deselect "+sourcesSlot+"6.12.7\n",
		" emerge --depclean --deselect=n --pretend --color=n "+sourcesSlot+"6.12.7\n",
		"sudo emerge --depclean --deselect=n --color=n "+sourcesSlot+"6.12.7\n")
	assert.NotContains(t, got.stdout, "the kernels not kept were removed")

	world := sortedLines(ctr.world())
	assert.Contains(t, world, "emergup-test/kernel-sources", "the bare atom left as it is")

	for _, version := range []string{"6.12.3", "6.12.5", "6.12.8"} {
		assert.Contains(t, world, sourcesSlot+version)
		assert.True(t, ctr.installedSources(version), version)
	}

	assert.NotContains(t, world, sourcesSlot+"6.12.7")
	assert.False(t, ctr.installedSources("6.12.7"), "removed by the depclean")
	assert.True(t, ctr.exists("/boot/vmlinuz-"+olderRelease), "the older kernel stays")
	assert.True(t, ctr.exists("/lib/modules/"+olderRelease), "with its modules")
}

// KRN-10, KRN-11: keeping 2 kernels, clean takes the trees of the others
// out of the world set and the depclean removes them; then it lists what
// is left of the kernel not kept, its modules, its image and what was
// built in its tree, and removes it as root, runs grub-mkconfig again,
// says that the kernel's entry left GRUB's menu, and checks that the menu
// names the new and the running kernel, and not the one removed. The end
// names it.
func TestKRN10_CleanRemovesTheKernelsNotKeptAndUpdatesTheBootMenu(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	ctr.runKernel(kernelRelease, kernelTree)
	ctr.dropIns("kernel-alone")
	ctr.dropIns("kernel-keep-two")
	ctr.withOlderKernels()
	ctr.withRunningConfig()

	got := ctr.emergup(commandKernel, "--yes")
	require.Equal(t, 0, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
	assertInOrder(t, got.stdout, "==> [10/10] clean: clean up the older kernels\n",
		"==> the trees kept in the world set: "+sourcesSlot+"6.12.8, "+sourcesSlot+"6.12.5\n",
		"==> the trees older than the new kernel taken out of it: "+sourcesSlot+"6.12.7, "+sourcesSlot+"6.12.3\n",
		"==> Remove these kernel sources? [Y/s/a/?] remove them (--yes)\n",
		"==> what is left of the kernels not kept, to remove as root:\n"+
			"    "+olderRelease+": /lib/modules/"+olderRelease+", /boot/vmlinuz-"+olderRelease+", "+olderTree+"\n",
		"==> Remove these kernels? [Y/s/a/?] remove them (--yes)\n",
		"==> the kernels not kept are removed: "+olderRelease+"\n",
		"==> the kernels' entries of GRUB's menu changed once the kernels not kept were removed:\n"+
			"    removed  Gentoo GNU/Linux, with Linux "+olderRelease+"\n",
		"==> the bootloader's configuration names the kernels kept, "+newRelease+", "+kernelRelease+
			", and none of those removed: "+grubConfig+"\n",
		"==> clean succeeded",
		"    the kernels not kept were removed: "+olderRelease+"\n")
	assert.NotContains(t, got.stdout, "may still name")
	assertInOrder(t, ctr.runLog(tester, got.stdout),
		"sudo rm --recursive --one-file-system -- /lib/modules/"+olderRelease+" /boot/vmlinuz-"+olderRelease+" "+
			olderTree+"\n",
		"sudo grub-mkconfig -o "+grubConfig+"\n")

	for _, gone := range []string{"/lib/modules/" + olderRelease, "/boot/vmlinuz-" + olderRelease, olderTree} {
		assert.False(t, ctr.exists(gone), gone)
	}

	menu := ctr.exec(root, "", "cat", grubConfig).stdout
	assert.NotContains(t, menu, olderRelease, "the kernel removed left the menu")
	assert.Contains(t, menu, "with Linux "+newRelease+"'")
	assert.Contains(t, menu, "with Linux "+kernelRelease+"'")
}

// KRN-10: keeping 2 kernels, clean takes the other older trees out of the
// world set; kept at the question of the depclean, they stay installed,
// and the next depclean removes them, not the kept ones. The kernel not
// kept, kept at its own question, stays too.
func TestKRN10_SourcesKeptAtTheQuestionStayUntilTheNextDepclean(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	ctr.runKernel(kernelRelease, kernelTree)
	ctr.dropIns("kernel-alone")
	ctr.dropIns("kernel-keep-two")
	ctr.withOlderKernels()
	ctr.root("emerge", "--quiet", "--oneshot", "=emergup-test/kernel-sources-6.12.8")
	ctr.withRunningConfig()

	// Enter at select, backup, configure, build, modules, install,
	// initramfs, bootloader and clean; s at the depclean's question, and at
	// the removal's.
	got := ctr.emergupInput(strings.Repeat("\n", 9)+strings.Repeat("s\n", 2), commandKernel)
	require.Equal(t, 0, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
	assertInOrder(t, got.stdout,
		"==> the trees kept in the world set: "+sourcesSlot+"6.12.8, "+sourcesSlot+"6.12.5\n",
		"==> the trees older than the new kernel taken out of it: "+sourcesSlot+"6.12.7, "+sourcesSlot+"6.12.3\n",
		"==> Remove these kernel sources? [Y/s/a/?] keep them\n",
		"==> the trees taken out of the world set stay installed: you chose to keep them, and the next "+
			"depclean removes them\n",
		"    "+olderRelease+": /lib/modules/"+olderRelease+", /boot/vmlinuz-"+olderRelease+"\n",
		"==> Remove these kernels? [Y/s/a/?] keep them\n"+
			"==> the kernels not kept stay installed: you chose to keep them\n", "==> clean succeeded")
	assert.True(t, ctr.installedSources("6.12.7"))
	assert.True(t, ctr.installedSources("6.12.3"))
	assert.True(t, ctr.exists("/boot/vmlinuz-"+olderRelease), "the kernel not kept stays")

	next := ctr.exec(root, "", "emerge", "--pretend", "--depclean")
	require.Equal(t, 0, next.code, "the depclean's pretend: %s%s", next.stdout, next.stderr)
	assert.Regexp(t, `selected: 6\.12\.3 6\.12\.7\s`, next.stdout)
	assert.Regexp(t, `omitted: 6\.12\.5 6\.12\.8\s`, next.stdout)
}

// KRN-10: a configured cleaner runs as root once asked, after the
// depclean, told how many kernels to keep; emergup lists nothing then.
func TestKRN10_TheCleanerRunsAsRootOnceAsked(t *testing.T) {
	t.Parallel()

	const cleaner = "/usr/local/sbin/emergup-test-cleaner"

	ctr := start(t)
	ctr.runKernel(kernelRelease, kernelTree)
	ctr.dropIns("kernel-alone")
	ctr.dropIns("kernel-cleaner")
	ctr.withNewerSources()
	ctr.withRunningConfig()
	ctr.install("testdata/cleaner-script/cleaner.sh", cleaner)
	ctr.root("chmod", "0755", cleaner)

	got := ctr.emergup(commandKernel, "--yes")
	require.Equal(t, 0, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
	assertInOrder(t, got.stdout, "==> [10/10] clean: clean up the older kernels\n",
		"==> the cleaner removes, as root, what Portage does not own of the kernels not kept: "+cleaner+" --num 3\n",
		"==> Run the cleaner? [Y/s/a/?] run it (--yes)\n", "==> clean succeeded")
	assert.NotContains(t, got.stdout, "what is left of the kernels not kept")
	assert.Contains(t, ctr.runLog(tester, got.stdout), "sudo "+cleaner+" --num 3\n")
	assert.Equal(t, "--num 3\n", ctr.exec(root, "", "cat", "/var/tmp/emergup-test-cleaner").stdout)
	assert.Equal(t, "root\n", ctr.exec(root, "", "stat", "--format=%U", "/var/tmp/emergup-test-cleaner").stdout)
}

// KRN-10, KRN-12: once a step from install on failed, here initramfs,
// passed over, clean does not run, and says why.
func TestKRN10_CleanDoesNotRunAfterAFailureFromInstallOn(t *testing.T) {
	t.Parallel()

	ctr := start(t)
	ctr.runKernel(kernelRelease, kernelTree)
	ctr.dropIns("kernel-alone")
	ctr.withNewerSources()
	ctr.root("emerge", "--quiet", "--oneshot", "=emergup-test/kernel-sources-6.12.8")
	ctr.withRunningConfig()
	ctr.installText("the initramfs of "+kernelRelease+"\n", initramfsOf("/boot", kernelRelease))
	ctr.withFailingDracut()

	// Enter at select, backup, configure, build, modules, install and
	// initramfs, which fails; s passes it over; Enter at bootloader, and
	// at whether to put the bootloader's files back.
	got := ctr.emergupInput(strings.Repeat("\n", 7)+"s\n\n\n", commandKernel)
	require.Equal(t, 1, got.code, "the exit status, with the output:\n%s%s", got.stdout, got.stderr)
	assertInOrder(t, got.stdout, "==> initramfs failed after ", "==> bootloader succeeded",
		"==> [10/10] clean: clean up the older kernels\n"+
			"==> clean skipped: initramfs failed: the older kernels stay, as the new one may not boot\n",
		putBack, "==> The run failed after ")
	assert.NotContains(t, ctr.runLog(tester, got.stdout), "emerge --noreplace", "the world set left as it is")
}
