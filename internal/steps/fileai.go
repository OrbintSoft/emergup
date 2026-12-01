// SPDX-License-Identifier: GPL-3.0-or-later

package steps

import (
	"context"
	"fmt"
	"io/fs"
	"strings"

	"github.com/OrbintSoft/emergup/internal/ai"
	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/ui"
)

// unknownOwner stands for the package of a file that Portage does not
// name.
const unknownOwner = "a package emergup could not tell"

// sayWithheld says, before the question about file, which of the actions
// set up are not offered for it, and why: only root can read it, and it
// may hold secrets that neither a graphical tool of the user's nor an AI
// is to see. Under --yes nobody would use the AI actions.
func (s *settler) sayWithheld(file fileToSettle) {
	if !s.workOf(file).root {
		return
	}

	var withheld []string

	if s.graphical && len(s.config.VisualDiffCommand)+len(s.config.VisualMergeCommand) > 0 {
		withheld = append(withheld, "the graphical tools")
	}

	if s.assistant != nil && !s.env.Menu.Yes {
		withheld = append(withheld, "the AI actions")
	}

	if len(withheld) == 0 {
		return
	}

	s.env.Printer.Notice("only root can read " + file.path + " or its update: " + strings.Join(withheld, " and ") +
		" are not offered for it")
}

// helpsFor returns the AI actions of the question about file, which share
// a conversation of their own: e explains the update, i investigates it,
// c chats about it, d asks for the file merged; none without an assistant,
// or for a file only root can read. What they send is gathered once, when
// the first of them sends it.
func (s *settler) helpsFor(file fileToSettle) []ai.Help {
	if s.assistant == nil || s.workOf(file).root {
		return nil
	}

	var gathered []ai.Part

	material := func(ctx context.Context) []ai.Part {
		if gathered == nil {
			gathered = s.material(ctx, file)
		}

		return gathered
	}

	return s.assistant.Helps("the update", func(ctx context.Context) ai.Request {
		return ai.ExplainConfig(material(ctx)...)
	}, ai.Offers{
		Proposing: nil,
		Investigating: &ai.Investigating{
			Request: func(ctx context.Context) ai.Request { return ai.InvestigateConfig(material(ctx)...) },
			Limits:  s.limits,
			Runner:  s.env.Runner,
		},
		Merging: &ai.Merging{
			Name:    "propose a merge",
			Request: func(ctx context.Context) ai.Request { return ai.MergeConfig(material(ctx)...) },
			Install: func(ctx context.Context, merged string) (bool, error) {
				return s.installMergeOfAI(ctx, file, merged)
			},
		},
	})
}

// material returns what the AI actions about file send: the file and its
// package, the file, its update, their base and their merge from it, when
// there are any. The files are read as the invoking user, who can read
// them; the base as root, the archive being root's alone.
func (s *settler) material(ctx context.Context, file fileToSettle) []ai.Part {
	parts := []ai.Part{
		{Title: "The file", Text: file.path + ", of " + s.owner(ctx, file.path) + "\n"},
		s.content("The file as it is", file.path),
		s.content("The new version", file.newest()),
	}

	if file.base != "" {
		base, _, done := s.read(ctx, true, file.base)

		text := string(base)
		if !done {
			text = "(emergup could not read it)\n"
		}

		parts = append(parts, ai.Part{Title: "The base", Text: text})
	}

	merged := ai.Part{Title: "Their merge from the base", Text: string(file.merge.output)}

	switch file.merge.state {
	case mergeClean:
		parts = append(parts, ai.Part{Title: merged.Title + ", without conflicts", Text: merged.Text})
	case mergeConflicts:
		parts = append(parts, ai.Part{Title: merged.Title + ", its conflicts marked", Text: merged.Text})
	case mergeNoBase, mergeFailed:
	}

	return parts
}

// content returns the part titled title with the content of file, read as
// the invoking user.
func (s *settler) content(title, file string) ai.Part {
	data, err := fs.ReadFile(s.env.Root, strings.TrimPrefix(file, "/"))
	if err != nil {
		return ai.Part{Title: title, Text: fmt.Sprintf("(emergup could not read it: %v)\n", err)}
	}

	return ai.Part{Title: title, Text: string(data)}
}

// owner names the packages Portage says file belongs to, asked
// unprivileged; unknownOwner when it names none, as when it exits with 1
// having found none.
func (s *settler) owner(ctx context.Context, file string) string {
	result, err := s.env.Runner.Run(ctx, runner.Command{
		Args: []string{portageq, "owners", "/", file}, Mode: runner.Capture, Root: false,
		Env: nil, Watch: nil, Into: nil, Stdin: nil, Dir: "",
	})
	if err != nil {
		return unknownOwner
	}

	var owners []string

	for line := range strings.Lines(string(result.Output)) {
		if name := strings.TrimSpace(line); name != "" && !strings.HasPrefix(line, "\t") && !strings.HasPrefix(line, " ") {
			owners = append(owners, name)
		}
	}

	if len(owners) == 0 {
		return unknownOwner
	}

	return strings.Join(owners, ", ")
}

// installMergeOfAI writes merged, the file the AI merged, as the merge of
// file, shows it and installs it once the user confirms it, as a merge of
// m is. It reports whether that answered the question: a merge installed
// does, and so does a change that failed, which then fails the step; a
// merge the user does not install brings the question back, and a stop at
// its question is ui.ErrAborted.
func (s *settler) installMergeOfAI(ctx context.Context, file fileToSettle, merged string) (bool, error) {
	work := s.workOf(file)

	outcome, done := s.runAs(ctx, work.root, []byte(merged), "install", "-D", "--mode=0600", "/dev/stdin", work.output)
	if done {
		var installed, goOn bool

		installed, outcome, goOn = s.confirmAndInstall(ctx, file, work)

		switch {
		case installed:
			s.mergedOne(file)

			return true, nil
		case goOn:
			return false, nil
		case outcome.Status == pipeline.Stopped:
			return false, fmt.Errorf("installing the merge: %w", ui.ErrAborted)
		}
	}

	s.failure = &outcome

	return true, nil
}
