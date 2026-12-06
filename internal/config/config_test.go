// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDefault(t *testing.T) {
	t.Parallel()

	assert.Equal(t, Config{
		Elevation: Elevation{Method: ElevationAuto, Validate: true, KeepEnv: Entries{}},
		Steps: Steps{
			Sync: Sync{
				Step:        Step{Enabled: true, Command: []string{emerge, "--sync"}},
				MinInterval: Duration(24 * time.Hour),
				AlwaysSync:  Entries{},
			},
			News: Step{Enabled: true, Command: []string{eselectProgram, "news", "read", "new"}},
			Update: Update{
				Step:    Step{Enabled: true, Command: []string{emerge}},
				Options: []string{optionVerbose, optionUpdate, "--deep", "--newuse", "--verbose-conflicts"},
				Target:  "@world",
				Exclude: Entries{},
			},
			LiveRebuild: LiveRebuild{
				Step:         Step{Enabled: true, Command: []string{emerge, optionOneshot}},
				Mode:         LiveRebuildAuto,
				Interval:     Duration(24 * time.Hour),
				SmartCommand: []string{"smart-live-rebuild"},
			},
			PreservedRebuild: Step{Enabled: true, Command: []string{emerge, "@preserved-rebuild"}},
			ConfigFiles: FileUpdates{
				Step:        Step{Enabled: true, Command: []string{"dispatch-conf"}},
				Mode:        FileUpdatesTool,
				DiffCommand: defaultDiff(),
				BackupDir:   "/var/lib/emergup/config-backups",
				ArchiveDir:  "/var/lib/emergup/config-archive",
				MergeCommand: []string{
					"sdiff", "--suppress-common-lines", "--output={output}", "{current}", "{new}",
				},
				DispatchConfArchive: "/etc/config-archive",
				VisualDiffCommand:   []string{},
				VisualMergeCommand:  []string{},
			},
			Depclean: Step{Enabled: true, Command: []string{emerge, "--depclean"}},
		},
		CustomSteps: CustomSteps{},
		Hooks:       Hooks{},
		Colors: Colors{
			Heading: parseStyle(t, "bold blue"),
			Prompt:  parseStyle(t, "bold cyan"),
			Success: parseStyle(t, "green"),
			Skip:    parseStyle(t, "yellow"),
			Failure: parseStyle(t, "bold red"),
			Notice:  parseStyle(t, "magenta"),
		},
		Runs: Runs{Keep: 10},
		AI: AI{
			Backend:       BackendNone,
			ClaudeCode:    ClaudeCodeBackend{Command: []string{claude, safeMode}},
			Command:       CommandBackend{Command: []string{}},
			API:           APIBackend{Model: "claude-opus-5-5", Effort: EffortMedium},
			Investigation: defaultInvestigation(),
		},
		Kernel: wantKernel(),
	}, Default())
}

// wantKernel is the default of `emergup kernel`.
func wantKernel() Kernel {
	return Kernel{
		Steps: KernelSteps{
			Sources: KernelSources{
				Step:     Step{Enabled: true, Command: []string{emerge}},
				Options:  []string{optionVerbose, optionUpdate, optionOneshot},
				Packages: Entries{linuxHeaders},
			},
			Select: KernelSelect{Tree: SelectAsk, Command: []string{eselectProgram, "kernel", "set"}},
			Backup: KernelBackup{Enabled: true, BackupDir: "/var/lib/emergup/kernel-backups"},
			Configure: KernelConfigure{
				Step:              Step{Enabled: true, Command: []string{makeProgram, "olddefconfig"}},
				Tool:              []string{makeProgram, "menuconfig"},
				HelpCommand:       []string{makeProgram, "helpnewconfig"},
				DiffCommand:       defaultDiff(),
				VisualDiffCommand: []string{},
			},
			Build: KernelBuild{Step: Step{Enabled: true, Command: []string{makeProgram}}, PortageMakeopts: true},
			Modules: KernelModules{
				Step:                     Step{Enabled: true, Command: []string{makeProgram, modulesInstall}},
				RebuildCommand:           []string{emerge, optionOneshot, "--usepkg=n", moduleRebuild},
				UnpackagedRebuildCommand: []string{},
			},
			Install: KernelInstall{
				Step: Step{Enabled: true, Command: []string{makeProgram, "install"}}, ListedDirs: Entries{bootDir},
			},
			Initramfs: KernelInitramfs{Enabled: true, Command: []string{}, Image: defaultImage},
			Bootloader: KernelBootloader{
				Enabled: true, Command: []string{"grub-mkconfig", "-o", grubConfigFile}, CheckFiles: Entries{grubConfigFile},
			},
			Clean: KernelClean{Step: Step{Enabled: true, Command: []string{emerge}}, Keep: 3, Cleaner: []string{}},
		},
		Hooks:  Hooks{},
		Revert: KernelRevert{Hooks: Hooks{}},
	}
}

func TestDefaultReturnsIndependentValues(t *testing.T) {
	t.Parallel()

	first := Default()
	require.NotEmpty(t, first.Steps.Update.Options)
	require.NotEmpty(t, first.Steps.Sync.Command)

	first.Steps.Update.Options[0] = "--changed"
	first.Steps.Update.Exclude = append(first.Steps.Update.Exclude, "app-misc/example")
	first.Steps.Sync.Command[0] = "changed"

	second := Default()
	assert.Equal(t, "--verbose", second.Steps.Update.Options[0])
	assert.Empty(t, second.Steps.Update.Exclude)
	assert.Equal(t, emerge, second.Steps.Sync.Command[0])
}
