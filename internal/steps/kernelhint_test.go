// SPDX-License-Identifier: GPL-3.0-or-later

package steps_test

import (
	"io/fs"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/OrbintSoft/emergup/internal/config"
	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/runner/runnertest"
	"github.com/OrbintSoft/emergup/internal/ui"
)

// The packages that the runs of hintRun hold back.
const (
	newerSources  = "sys-kernel/gentoo-sources-6.12.10"
	nvidiaUpdate  = "x11-drivers/nvidia-drivers-565.77"
	sourcesLine   = "[ebuild  NS    ] " + newerSources + ":6.12.10::gentoo [6.12.5:6.12.5::gentoo]\n"
	nvidiaLine    = "[ebuild     U  ] " + nvidiaUpdate + "::gentoo [560.35::gentoo]\n"
	newerKernel   = newerSources + " is a newer version of the running kernel's sources: emergup kernel builds it"
	twoHeldBack   = "2 excluded packages have an update:"
	sourcesOlder  = "[ebuild  NS    ] sys-kernel/gentoo-sources-6.12.3:6.12.3::gentoo [6.12.5:6.12.5::gentoo]\n"
	sourcesSame   = "[ebuild  NS    ] " + runningPackage + ":6.12.5::gentoo [6.12.3:6.12.3::gentoo]\n"
	otherSources  = "[ebuild  NS    ] sys-kernel/vanilla-sources-6.13:6.13::gentoo [6.12.5:6.12.5::gentoo]\n"
	olderUpdate   = "sys-kernel/gentoo-sources-6.12.3"
	otherUpdate   = "sys-kernel/vanilla-sources-6.13"
	inheritsOfAll = "kernel-2 toolchain-funcs\n"
)

// hintRun returns a run of an update that succeeds, on the system of
// newKernelRun, whose check of the excluded packages shows pretend; its
// runner then gives answers.
func hintRun(t *testing.T, pretend string, answers ...runnertest.Answer) *updateRun {
	t.Helper()

	run := newUpdateRun(t, "pretend_two.txt", ui.KeyEnter)
	run.cfg.Exclude = config.Entries{kernelSources, nvidiaDrivers}
	run.root = fstest.MapFS{
		runningBuild:    {Data: []byte(runningTree), Mode: fs.ModeSymlink},
		runningInherits: {Data: []byte(inheritsOfAll)},
	}
	run.runner.Script(append([]runnertest.Answer{{}, printed(pretend)}, answers...)...)

	return run
}

func TestUpdateSaysThatEmergupKernelBuildsTheNewerSources(t *testing.T) {
	t.Parallel()

	run := hintRun(t, nvidiaLine+sourcesLine, found()...)

	outcome := run.step(t).Run(t.Context(), run.env())
	assert.Equal(t, pipeline.Succeeded, outcome.Status)
	assert.Equal(t, []pipeline.Note{
		{Text: twoHeldBack, Rows: []string{nvidiaUpdate, newerSources}},
		{Text: newerKernel, Rows: nil},
	}, outcome.Notes)

	commands := run.runner.Commands()
	require.Len(t, commands, 6, "the pretend, the update, the check, then the running kernel's queries")
	assert.Equal(t, queries(), commands[3:], "unprivileged")
}

func TestUpdateSaysNothingOfAKernelThatEmergupKernelWouldNotBuild(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		pretend string
		answers []runnertest.Answer
		change  func(fstest.MapFS)
		held    string
	}{
		{"another package", nvidiaLine, found(), nil, nvidiaUpdate},
		{"other sources", otherSources, found(), nil, otherUpdate},
		{"older sources", sourcesOlder, found(), nil, olderUpdate},
		{"the running kernel's version", sourcesSame, found(), nil, runningPackage},
		{"a release that is not found", sourcesLine, []runnertest.Answer{exited(1)}, nil, newerSources},
		{
			"a tree that is not found",
			sourcesLine,
			[]runnertest.Answer{printed(runningRelease + "\n")},
			func(root fstest.MapFS) { delete(root, runningBuild) },
			newerSources,
		},
		{
			"a tree no package owns",
			sourcesLine,
			[]runnertest.Answer{printed(runningRelease + "\n"), exited(1)},
			nil,
			newerSources,
		},
		{
			"a distribution kernel",
			sourcesLine,
			found(),
			func(root fstest.MapFS) { root[runningInherits].Data = []byte("kernel-install\n") },
			newerSources,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := hintRun(t, tt.pretend, tt.answers...)
			if tt.change != nil {
				tt.change(run.root)
			}

			outcome := run.step(t).Run(t.Context(), run.env())
			assert.Equal(t, pipeline.Succeeded, outcome.Status)
			assert.Equal(t, []pipeline.Note{{Text: oneHeldBack, Rows: []string{tt.held}}}, outcome.Notes)
		})
	}
}

func TestUpdateLooksForTheRunningKernelOnlyWithAPackageHeldBack(t *testing.T) {
	t.Parallel()

	run := hintRun(t, "[ebuild   R    ] dev-libs/same-3.0::gentoo\n")

	outcome := run.step(t).Run(t.Context(), run.env())
	assert.Empty(t, outcome.Notes)
	assert.Len(t, run.runner.Commands(), 3, "the pretend, the update and the check")
}
