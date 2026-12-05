// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// revertHook is a hook of `emergup kernel revert` that a file adds, and
// keyRevertHookAt the place of the revert's hook h of the validation cases.
const (
	revertHook      = "[kernel.revert.hooks.backup]\nat = \"before-uninstall\"\ncommand = [\"fresh\", \"1d\"]\n"
	keyRevertHookAt = "kernel.revert.hooks.h.at"
)

func TestKernelRevertStepNamesAreItsStepsInOrder(t *testing.T) {
	t.Parallel()

	assert.Equal(t, []string{"select", "modules", "uninstall", "bootloader"}, KernelRevertStepNames())
}

func TestDefaultRevertHasNoHooks(t *testing.T) {
	t.Parallel()

	assert.Equal(t, Hooks{}, Default().Kernel.Revert.Hooks)
}

func TestLoadKeepsTheHooksOfTheRevertApart(t *testing.T) {
	t.Parallel()

	cfg, err := Load(t.Context(), fstest.MapFS{
		MainFile:          file(kernelHook),
		dropIn("10.toml"): file(revertHook + "elevated = true\n"),
		dropIn("20.toml"): file("[kernel.revert.hooks.backup]\non-failure = \"ask\"\nremedy = [\"backup\"]\n"),
	})
	require.NoError(t, err)

	assert.Empty(t, cfg.Hooks, "the hooks of a run")
	assert.Equal(t, Hooks{
		backupName: hookWith("before-select", []string{freshCheck, "3d"}, nil),
	}, cfg.Kernel.Hooks, "the hooks of the upgrade")
	assert.Equal(t, Hooks{
		backupName: hookWith("before-uninstall", []string{freshCheck, "1d"}, func(h *Hook) {
			h.Elevated, h.OnFailure, h.Remedy = true, HookAsk, []string{"backup"}
		}),
	}, cfg.Kernel.Revert.Hooks)
}

func TestLoadAcceptsEveryPlaceOfARevertHook(t *testing.T) {
	t.Parallel()

	for _, step := range append([]string{RunName}, KernelRevertStepNames()...) {
		for _, when := range []string{hookBefore, hookAfter} {
			place := when + "-" + step

			cfg, err := Load(t.Context(), fstest.MapFS{
				MainFile: file("[kernel.revert.hooks.h]\nat = \"" + place + "\"\ncommand = [\"x\"]\n"),
			})
			require.NoError(t, err, place)
			assert.Equal(t, HookPlace(place), cfg.Kernel.Revert.Hooks["h"].At)
		}
	}
}

func TestLoadReportsWhereEachRevertHookProblemIs(t *testing.T) {
	t.Parallel()

	const revertSteps = `expected "before-" or "after-" followed by run or a step of emergup kernel revert ` +
		"(select, modules, uninstall, bootloader)"

	tests := []struct {
		name    string
		content string
		line    int
		column  int
		key     string
		want    string
	}{
		{
			"step of the upgrade", "[kernel.revert.hooks.h]\nat = \"before-clean\"\ncommand = [\"x\"]\n",
			2, 1, keyRevertHookAt, `unknown hook place "before-clean", ` + revertSteps,
		},
		{
			"step of the revert for the upgrade", "[kernel.hooks.h]\nat = \"after-uninstall\"\ncommand = [\"x\"]\n",
			2, 1, keyKernelHookAt, `unknown hook place "after-uninstall", expected "before-" or "after-" ` +
				"followed by run or a step of emergup kernel (",
		},
		{
			noBeforeOrAfter, "[kernel.revert.hooks.h]\nat = \"modules\"\ncommand = [\"x\"]\n",
			2, 1, keyRevertHookAt, `unknown hook place "modules", ` + revertSteps,
		},
		{
			nameWithCapitals, "[kernel.revert.hooks.Undo]\nat = \"after-run\"\ncommand = [\"x\"]\n",
			2, 1, "kernel.revert.hooks.Undo", `hook name "Undo": use lowercase letters, digits and dashes`,
		},
		{
			emptyProgram, "[kernel.revert.hooks.h]\nat = \"after-run\"\ncommand = [\"\"]\n",
			3, 1, "kernel.revert.hooks.h.command", emptyProgram,
		},
		{
			remedyOfZero, "[kernel.revert.hooks.h]\nat = \"after-run\"\ncommand = [\"x\"]\non-failure = \"ask\"\n" +
				"remedy = [\"fix\"]\nremedy-status = [0]\n",
			6, 1, "kernel.revert.hooks.h.remedy-status", "exit status 0 is a check that passes",
		},
		{
			"steps of the revert", "[kernel.revert.steps.select]\nenabled = false\n",
			1, 2, "kernel.revert.steps.select", unknownKey,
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

func TestLoadReportsARevertHookThatRunsWithoutAPlaceOrACommand(t *testing.T) {
	t.Parallel()

	_, err := Load(t.Context(), fstest.MapFS{
		dropIn("10-hooks.toml"): file("[kernel.revert.hooks.h]\nelevated = true\n\n" +
			"[kernel.revert.hooks.off]\nenabled = false\n"),
	})

	list := problems(t, err)
	require.Len(t, list, 2)
	assert.Equal(t, "/etc/emergup/config.d/10-hooks.toml: kernel.revert.hooks.h.at: "+
		`missing: say where the hook runs, such as at = "before-uninstall"`, list[0].Error())
	assert.Equal(t, "kernel.revert.hooks.h.command", list[1].Key)
}

func TestWriteTOMLReadsBackTheRevertHooks(t *testing.T) {
	t.Parallel()

	cfg, origins, err := Inspect(t.Context(), fstest.MapFS{
		MainFile:          file(revertHook),
		dropIn("10.toml"): file("[kernel.revert.hooks.off]\nenabled = false\n"),
	})
	require.NoError(t, err)

	out := shown(t, cfg, origins)
	assert.Contains(t, out, "[kernel.revert.hooks.backup]\nenabled = true  # default\n"+
		"at = \"before-uninstall\"  # "+shownMain+"\n")
	assert.Contains(t, out, "[kernel.revert.hooks.off]\nenabled = false  # "+shownDropIn+"\n")

	back, err := Load(t.Context(), fstest.MapFS{MainFile: file(out)})
	require.NoError(t, err)
	assert.Equal(t, cfg, back)
}
