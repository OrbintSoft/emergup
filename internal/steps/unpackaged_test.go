// SPDX-License-Identifier: GPL-3.0-or-later

package steps_test

import (
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/runner/runnertest"
	"github.com/OrbintSoft/emergup/internal/steps"
	"github.com/OrbintSoft/emergup/internal/ui"
)

// The modules of the running kernel of the tests that no package
// installed, a module of a package, and the files of the new kernel's.
const (
	nvidiaModule    = runningModules + "/kernel/drivers/video/nvidia.ko"
	nvidiaDrmModule = runningModules + "/kernel/drivers/video/nvidia-drm.ko"
	packagedModule  = runningModules + "/extra/wl.ko"
	newNvidia       = "lib/modules/" + newRelease + "/kernel/drivers/video/nvidia.ko"
	newNvidiaDrm    = "lib/modules/" + newRelease + "/kernel/drivers/video/nvidia-drm.ko"
	driverRun       = "/srv/driver.run"
	kernelNameArg   = "--kernel-name={release}"
	dkmsProgram     = "dkms"
	nvidiaInstaller = "nvidia-installer"
	unpackagedBuilt = "==> the modules that no package installed are built for " + newRelease + ": nvidia, nvidia-drm\n"
	missingNvidia   = newRelease + " has no module for nvidia, nvidia-drm, which no package installed"
	// rows say the modules that the new kernel lacks, and how to rebuild
	// them; inThisStep, that nothing rebuilt them.
	rows = "==> the modules that no package installed have none of the same name for " + newRelease + ":\n" +
		"    " + nvidiaDrmModule + "\n    " + nvidiaModule + "\n" +
		"==> rebuild them for " + newRelease + " with what installed them, then run the step again, " +
		"or go on without them\n"
	inThisStep = "==> unpackaged-rebuild-command, in [kernel.steps.modules], rebuilds them in this step\n"
)

// The commands of the modules step of unpackagedRun.
//
//nolint:gochecknoglobals // The commands every modules step of unpackagedRun runs.
var (
	allRunningOwners = runner.Command{
		Args: ownersArgs(runningModules, packagedModule, nvidiaDrmModule, nvidiaModule), Mode: runner.Query,
	}
	driverRebuild = runner.Command{
		Args: []string{"sh", driverRun, "--kernel-name=" + newRelease}, Mode: runner.Stream, Root: true,
	}
	dkmsRebuild = runner.Command{
		Args: []string{dkmsProgram, "autoinstall", "-k", newRelease}, Mode: runner.Stream, Root: true,
	}
)

// unpackagedRun returns a moduleFilesRun whose running kernel has, besides
// two modules of its own, listed in its modules.order, one compressed, the
// module of a package and two modules that no package installed, nvidia
// and nvidia-drm, and a link to one of them, which is no module of its
// own; the new kernel has its own two modules. Its runner answers the
// query at the start with start, when there is one.
func unpackagedRun(t *testing.T, start ...runnertest.Answer) *kernelRun {
	t.Helper()

	run := moduleFilesRun(t, "kernel/drivers/net/e1000e.ko\nkernel/fs/fuse.ko\n", []string{
		runningModules + "/kernel/drivers/net/e1000e.ko.zst", runningModules + "/kernel/fs/fuse.ko",
		packagedModule, nvidiaDrmModule, nvidiaModule,
		"/lib/modules/" + newRelease + "/kernel/drivers/net/e1000e.ko.zst",
		"/lib/modules/" + newRelease + "/kernel/fs/fuse.ko",
	}, start...)
	run.root[runningModules[1:]+"/weak-updates/nvidia.ko"] = &fstest.MapFile{
		Data: []byte("../kernel/drivers/video/nvidia.ko"), Mode: fs.ModeSymlink,
	}

	return run
}

// moduleFilesRun returns a modulesRun with the module files files, whose
// running kernel's modules.order lists order. Its runner answers, in the
// order the run asks them, the queries that find the running kernel, the
// query of the start with start, which the run asks when nothing would
// rebuild the modules that no package installed, and that of the trees.
func moduleFilesRun(t *testing.T, order string, files []string, start ...runnertest.Answer) *kernelRun {
	t.Helper()

	run := newKernelRun(t, ui.KeyEnter)
	run.runner.Script(start...)
	withTrees(run, treesOwned)
	run.root[newReleaseFile] = &fstest.MapFile{Data: []byte(newRelease + "\n")}

	for _, file := range files {
		run.root[file[1:]] = &fstest.MapFile{Data: []byte("module\n")}
	}

	run.root[runningModules[1:]+"/modules.order"] = &fstest.MapFile{Data: []byte(order)}

	return run
}

