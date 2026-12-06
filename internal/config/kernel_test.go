// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Values that the tests of several files share.
const (
	linuxHeaders     = "sys-kernel/linux-headers"
	optionUpdate     = "--update"
	optionVerbose    = "--verbose"
	optionOneshot    = "--oneshot"
	eselectProgram   = "eselect"
	nameWithCapitals = "name with capitals"
)

// backupName is the name of the kernel's backup step, and of the backup
// hooks of the tests; makeProgram builds the kernel and configures it.
const (
	backupName  = "backup"
	makeProgram = "make"
)

// defaultDiff is the default command that shows the differences between
// two files.
func defaultDiff() []string {
	return []string{"diff", "--unified", colorAuto}
}

// kernelHook is a hook of `emergup kernel` that a file adds.
const kernelHook = "[kernel.hooks.backup]\nat = \"before-select\"\ncommand = [\"fresh\", \"3d\"]\n"

// keyKernelHookAt is the place of the kernel hook h of the validation
// cases, and keySelectTree how select chooses the tree.
const (
	keyKernelHookAt = "kernel.hooks.h.at"
	keySelectTree   = "kernel.steps.select.tree"
	// keyKernelBackupDir is where the kernel backups go.
	keyKernelBackupDir = "kernel.steps.backup.backup-dir"
	// colorAuto lets diff colour its output on a terminal.
	colorAuto = "--color=auto"
	// modulesInstall installs a kernel's modules, and moduleRebuild is the
	// set of the packages that have modules.
	modulesInstall = "modules_install"
	moduleRebuild  = "@module-rebuild"
	// keyListedDirs are the directories listed before a kernel is
	// installed, by default bootDir.
	keyListedDirs = "kernel.steps.install.listed-dirs"
	bootDir       = "/boot"
	// keyImage is the initramfs of a kernel, and defaultImage its default.
	keyImage     = "kernel.steps.initramfs.image"
	defaultImage = "/boot/initramfs-{release}.img"
	// keyCheckFiles are the files the bootloader's check searches, and
	// grubConfigFile GRUB's configuration, the default one.
	keyCheckFiles  = "kernel.steps.bootloader.check-files"
	grubConfigFile = "/boot/grub/grub.cfg"
	// keyKernelsKept is how many kernels clean keeps, and keepsTooFew the
	// problem of a clean that keeps fewer than two.
	keyKernelsKept = "kernel.steps.clean.keep"
	keepsTooFew    = "must be 2 or more: clean always keeps the new kernel and the running one"
)

// ecleanKernel is the cleaner of the example, which keeps as many kernels
// as clean does.
func ecleanKernel() []string {
	return []string{"eclean-kernel", "--num", PlaceholderKeep}
}

func TestKernelStepNamesAreItsStepsInOrder(t *testing.T) {
	t.Parallel()

	assert.Equal(t, []string{
		"sources", "select", backupName, "configure", "build", "modules", "install", "initramfs", "bootloader",
		"clean",
	}, KernelStepNames())
}

func TestLoadReadsTheCommandThatRebuildsTheModulesNoPackageInstalled(t *testing.T) {
	t.Parallel()

	cfg, err := Load(t.Context(), fstest.MapFS{
		MainFile: file("[kernel.steps.modules]\n" +
			"unpackaged-rebuild-command = [\"sh\", \"/srv/driver.run\", \"--kernel-name={release}\"]\n"),
	})
	require.NoError(t, err)

	assert.Equal(t, []string{"sh", "/srv/driver.run", "--kernel-name=" + PlaceholderRelease},
		cfg.Kernel.Steps.Modules.UnpackagedRebuildCommand)
	assert.Equal(t, []string{emerge, optionOneshot, "--usepkg=n", moduleRebuild},
		cfg.Kernel.Steps.Modules.RebuildCommand, "the packages' rebuild left as it is")
}

