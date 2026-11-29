// SPDX-License-Identifier: GPL-3.0-or-later

package steps_test

import (
	"context"

	"github.com/OrbintSoft/emergup/internal/ai"
	"github.com/OrbintSoft/emergup/internal/runner/runnertest"
	"github.com/OrbintSoft/emergup/internal/ui"
)

// The command backend of the tests, and a locale of a user who reads
// Italian.
const (
	askAI         = "/usr/local/bin/ask-ai"
	italianLocale = "it_IT.UTF-8"
)

// aProfile is the profile of the system that the backend of the tests is
// sent.
func aProfile() ai.Part {
	return ai.Part{Title: "The system (emerge --version)", Text: "Portage 3.0.83 (default/linux/amd64/23.0)\n"}
}

// assistantOn returns the assistant of the tests: the command backend
// ask-ai, run on fake, asking on menu, with aProfile as the profile.
func assistantOn(fake *runnertest.Fake, menu ui.Menu) *ai.Assistant {
	return &ai.Assistant{
		Backend: ai.Command{Runner: fake, Args: []string{askAI}},
		Menu:    menu,
		Extras:  ai.Extras{},
		Profile: func(context.Context) (ai.Part, error) { return aProfile(), nil },
	}
}