// ownedWl is what qfile says of the modules of unpackagedRun: the package
// of wl.ko owns it and the directory of the running kernel's modules.
func ownedWl() runnertest.Answer {
	return printed(broadcomSta + "-6.30.223.271-r7: " + runningModules + "\n" +
		broadcomSta + "-6.30.223.271-r7: " + packagedModule + "\n")
}

// withNewNvidia makes command write the new kernel's nvidia modules, as
// one that rebuilds them would: nvidia-drm.ko is there already.
func withNewNvidia(run *kernelRun, command runner.Command) {
	run.root[newNvidiaDrm] = &fstest.MapFile{Data: []byte("module\n")}
	run.writes = map[string][2]string{strings.Join(command.Args, " "): {newNvidia, "module\n"}}
}

func TestModulesRebuildsTheModulesNoPackageInstalled(t *testing.T) {
	t.Parallel()

	run := unpackagedRun(t)
	run.cfg.Kernel.Steps.Modules.UnpackagedRebuildCommand = []string{"sh", driverRun, kernelNameArg}
	withNewNvidia(run, driverRebuild)

	outcome, commands := modulesInstalled(t, run, []runnertest.Answer{
		ownedWl(), exited(0), exited(0), owning(newModules, broadcomSta+"-6.30.223.271-r7"), exited(0),
	})
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{allRunningOwners, installModules, rebuildModules, newOwners, driverRebuild},
		commands, "the modules of the packages rebuilt first, then the others, as root")
	assert.Equal(t, "==> the external modules of 1 package are built for 6.12.8-gentoo: "+broadcomSta+"\n"+
		unpackagedBuilt, run.out.String())
}

func TestModulesRebuildsThemWithDKMSWhenItIsInstalled(t *testing.T) {
	t.Parallel()

	run := unpackagedRun(t)
	run.root["usr/sbin/dkms"] = &fstest.MapFile{Data: []byte("#!/bin/sh\n"), Mode: 0o755}
	run.root["lib/modules/"+newRelease+"/extra/wl.ko"] = &fstest.MapFile{Data: []byte("module\n")}
	withNewNvidia(run, dkmsRebuild)

	outcome, commands := modulesInstalled(t, run, []runnertest.Answer{noOwners(), exited(0), exited(0)})
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{
		{Args: ownersArgs(runningModules, packagedModule, nvidiaDrmModule, nvidiaModule), Mode: runner.Query},
		installModules, dkmsRebuild,
	}, commands, "no package to rebuild: wl.ko is one of them too")
	assert.Equal(t, "==> DKMS is installed: dkms rebuilds for "+newRelease+
		" the modules that no package installed: nvidia, nvidia-drm, wl\n"+
		"==> the modules that no package installed are built for "+newRelease+": nvidia, nvidia-drm, wl\n",
		run.out.String())
}

func TestModulesAreFoundByNameWhateverTheirDirectoryAndCompression(t *testing.T) {
	t.Parallel()

	run := unpackagedRun(t, ownedWl())
	run.root["lib/modules/"+newRelease+"/video/nvidia.ko.xz"] = &fstest.MapFile{Data: []byte("module\n")}
	run.root["lib/modules/"+newRelease+"/updates/nvidia-drm.ko.zst"] = &fstest.MapFile{Data: []byte("module\n")}

	outcome, commands := modulesInstalled(t, run, []runnertest.Answer{
		exited(0), exited(0), owning(newModules, broadcomSta+"-6.30.223.271-r7"),
	})
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{installModules, rebuildModules, newOwners}, commands,
		"nothing set to rebuild them: the modules found at the start")
	assert.Contains(t, run.out.String(), unpackagedBuilt)
}