func TestLoadReadsTheKernelStepsAFileSets(t *testing.T) {
	t.Parallel()

	cfg, err := Load(t.Context(), fstest.MapFS{
		MainFile: file("[kernel.steps.sources]\noptions = [\"--color=n\"]\npackages = [\"sys-kernel/linux-firmware\"]\n" +
			"\n[kernel.steps.select]\ntree = \"eselect\"\ncommand = [\"eselect\", \"--brief\", \"kernel\", \"set\"]\n" +
			"\n[kernel.steps.backup]\nenabled = false\nbackup-dir = \"/srv/kernels\"\n" +
			"\n[kernel.steps.configure]\ntool = [\"make\", \"nconfig\"]\nvisual-diff-command = [\"meld\"]\n" +
			"\n[kernel.steps.build]\nportage-makeopts = false\n" +
			"\n[kernel.steps.modules]\nrebuild-command = [\"emerge\", \"--oneshot\", \"@module-rebuild\"]\n" +
			"\n[kernel.steps.install]\nlisted-dirs = [\"/efi\"]\n" +
			"\n[kernel.steps.initramfs]\ncommand = [\"dracut\", \"--force\", \"--kver\", \"{release}\"]\n" +
			"\n[kernel.steps.bootloader]\ncommand = []\n" +
			"\n[kernel.steps.clean]\nkeep = 2\ncleaner = [\"eclean-kernel\", \"--num\", \"{keep}\"]\n"),
		dropIn("20-build.toml"): file("[kernel.steps.build]\ncommand = [\"make\", \"-j4\"]\n"),
		dropIn("10-llvm.toml"): file(
			"[kernel.steps.configure]\nhelp-command = [\"make\", \"LLVM=1\", \"helpnewconfig\"]\n"),
		dropIn("30-install.toml"): file("[kernel.steps.install]\ncommand = [\"make\", \"zinstall\"]\n"),
		dropIn("40-initramfs.toml"): file(
			"[kernel.steps.initramfs]\nenabled = false\nimage = \"/efi/initramfs-{release}.img\"\n"),
		dropIn("50-bootloader.toml"): file(
			"[kernel.steps.bootloader]\nenabled = false\ncheck-files = [\"/efi/loader/entries\"]\n"),
		dropIn("60-clean.toml"): file("[kernel.steps.clean]\nenabled = false\ncommand = [\"emerge\", \"--verbose\"]\n"),
	})
	require.NoError(t, err)

	assert.Equal(t, KernelSteps{
		Sources: KernelSources{
			Step:     Step{Enabled: true, Command: []string{emerge}},
			Options:  []string{"--color=n"},
			Packages: Entries{linuxHeaders, "sys-kernel/linux-firmware"},
		},
		Select: KernelSelect{Tree: SelectEselect, Command: []string{eselectProgram, "--brief", "kernel", "set"}},
		Backup: KernelBackup{Enabled: false, BackupDir: "/srv/kernels"},
		Configure: KernelConfigure{
			Step:              Step{Enabled: true, Command: []string{makeProgram, "olddefconfig"}},
			Tool:              []string{makeProgram, "nconfig"},
			HelpCommand:       []string{makeProgram, "LLVM=1", "helpnewconfig"},
			DiffCommand:       defaultDiff(),
			VisualDiffCommand: []string{"meld"},
		},
		Build: KernelBuild{Step: Step{Enabled: true, Command: []string{makeProgram, "-j4"}}, PortageMakeopts: false},
		Modules: KernelModules{
			Step:           Step{Enabled: true, Command: []string{makeProgram, modulesInstall}},
			RebuildCommand: []string{emerge, optionOneshot, moduleRebuild}, UnpackagedRebuildCommand: []string{},
		},
		Install: KernelInstall{
			Step:       Step{Enabled: true, Command: []string{makeProgram, "zinstall"}},
			ListedDirs: Entries{bootDir, "/efi"},
		},
		Initramfs: KernelInitramfs{
			Enabled: false, Command: []string{"dracut", "--force", "--kver", PlaceholderRelease},
			Image: "/efi/initramfs-{release}.img",
		},
		Bootloader: KernelBootloader{
			Enabled: false, Command: []string{}, CheckFiles: Entries{grubConfigFile, "/efi/loader/entries"},
		},
		Clean: KernelClean{
			Step: Step{Enabled: false, Command: []string{emerge, optionVerbose}}, Keep: 2, Cleaner: ecleanKernel(),
		},
	}, cfg.Kernel.Steps)
}

