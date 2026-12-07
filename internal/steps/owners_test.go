// SPDX-License-Identifier: GPL-3.0-or-later

package steps_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/runner/runnertest"
)

// slowly is what ends the line that says that portageq owners looks for
// the packages of some files.
const slowly = ": portageq owners takes a while; qfile, of app-portage/portage-utils, is faster\n"

// portageqOwners returns the query of portageq that names the packages
// that own files.
func portageqOwners(files ...string) runner.Command {
	return runner.Command{Args: append([]string{portageq, ownersQuery, "/"}, files...), Mode: runner.Query, Root: false}
}

// asPortageq returns owned, what qfile says of the files a package owns,
// as portageq owners says it.
func asPortageq(owned string) string {
	var said strings.Builder

	for line := range strings.Lines(owned) {
		pkg, file, _ := strings.Cut(strings.TrimSuffix(line, "\n"), ": ")
		said.WriteString(pkg + "\n\t" + file + "\n")
	}

	return said.String()
}

// withoutQfile takes qfile away from run, a selectRun, whose runner then
// answers as portageq the queries that find the running kernel and the
// packages of the trees, which owned names.
func withoutQfile(run *kernelRun, owned string) {
	run.onPath = nil
	run.runner = runnertest.Fake{}
	run.runner.Script(printed(runningRelease+"\n"), printed(asPortageq(runningPackage+": "+runningTree+"\n")),
		printed("/var/db/pkg\n"), printed(asPortageq(owned)))
}

func TestWithoutQfileTheKernelsTreesAreAskedOfPortageqSayingSoFirst(t *testing.T) {
	t.Parallel()

	run := selectRun(t, 'l', 'a')
	withoutQfile(run, treesOwned)

	assert.Equal(t, pipeline.Abort(aborted), run.step(t, selectName).Run(t.Context(), run.env()))
	assert.Equal(t, []runner.Command{
		unameQuery, portageqOwners(runningTree), databaseQuery,
		portageqOwners(treesQuery.Args[len(ownersArgs()):]...),
	}, run.runner.Commands())
	assert.Equal(t, "==> looking for the package of the running kernel's tree, "+runningTree+slowly+
		"==> looking for the packages of the kernel trees"+slowly+twoNewer+selectQuestion+"list the installed trees\n"+
		"    linux-5.15-broken    unknown  no package\n"+
		"    linux-6.11.2-old     6.11.2   no package\n"+
		"    linux-6.12.5-gentoo  6.12.5   sys-kernel/gentoo-sources-6.12.5, running\n"+
		"    linux-6.12.7-gentoo  6.12.7   sys-kernel/gentoo-sources-6.12.7, newer\n"+
		"    linux-6.12.8-gentoo  6.12.8   sys-kernel/gentoo-sources-6.12.8, newer\n"+
		selectQuestion+"abort the run\n", run.out.String(), "the packages as portageq names them")
}

func TestWithoutQfileTheExternalModulesAreAskedOfPortageqSayingSoFirst(t *testing.T) {
	t.Parallel()

	run := modulesRun(t)
	withoutQfile(run, treesOwned)

	outcome, commands := modulesInstalled(t, run, []runnertest.Answer{noOwners()})
	assert.Equal(t, pipeline.Success(), outcome)
	assert.Equal(t, []runner.Command{portageqOwners(runningModules), installModules}, commands)
	assert.Equal(t, "==> looking for the packages with modules for "+runningRelease+slowly+nothingRebuilt,
		run.out.String())
}

func TestWithoutQfileTheTreesCleanKeepsAreAskedOfPortageqSayingSoFirst(t *testing.T) {
	t.Parallel()

	run := cleanRun(t, 'y', 'y')
	withoutQfile(run, treesOwned)

	answers := cleanedFine()
	answers[1] = printed(asPortageq(secondOwned))

	_, commands := cleaned(t, run, nil, answers...)
	assert.Contains(t, commands, portageqOwners(secondTreeDir))
	assert.Contains(t, commands, portageqOwners(modulesOf(olderRelease), modulesOf(oldestRelease), olderTree))
	assert.Contains(t, run.out.String(), "==> looking for the packages of the trees of the kernels kept"+slowly)
	assert.Contains(t, run.out.String(), "==> looking for the packages of the kernels not kept"+slowly)
}

func TestWithoutQfileTheOwnerOfAConfigurationFileIsAskedOfPortageqSayingSoFirst(t *testing.T) {
	t.Parallel()

	run := newAIRun(t, "It renames an option.\n", 'e', 'y', 'p')
	run.withoutQfile = true
	run.runner.Script(answer(0, asPortageq(theOwner)))

	run.step(t).Run(t.Context(), run.env())
	assert.Equal(t, append(searches(fooConf), portageqOwners(fooConf)), plain(run.runner.Commands()))
	assert.Contains(t, run.out.String(), aiQuestion+"explain the update\n==> looking for the package of "+fooConf+slowly)

	require.Len(t, run.ai.Inputs(), 1)
	assert.Contains(t, run.ai.Inputs()[0], "\n## The file\n\n/etc/foo.conf, of app-misc/foo-1.1\n")
}

func TestALineOfQfileThatNamesNoFileIsPassedOver(t *testing.T) {
	t.Parallel()

	run := newKernelRun(t)
	run.runner = runnertest.Fake{}
	run.runner.Script(printed(runningRelease+"\n"), printed("a line of no file\n"+runningPackage+": "+runningTree+"\n"),
		printed("/var/db/pkg\n"))

	lines, err := run.step(t, sourcesName).Pretend(t.Context(), run.env())
	require.NoError(t, err)
	require.NotEmpty(t, lines)
	assert.Equal(t, "emerge --verbose --update --oneshot --pretend --color=n sys-kernel/gentoo-sources "+linuxHeaders,
		lines[0], "the package of the running kernel's tree, the first that qfile names with a file")
}