func TestModulesFailsWhenTheNewKernelLacksTheModulesNoPackageInstalled(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		setUp func(run *kernelRun)
		// ran is the command that ran to rebuild them, if any; without
		// one, the modules are found at the start.
		ran  *runner.Command
		want string
	}{
		{"when nothing would rebuild them", func(*kernelRun) {}, nil, rows + inThisStep},
		{
			"when NVIDIA's installer is installed", func(run *kernelRun) {
				run.onPath = append(run.onPath, nvidiaInstaller)
			},
			nil,
			rows + inThisStep + "==> NVIDIA's driver: the installer of its version, NVIDIA-Linux-<arch>-<version>.run, " +
				"rebuilds them with --kernel-modules-only --kernel-name=" + newRelease + "\n",
		},
		{
			"when the command did not rebuild them", func(run *kernelRun) {
				run.cfg.Kernel.Steps.Modules.UnpackagedRebuildCommand = []string{"sh", driverRun, kernelNameArg}
			},
			&driverRebuild,
			rows + "==> unpackaged-rebuild-command, sh " + driverRun + " '" + kernelNameArg + "', " +
				"ran without rebuilding them\n",
		},
		{
			"when DKMS did not rebuild them", func(run *kernelRun) {
				run.onPath = append(run.onPath, dkmsProgram)
			},
			&dkmsRebuild,
			"==> DKMS is installed: dkms rebuilds for " + newRelease +
				" the modules that no package installed: nvidia, nvidia-drm\n" + rows +
				"==> dkms autoinstall did not rebuild them: unpackaged-rebuild-command, in [kernel.steps.modules], " +
				"runs instead of it\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run, answers, want := lackingRun(t, tt.ran)
			tt.setUp(run)

			outcome, commands := modulesInstalled(t, run, answers)
			assert.Equal(t, pipeline.Fail(missingNvidia), outcome)
			assert.Equal(t, want, commands)
			assert.Equal(t, "==> the external modules of 1 package are built for 6.12.8-gentoo: "+broadcomSta+"\n"+
				tt.want, run.out.String())
		})
	}
}

// lackingRun returns an unpackagedRun whose new kernel lacks the modules
// that no package installed, with the answers of its modules step and the
// commands it runs, after the packages' rebuild ran, when there is one,
// that which rebuilds them; without one, the modules are found at the
// start.
func lackingRun(t *testing.T, ran *runner.Command) (*kernelRun, []runnertest.Answer, []runner.Command) {
	t.Helper()

	built := owning(newModules, broadcomSta+"-6.30")

	if ran == nil {
		return unpackagedRun(t, ownedWl()), []runnertest.Answer{exited(0), exited(0), built},
			[]runner.Command{installModules, rebuildModules, newOwners}
	}

	return unpackagedRun(t), []runnertest.Answer{ownedWl(), exited(0), exited(0), built, exited(0)},
		[]runner.Command{allRunningOwners, installModules, rebuildModules, newOwners, *ran}
}

func TestModulesFailsWhenTheCommandThatRebuildsThemFails(t *testing.T) {
	t.Parallel()

	run := unpackagedRun(t)
	run.cfg.Kernel.Steps.Modules.UnpackagedRebuildCommand = []string{"sh", driverRun, kernelNameArg}

	outcome, commands := modulesInstalled(t, run, []runnertest.Answer{
		ownedWl(), exited(0), exited(0), owning(newModules, broadcomSta+"-6.30"), exited(1),
	})
	assert.Equal(t, pipeline.Fail("sh exited with status 1"), outcome)
	assert.Equal(t, []runner.Command{allRunningOwners, installModules, rebuildModules, newOwners, driverRebuild},
		commands)
}

func TestModulesRunAgainGoesOnFromWhatFailed(t *testing.T) {
	t.Parallel()

	run := unpackagedRun(t, ownedWl())
	all := run.steps(t)
	require.Equal(t, pipeline.Success(), stepNamed(t, all, selectName).Run(t.Context(), run.env()))

	step := stepNamed(t, all, modulesName)
	before := len(run.runner.Commands())

	run.runner.Script(exited(0), exited(0), owning(newModules, broadcomSta+"-6.30"))
	require.Equal(t, pipeline.Fail(missingNvidia), step.Run(t.Context(), run.env()), "nothing rebuilt them")

	run.root[newNvidia] = &fstest.MapFile{Data: []byte("module\n")}
	run.root[newNvidiaDrm] = &fstest.MapFile{Data: []byte("module\n")}
	run.out.Reset()

	assert.Equal(t, pipeline.Success(), step.Run(t.Context(), run.env()), "rebuilt by hand meanwhile")
	assert.Equal(t, []runner.Command{installModules, rebuildModules, newOwners},
		plain(run.runner.Commands()[before:]), "nothing run again: make modules_install would remove "+
			"what was rebuilt under kernel/, and the packages' modules are built")
	assert.Equal(t, "==> an earlier attempt installed the new kernel's modules: make modules_install does not run "+
		"again, as it removes those under /lib/modules/"+newRelease+"/kernel\n"+
		"==> an earlier attempt built the external modules of "+broadcomSta+" for "+newRelease+"\n"+
		unpackagedBuilt, run.out.String())
}