func TestLoadAddsUpThePackagesOfTheKernelSources(t *testing.T) {
	t.Parallel()

	cfg, origins, err := Inspect(t.Context(), fstest.MapFS{
		MainFile:          file("[kernel.steps.sources]\npackages = [\"-sys-kernel/linux-headers\"]\n"),
		dropIn("10.toml"): file("[kernel.steps.sources]\npackages = [\"sys-kernel/linux-firmware\"]\n"),
	})
	require.NoError(t, err)

	assert.Equal(t, Entries{"sys-kernel/linux-firmware"}, cfg.Kernel.Steps.Sources.Packages)
	assert.Equal(t, shownDropIn, origins.OfEntry("kernel.steps.sources.packages", "sys-kernel/linux-firmware"))
}

func TestLoadKeepsTheHooksOfTheKernelApart(t *testing.T) {
	t.Parallel()

	cfg, err := Load(t.Context(), fstest.MapFS{
		MainFile:          file(snapshotHook),
		dropIn("10.toml"): file(kernelHook + "elevated = true\non-failure = \"ask\"\nremedy = [\"backup\"]\n"),
		dropIn("20.toml"): file("[kernel.hooks.backup]\nremedy-elevated = true\n"),
	})
	require.NoError(t, err)

	assert.Len(t, cfg.Hooks, 1, "the hook of a run")
	assert.NotContains(t, cfg.Hooks, backupName)
	assert.Equal(t, Hooks{
		backupName: hookWith("before-select", []string{freshCheck, "3d"}, func(h *Hook) {
			h.Elevated, h.OnFailure, h.Remedy, h.RemedyElevated = true, HookAsk, []string{"backup"}, true
		}),
	}, cfg.Kernel.Hooks)
}

func TestLoadAcceptsEveryPlaceOfAKernelHook(t *testing.T) {
	t.Parallel()

	for _, step := range append([]string{RunName}, KernelStepNames()...) {
		for _, when := range []string{hookBefore, hookAfter} {
			place := when + "-" + step

			cfg, err := Load(t.Context(), fstest.MapFS{
				MainFile: file("[kernel.hooks.h]\nat = \"" + place + "\"\ncommand = [\"x\"]\n"),
			})
			require.NoError(t, err, place)
			assert.Equal(t, HookPlace(place), cfg.Kernel.Hooks["h"].At)
		}
	}
}

