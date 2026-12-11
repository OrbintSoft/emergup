// SPDX-License-Identifier: GPL-3.0-or-later

package steps_test

import (
	"io/fs"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/steps"
)

// The installkernel of the package database of the tests, and what emergup
// kernel says when nothing would make the new kernel's initramfs.
const (
	installkernelUse  = "var/db/pkg/sys-kernel/installkernel-70/USE"
	nothingWouldMake  = "nothing would make the new kernel's initramfs, which it "
	neitherInstalled  = ": neither dracut nor sys-kernel/installkernel with USE dracut or ugrd is installed"
	initramfsNotSetUp = ": install dracut, turn on the USE flag dracut or ugrd of sys-kernel/installkernel, " +
		"or set the command of [kernel.steps.initramfs]"
	needsOne = nothingWouldMake + "needs, as the running kernel has one, " + runningImage
)

// startRun returns a newKernelRun whose running kernel has an initramfs,
// without dracut, its installkernel installed with the USE flags use,
// unless use is "", and its runner answering the query of the package
// database after those that find the running kernel.
func startRun(t *testing.T, use string) *kernelRun {
	t.Helper()

	run := newKernelRun(t)
	run.root[relativeTo(runningImage)] = &fstest.MapFile{Data: []byte("running image")}

	if use != "" {
		run.root[installkernelUse] = &fstest.MapFile{Data: []byte(use + "\n")}
	}

	run.runner.Script(printed(vdbPath))

	return run
}

// started finds the steps of run as emergup kernel does when it starts,
// on root, nil for run's own; it returns the commands run and the error.
func started(t *testing.T, run *kernelRun, root fs.FS) ([]runner.Command, error) {
	t.Helper()

	env := run.env()
	if root != nil {
		env.Root = root
	}

	plan, err := steps.Kernel(t.Context(), env, run.cfg, steps.Options{})
	if err != nil {
		assert.Empty(t, plan)
	}

	return run.runner.Commands(), err
}

func TestKernelRefusesAnInitramfsThatNothingWouldMake(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		use  string
		root func(*kernelRun) fs.FS
		want string
	}{
		{"with installkernel without dracut or ugrd", "amd64 grub", nil, needsOne + neitherInstalled},
		{"without installkernel", "", nil, needsOne + neitherInstalled},
		{
			"when only root can see the running kernel's", "amd64",
			func(run *kernelRun) fs.FS { return bootRefused(run, fs.ErrPermission) },
			nothingWouldMake + "may need, as only root can see whether the running kernel has one, " + runningImage +
				neitherInstalled,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := startRun(t, tt.use)

			var root fs.FS
			if tt.root != nil {
				root = tt.root(run)
			}

			commands, err := started(t, run, root)
			require.ErrorIs(t, err, steps.ErrInitramfsNotSetUp)
			require.EqualError(t, err, tt.want+initramfsNotSetUp)
			assert.Equal(t, append(queries(), databaseQuery), commands, "nothing run but the queries, unprivileged")
		})
	}
}

func TestKernelRefusesNoInitramfsWhenAPackageOfAnotherNameHasTheFlags(t *testing.T) {
	t.Parallel()

	run := startRun(t, "")
	run.root["var/db/pkg/sys-kernel/installkernel-gentoo-9/USE"] = &fstest.MapFile{Data: []byte("dracut\n")}
	run.root["var/db/pkg/sys-kernel/-MERGING-installkernel-70/USE"] = &fstest.MapFile{Data: []byte("dracut\n")}
	run.root["var/db/pkg/sys-kernel/gentoo-sources-6.12.5/USE"] = &fstest.MapFile{Data: []byte("ugrd\n")}

	_, err := started(t, run, nil)
	require.ErrorIs(t, err, steps.ErrInitramfsNotSetUp, "installkernel-gentoo is another package")
}

// initramfsMaker is a system on which something would make the new
// kernel's initramfs, or that needs none: the USE flags of the
// installkernel of startRun, how the run is changed, and the commands
// run when it starts.
type initramfsMaker struct {
	name     string
	use      string
	change   func(*kernelRun)
	commands []runner.Command
}