func TestModulesSaysWhenTheRunningKernelHasNoModulesOrder(t *testing.T) {
	t.Parallel()

	run := unpackagedRun(t)
	delete(run.root, runningModules[1:]+"/"+"modules.order")

	outcome, commands := modulesInstalled(t, run, []runnertest.Answer{noOwners(), exited(0)})
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{runningOwners, installModules}, commands, "no module asked about")

	note := "the running kernel's modules have no modules.order in " + runningModules +
		": emergup cannot tell those that no package installed from the kernel's own, and checks none of them"
	assert.Equal(t, "==> "+note+"\n"+nothingRebuilt, run.out.String())

	run.runner.Script(found()...)
	step := run.step(t, modulesName)
	run.runner = runnertest.Fake{}
	run.runner.Script(noOwners())

	lines, err := step.Pretend(t.Context(), run.env())
	require.NoError(t, err)
	assert.Equal(t, []string{
		pretendInstall, note,
		"no package has modules for the running kernel, 6.12.5-gentoo: nothing to rebuild",
	}, lines)
}

func TestModulesRunAgainInstallsTheModulesWhenTheInstallFailed(t *testing.T) {
	t.Parallel()

	run := modulesRun(t)

	outcome, commands := modulesInstalled(t, run,
		[]runnertest.Answer{noOwners(), exited(2)}, []runnertest.Answer{exited(0)})
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{runningOwners, installModules, installModules}, commands)
	assert.Equal(t, nothingRebuilt, run.out.String())
}

func TestModulesPretendNamesTheModulesNoPackageInstalled(t *testing.T) {
	t.Parallel()

	withCommand := func(run *kernelRun) {
		run.cfg.Kernel.Steps.Modules.UnpackagedRebuildCommand = []string{"sh", driverRun, kernelNameArg}
	}
	byCommand := "then, for the modules that no package installed, nvidia, nvidia-drm, would run, as root, with the " +
		"new kernel's release in place of {release}: sh " + driverRun + " '" + kernelNameArg + "', and check " +
		"that the new kernel has a module of the same name for each"

	tests := []struct {
		name  string
		setUp func(run *kernelRun)
		start []runnertest.Answer // the answer at the start, when asked
		line  string
	}{
		{"with the command", withCommand, nil, byCommand},
		{
			"with the command, DKMS installed", func(run *kernelRun) {
				withCommand(run)
				run.onPath = append(run.onPath, dkmsProgram)
			}, nil, byCommand,
		},
		{
			"with DKMS", func(run *kernelRun) { run.onPath = append(run.onPath, dkmsProgram) },
			nil,
			"then, for the modules that no package installed, nvidia, nvidia-drm, would run, as root, with the new " +
				"kernel's release in place of {release}: dkms autoinstall -k '{release}', and check " +
				"that the new kernel has a module of the same name for each",
		},
		{
			"with nothing to rebuild them", func(*kernelRun) {},
			[]runnertest.Answer{ownedWl()},
			"then would check that the new kernel has a module of the same name for each of the modules that no " +
				"package installed, nvidia, nvidia-drm: nothing would rebuild them, with no unpackaged-rebuild-command " +
				"and DKMS not installed",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := unpackagedRun(t, tt.start...)
			tt.setUp(run)
			step := run.step(t, modulesName)
			run.runner = runnertest.Fake{}
			run.runner.Script(ownedWl())

			lines, err := step.Pretend(t.Context(), run.env())
			require.NoError(t, err)
			assert.Equal(t, []string{
				pretendInstall,
				"then would rebuild the external modules of " + broadcomSta + " for the new kernel, as root: " +
					"emerge --oneshot --usepkg=n @module-rebuild, and check that each has modules for it",
				tt.line,
			}, lines)
			assert.Equal(t, []runner.Command{allRunningOwners}, run.runner.Commands(), "nothing run but the query")
		})
	}
}

func TestModulesNamesNVIDIAsInstallerForItsModulesAlone(t *testing.T) {
	t.Parallel()

	hint := "NVIDIA's driver: the installer of its version"

	tests := []struct {
		name    string
		missing string
		hinted  bool
	}{
		{"for another module", "wl", false},
		{"for nvidia alone", "nvidia", true},
		{"for another of its modules alone", "nvidia-uvm", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := moduleFilesRun(t, "kernel/fs/fuse.ko\n", []string{runningModules + "/misc/" + tt.missing + ".ko"},
				noOwners())
			run.onPath = append(run.onPath, nvidiaInstaller)

			outcome, _ := modulesInstalled(t, run, []runnertest.Answer{exited(0)})
			assert.Equal(t, pipeline.Fail(newRelease+" has no module for "+tt.missing+", which no package installed"),
				outcome)

			if tt.hinted {
				assert.Contains(t, run.out.String(), hint)
			} else {
				assert.NotContains(t, run.out.String(), hint)
			}
		})
	}
}