//nolint:funlen // one row per kind of problem, easier to read as one table
func TestLoadReportsWhereEachKernelProblemIs(t *testing.T) {
	t.Parallel()

	const kernelSteps = `expected "before-" or "after-" followed by run or a step of emergup kernel ` +
		"(sources, select, backup, configure, build, modules, install, initramfs, bootloader, clean)"

	tests := []struct {
		name    string
		content string
		line    int
		column  int
		key     string
		want    string
	}{
		{
			"step of a run", "[kernel.hooks.h]\nat = \"before-update\"\ncommand = [\"x\"]\n",
			2, 1, keyKernelHookAt, `unknown hook place "before-update", ` + kernelSteps,
		},
		{
			noBeforeOrAfter, "[kernel.hooks.h]\nat = \"select\"\ncommand = [\"x\"]\n",
			2, 1, keyKernelHookAt, `unknown hook place "select", ` + kernelSteps,
		},
		{
			"step of the kernel for a run", "[hooks.h]\nat = \"after-select\"\ncommand = [\"x\"]\n",
			2, 1, keyHookAt, `unknown hook place "after-select", expected "before-" or "after-" followed by run, ` +
				"a built-in step",
		},
		{
			nameWithCapitals, "[kernel.hooks.Snap]\nat = \"after-run\"\ncommand = [\"x\"]\n",
			2, 1, "kernel.hooks.Snap", `hook name "Snap": use lowercase letters, digits and dashes`,
		},
		{
			emptyProgram, "[kernel.hooks.h]\nat = \"after-run\"\ncommand = [\"\"]\n",
			3, 1, "kernel.hooks.h.command", emptyProgram,
		},
		{
			remedyOfZero, "[kernel.hooks.h]\nat = \"after-run\"\ncommand = [\"x\"]\non-failure = \"ask\"\n" +
				"remedy = [\"fix\"]\nremedy-status = [0]\n",
			6, 1, "kernel.hooks.h.remedy-status", "exit status 0 is a check that passes",
		},
		{
			"empty sources command", "[kernel.steps.sources]\ncommand = []\n",
			2, 1, "kernel.steps.sources.command", emptyCommand,
		},
		{
			"empty package", "[kernel.steps.sources]\npackages = [\"\"]\n",
			2, 1, "kernel.steps.sources.packages", emptyEntry,
		},
		{
			"empty select program", "[kernel.steps.select]\ncommand = [\"\", \"kernel\"]\n",
			2, 1, "kernel.steps.select.command", emptyProgram,
		},
		{
			unknownKey, "[kernel.steps.select]\ntarget = \"linux\"\n",
			2, 1, "kernel.steps.select.target", unknownKey,
		},
		{
			"relative kernel backup directory", "[kernel.steps.backup]\nbackup-dir = \"var/kernels\"\n",
			2, 1, keyKernelBackupDir, `directory "var/kernels" is not an absolute path`,
		},
		{
			"kernel backups in the root directory", "[kernel.steps.backup]\nbackup-dir = \"/\"\n",
			2, 1, keyKernelBackupDir, rootDirectory,
		},
		{
			"empty configure command", "[kernel.steps.configure]\ncommand = []\n",
			2, 1, "kernel.steps.configure.command", emptyCommand,
		},
		{
			"empty configuration tool", "[kernel.steps.configure]\ntool = []\n",
			2, 1, "kernel.steps.configure.tool", emptyCommand,
		},
		{
			"empty modules command", "[kernel.steps.modules]\ncommand = []\n",
			2, 1, "kernel.steps.modules.command", emptyCommand,
		},
		{
			"empty rebuild command", "[kernel.steps.modules]\nrebuild-command = [\"\"]\n",
			2, 1, "kernel.steps.modules.rebuild-command", emptyProgram,
		},
		{
			"empty unpackaged rebuild program", "[kernel.steps.modules]\nunpackaged-rebuild-command = [\"\", \"-k\"]\n",
			2, 1, "kernel.steps.modules.unpackaged-rebuild-command", emptyProgram,
		},
		{
			"empty install command", "[kernel.steps.install]\ncommand = []\n",
			2, 1, "kernel.steps.install.command", emptyCommand,
		},
		{
			"relative listed directory", "[kernel.steps.install]\nlisted-dirs = [\"/efi\", \"boot\"]\n",
			2, 1, keyListedDirs, `directory "boot" is not an absolute path`,
		},
		{
			"root directory listed", "[kernel.steps.install]\nlisted-dirs = [\"/\"]\n",
			2, 1, keyListedDirs, rootDirectory,
		},
		{
			"empty listed directory", "[kernel.steps.install]\nlisted-dirs = [\"\"]\n",
			2, 1, keyListedDirs, emptyEntry,
		},
		{
			"listed directory removal of nothing", "[kernel.steps.install]\nlisted-dirs = [\"-\"]\n",
			2, 1, keyListedDirs, removesNothing,
		},
		{
			"empty initramfs program", "[kernel.steps.initramfs]\ncommand = [\"\", \"--kver\"]\n",
			2, 1, "kernel.steps.initramfs.command", emptyProgram,
		},
		{
			"empty bootloader program", "[kernel.steps.bootloader]\ncommand = [\"\", \"-o\"]\n",
			2, 1, "kernel.steps.bootloader.command", emptyProgram,
		},
		{
			"relative check file", "[kernel.steps.bootloader]\ncheck-files = [\"/efi/loader\", \"boot/grub/grub.cfg\"]\n",
			2, 1, keyCheckFiles, `"boot/grub/grub.cfg" is not an absolute path`,
		},
		{
			"check file the root directory", "[kernel.steps.bootloader]\ncheck-files = [\"/\"]\n",
			2, 1, keyCheckFiles, rootDirectory,
		},
		{
			"empty check file", "[kernel.steps.bootloader]\ncheck-files = [\"\"]\n",
			2, 1, keyCheckFiles, emptyEntry,
		},
		{
			"check file removal of nothing", "[kernel.steps.bootloader]\ncheck-files = [\"-\"]\n",
			2, 1, keyCheckFiles, removesNothing,
		},
		{
			"empty clean command", "[kernel.steps.clean]\ncommand = []\n",
			2, 1, "kernel.steps.clean.command", emptyCommand,
		},
		{
			"empty cleaner program", "[kernel.steps.clean]\ncleaner = [\"\", \"--num\", \"{keep}\"]\n",
			2, 1, "kernel.steps.clean.cleaner", emptyProgram,
		},
		{
			"one kernel kept", "[kernel.steps.clean]\nkeep = 1\n",
			2, 1, keyKernelsKept, keepsTooFew,
		},
		{
			"no kernel kept", "[kernel.steps.clean]\nkeep = 0\n",
			2, 1, keyKernelsKept, keepsTooFew,
		},
		{
			"fewer than no kernel kept", "[kernel.steps.clean]\nkeep = -2\n",
			2, 1, keyKernelsKept, keepsTooFew,
		},
		{
			"relative initramfs", "[kernel.steps.initramfs]\nimage = \"boot/initramfs-{release}.img\"\n",
			2, 1, keyImage, `image "boot/initramfs-{release}.img" is not an absolute path`,
		},
		{
			"initramfs without the release", "[kernel.steps.initramfs]\nimage = \"/boot/initramfs.img\"\n",
			2, 1, keyImage, "the image must name {release}, the release of its kernel",
		},
		{
			"empty build command", "[kernel.steps.build]\ncommand = []\n",
			2, 1, "kernel.steps.build.command", emptyCommand,
		},
		{
			"empty kernel help command", "[kernel.steps.configure]\nhelp-command = []\n",
			2, 1, "kernel.steps.configure.help-command", emptyCommand,
		},
		{
			"empty kernel diff command", "[kernel.steps.configure]\ndiff-command = []\n",
			2, 1, "kernel.steps.configure.diff-command", emptyCommand,
		},
		{
			"empty program of the kernel visual diff", "[kernel.steps.configure]\nvisual-diff-command = [\"\"]\n",
			2, 1, "kernel.steps.configure.visual-diff-command", emptyProgram,
		},
		{
			"select turned off", "[kernel.steps.select]\nenabled = false\n",
			2, 1, "kernel.steps.select.enabled", unknownKey,
		},
		{
			"unknown tree choice", "[kernel.steps.select]\ntree = \"newest\"\n",
			2, 8, keySelectTree, `unknown tree choice "newest", expected one of ask, eselect`,
		},
		{
			"tree choice of another type", "[kernel.steps.select]\ntree = 1\n",
			2, 1, keySelectTree, "expected one of ask, eselect, found an integer",
		},
		{
			"list for the tree choice", "[kernel.steps.select]\ntree = [\"ask\"]\n",
			2, 1, keySelectTree, "expected one of ask, eselect, found a list",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cfg, err := Load(t.Context(), fstest.MapFS{dropIn("10-broken.toml"): file(tt.content)})
			assert.Equal(t, Config{}, cfg)

			list := problems(t, err)
			require.Len(t, list, 1)
			assert.Equal(t, brokenFile, list[0].File)
			assert.Equal(t, tt.line, list[0].Line, "line")
			assert.Equal(t, tt.column, list[0].Column, "column")
			assert.Equal(t, tt.key, list[0].Key)
			assert.ErrorContains(t, list[0], tt.want)
		})
	}
}