// initramfsMakers are the systems on which emergup kernel starts, the new
// kernel's initramfs made or not needed.
func initramfsMakers() []initramfsMaker {
	return []initramfsMaker{
		{"with installkernel with dracut", "amd64 dracut grub", nil, append(queries(), databaseQuery)},
		{"with installkernel with ugrd", "ugrd", nil, append(queries(), databaseQuery)},
		{
			"with dracut on the PATH", "", func(run *kernelRun) { run.onPath = append(run.onPath, dracutProgram) },
			queries(),
		},
		{
			"with dracut in /usr/sbin", "", func(run *kernelRun) {
				run.root[sbinDracut] = &fstest.MapFile{Data: []byte("#!/bin/sh\n"), Mode: 0o755}
			},
			queries(),
		},
		{
			withACommand, "", func(run *kernelRun) {
				run.cfg.Kernel.Steps.Initramfs.Command = []string{"ugrd"}
			},
			queries(),
		},
		{
			"turned off", "", func(run *kernelRun) { run.cfg.Kernel.Steps.Initramfs.Enabled = false },
			queries(),
		},
		{
			runningHasNone, "", func(run *kernelRun) {
				delete(run.root, relativeTo(runningImage))
			},
			queries(),
		},
		{
			"when the running kernel's image is not a file", "", func(run *kernelRun) {
				run.root[relativeTo(runningImage)] = &fstest.MapFile{Mode: fs.ModeDir}
			},
			queries(),
		},
		{
			"when it takes another image", "", func(run *kernelRun) {
				run.cfg.Kernel.Steps.Initramfs.Image = "/efi/{release}/initrd"
			},
			queries(),
		},
	}
}

func TestKernelRefusesAnInitramfsWithoutAPackageOfTheCategoryOfInstallkernel(t *testing.T) {
	t.Parallel()

	run := newKernelRun(t)
	run.root[relativeTo(runningImage)] = &fstest.MapFile{Data: []byte("running image")}
	run.runner.Script(printed("/var/db/elsewhere\n"))

	_, err := started(t, run, nil)
	require.ErrorIs(t, err, steps.ErrInitramfsNotSetUp, "a database without sys-kernel has no installkernel")
}

func TestKernelTakesAnInitramfsThatSomethingMakes(t *testing.T) {
	t.Parallel()

	for _, tt := range initramfsMakers() {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := startRun(t, tt.use)
			if tt.change != nil {
				tt.change(run)
			}

			commands, err := started(t, run, nil)
			require.NoError(t, err)
			assert.Equal(t, tt.commands, commands, "the package database asked last, when nothing else tells")
		})
	}
}

func TestKernelFailsWhenItCannotTellWhetherSomethingMakesTheInitramfs(t *testing.T) {
	t.Parallel()

	failing := newKernelRun(t)
	failing.root[relativeTo(runningImage)] = &fstest.MapFile{Data: []byte("running image")}
	failing.runner.Script(exited(1))

	_, err := started(t, failing, nil)
	require.EqualError(t, err, "could not tell whether installkernel makes the initramfs: "+noDatabase)

	unreadable := startRun(t, "")
	unreadable.root[installkernelUse] = &fstest.MapFile{Mode: fs.ModeDir}

	_, err = started(t, unreadable, nil)
	require.ErrorContains(t, err, "could not tell whether installkernel makes the initramfs: ")
	require.NotErrorIs(t, err, steps.ErrInitramfsNotSetUp)

	broken := newKernelRun(t)
	broken.root[relativeTo(runningImage)] = &fstest.MapFile{Data: []byte("running image")}
	broken.root["var/db/broken/sys-kernel"] = &fstest.MapFile{Data: []byte("not a directory")}
	broken.runner.Script(printed("/var/db/broken\n"))

	_, err = started(t, broken, nil)
	require.ErrorContains(t, err, "could not tell whether installkernel makes the initramfs: "+
		"could not read the installed packages: ")

	blind := startRun(t, "")

	_, err = started(t, blind, bootRefused(blind, errIO))
	require.EqualError(t, err, runningUnknownAt+"stat boot/initramfs-6.12.5-gentoo.img: input/output error")
}