func TestModulesPretendWithoutPackagesNamesTheModulesNoPackageInstalled(t *testing.T) {
	t.Parallel()

	run := unpackagedRun(t, noOwners())
	step := run.step(t, modulesName)
	run.runner = runnertest.Fake{}
	run.runner.Script(noOwners())

	lines, err := step.Pretend(t.Context(), run.env())
	require.NoError(t, err)
	assert.Equal(t, []string{
		pretendInstall,
		"then would check that the new kernel has a module of the same name for each of the modules that no " +
			"package installed, nvidia, nvidia-drm, wl: nothing would rebuild them, with no unpackaged-rebuild-command " +
			"and DKMS not installed",
	}, lines, "no package to rebuild")
}

func TestModulesNamesAModuleInTwoDirectoriesOnce(t *testing.T) {
	t.Parallel()

	run := moduleFilesRun(t, "kernel/fs/fuse.ko\n", []string{
		runningModules + "/kernel/drivers/video/nvidia.ko", runningModules + "/updates/nvidia.ko.zst", "/" + newNvidia,
	}, noOwners())

	outcome, _ := modulesInstalled(t, run, []runnertest.Answer{exited(0)})
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, "==> the modules that no package installed are built for "+newRelease+": nvidia\n", run.out.String())
}

func TestKernelSaysAtTheStartTheModulesThatNothingWouldRebuild(t *testing.T) {
	t.Parallel()

	run := unpackagedRun(t, ownedWl())
	run.steps(t)

	assert.Equal(t, "==> the running kernel has modules that no package installed, nvidia, nvidia-drm, and nothing "+
		"would rebuild them for the new kernel: set unpackaged-rebuild-command, in [kernel.steps.modules], or the "+
		"modules step fails without them\n", run.out.String())
	assert.Equal(t, []runner.Command{unameQuery, treeOwner, databaseQuery, allRunningOwners},
		plain(run.runner.Commands()), "the modules asked about after the running kernel is found")
}

func TestKernelSaysNothingAtTheStartWhenTheModulesWouldBeRebuilt(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		setUp func(run *kernelRun)
		// asked is whether the run asks Portage about the modules.
		asked bool
	}{
		{"with the command", func(run *kernelRun) {
			run.cfg.Kernel.Steps.Modules.UnpackagedRebuildCommand = []string{"sh", driverRun, kernelNameArg}
		}, false},
		{"with DKMS", func(run *kernelRun) { run.onPath = append(run.onPath, dkmsProgram) }, false},
		{"with the step off", func(run *kernelRun) { run.cfg.Kernel.Steps.Modules.Enabled = false }, false},
		{"with the kernel's own modules alone", func(run *kernelRun) {
			for _, file := range []string{packagedModule, nvidiaDrmModule, nvidiaModule} {
				delete(run.root, file[1:])
			}
		}, false},
		{"with packages owning them all", func(run *kernelRun) {
			run.runner.Script(printed(broadcomSta + "-6.30: " + packagedModule + "\n" + nvidiaDrivers + "-580.95: " +
				nvidiaDrmModule + "\n" + nvidiaDrivers + "-580.95: " + nvidiaModule + "\n"))
		}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := newKernelRun(t)
			unpackaged := unpackagedRun(t)
			run.root = unpackaged.root
			tt.setUp(run)
			run.steps(t)

			assert.Empty(t, run.out.String())

			want := []runner.Command{unameQuery, treeOwner, databaseQuery}
			if tt.asked {
				want = append(want, allRunningOwners)
			}

			assert.Equal(t, want, plain(run.runner.Commands()))
		})
	}
}

func TestKernelEndsAtTheStartWhenItCannotAskAboutTheModules(t *testing.T) {
	t.Parallel()

	run := unpackagedRun(t, exited(2))

	_, err := steps.Kernel(t.Context(), run.env(), run.cfg, steps.Options{RunDir: kernelRunDir})
	require.EqualError(t, err, modulesNotFound+"the running kernel: qfile exited with status 2")
}
