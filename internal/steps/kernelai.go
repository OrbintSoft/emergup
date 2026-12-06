// SPDX-License-Identifier: GPL-3.0-or-later

package steps

import (
	"context"
	"fmt"
	"io/fs"
	"path"
	"strings"

	"github.com/OrbintSoft/emergup/internal/ai"
	"github.com/OrbintSoft/emergup/internal/pipeline"
)

// notKnown is what the AI is sent of what emergup could not find.
const notKnown = "not known"

// helps returns the AI actions of select's question, which offers newest:
// they explain what is new in it, in the conversation of the upgrade.
func (s selectStep) helps(env pipeline.Env, newest kernelTree) []ai.Help {
	return s.assistant.HelpsIn(s.upgrade.conversation, "what is new in "+newest.name,
		func(ctx context.Context) ai.Request { return ai.ExplainKernel(s.material(ctx, env, newest)...) },
		ai.Offers{Proposing: nil, Investigating: nil, Merging: nil, Setting: nil})
}

// material returns what an explanation of what is new in newest is about:
// the running kernel and newest, the ebuilds of their packages, and the
// options set in the running configuration. What cannot be had is said
// with env's printer, and left out.
func (s selectStep) material(ctx context.Context, env pipeline.Env, newest kernelTree) []ai.Part {
	running := s.upgrade.running

	parts := append([]ai.Part{runningKernelPart(running), newestTreePart(newest)},
		ebuildParts(ctx, env, running.pkg, newest.pkg)...)

	if part, found := runningOptionsPart(env, running.release); found {
		parts = append(parts, part)
	}

	return parts
}

// runningKernelPart returns the part of a request about the running
// kernel: its release, its tree and its package, or why they are not
// known.
func runningKernelPart(running runningKernel) ai.Part {
	tree, pkg := running.tree, running.pkg

	switch {
	case tree == "":
		tree, pkg = notKnown+": "+running.unknown, notKnown
	case pkg == "":
		pkg = notKnown + ": " + running.unknown
	}

	return ai.Part{Title: "The running kernel", Text: fields("Release", running.release, "Tree", tree, "Package", pkg)}
}

// newestTreePart returns the part of a request about the newest tree.
func newestTreePart(newest kernelTree) ai.Part {
	return treePart("The newest tree", newest)
}

// treePart returns the part of a request called title about tree: its
// directory, its version and its package.
func treePart(title string, tree kernelTree) ai.Part {
	pkg := tree.pkg
	if pkg == "" {
		pkg = notKnown + ": no package owns it"
	}

	return ai.Part{Title: title, Text: fields("Tree", tree.path(), "Version", tree.shown, "Package", pkg)}
}

// fields returns a line for each name and value of pairs, the values
// aligned.
func fields(pairs ...string) string {
	var text strings.Builder

	for index := 0; index+1 < len(pairs); index += 2 {
		fmt.Fprintf(&text, "%-*s%s\n", fieldWidth, pairs[index]+":", pairs[index+1])
	}

	return text.String()
}

// fieldWidth is the width of a field's name, its colon and the spaces
// before its value.
const fieldWidth = 10

// ebuildParts returns a part for the ebuild of each package of pkgs, those
// "" left out, as the package database has it: the ebuild names the
// package's patch set. An ebuild that cannot be read is said with env's
// printer, and left out.
func ebuildParts(ctx context.Context, env pipeline.Env, pkgs ...string) []ai.Part {
	var known []string

	for _, pkg := range pkgs {
		if pkg != "" {
			known = append(known, pkg)
		}
	}

	if len(known) == 0 {
		return nil
	}

	database, err := packageDatabase(ctx, env.Runner)
	if err != nil {
		env.Printer.Notice("the ebuilds are not sent: " + err.Error())

		return nil
	}

	parts := make([]ai.Part, 0, len(known))

	for _, pkg := range known {
		ebuild := path.Join(database, pkg, path.Base(pkg)+".ebuild")

		text, err := fs.ReadFile(env.Root, relative(ebuild))
		if err != nil {
			env.Printer.Notice("the ebuild of " + pkg + " is not sent: " + err.Error())

			continue
		}

		parts = append(parts, ai.Part{Title: "The ebuild of " + pkg, Text: string(text)})
	}

	return parts
}

// runningOptionsPart returns the part of a request with the options set
// in the configuration of the running kernel, of release, and whether it
// was found; when it was not, it says why with env's printer.
func runningOptionsPart(env pipeline.Env, release string) (ai.Part, bool) {
	source, content, err := runningConfig(env.Root, release)
	if err != nil {
		env.Printer.Notice("the running configuration is not sent: " + err.Error())

		return ai.Part{Title: "", Text: ""}, false
	}

	return ai.Part{Title: "The options set in the running configuration, " + source, Text: setOptions(content)}, true
}

// setOptions returns the lines of config, a kernel configuration, that
// set an option: neither its comments nor the lines of the options that
// are not set, which more than double its size and tell nothing more.
func setOptions(config []byte) string {
	var set strings.Builder

	for line := range strings.Lines(string(config)) {
		if strings.HasPrefix(line, "CONFIG_") {
			set.WriteString(line)
		}
	}

	return set.String()
}