func TestLoadReportsAKernelHookThatRunsWithoutAPlaceOrACommand(t *testing.T) {
	t.Parallel()

	_, err := Load(t.Context(), fstest.MapFS{
		dropIn("10-hooks.toml"): file("[kernel.hooks.h]\nelevated = true\n\n[kernel.hooks.off]\nenabled = false\n"),
	})

	list := problems(t, err)
	require.Len(t, list, 2)
	assert.Equal(t, "/etc/emergup/config.d/10-hooks.toml: kernel.hooks.h.at: "+
		`missing: say where the hook runs, such as at = "before-select"`, list[0].Error())
	assert.Equal(t, "kernel.hooks.h.command", list[1].Key)
}

func TestWriteTOMLReadsBackTheKernel(t *testing.T) {
	t.Parallel()

	cfg, origins, err := Inspect(t.Context(), fstest.MapFS{
		MainFile: file(kernelHook + "on-failure = \"ask\"\nremedy = [\"backup\"]\nremedy-status = [1]\n" +
			"\n[kernel.steps.sources]\npackages = [\"sys-kernel/linux-firmware\"]\n"),
		dropIn("10.toml"): file("[kernel.hooks.off]\nenabled = false\n"),
	})
	require.NoError(t, err)

	out := shown(t, cfg, origins)
	assert.Contains(t, out, "[kernel.hooks.backup]\nenabled = true  # default\nat = \"before-select\"  # "+shownMain+"\n")

	back, err := Load(t.Context(), fstest.MapFS{MainFile: file(out)})
	require.NoError(t, err)
	assert.Equal(t, cfg, back)
}
