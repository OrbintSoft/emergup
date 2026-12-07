// SPDX-License-Identifier: GPL-3.0-or-later

package steps

import (
	"context"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
	"unicode"

	"github.com/OrbintSoft/emergup/internal/pipeline"
	"github.com/OrbintSoft/emergup/internal/runner"
	"github.com/OrbintSoft/emergup/internal/ui"
)

// grubMenuPattern is the extended regular expression of grep that matches,
// in GRUB's configuration, the start of an entry of the menu, menuentry or
// submenu, up to its title, quoted as grub-mkconfig quotes it, between
// single quotes with '\” for a quote, between double quotes, or a bare
// word; and the start of a line that boots a kernel, up to the kernel's
// file. grep --only-matching prints those alone, so that nothing else of
// the configuration, such as GRUB's password hash, leaves root.
const grubMenuPattern = `^[[:space:]]*((menuentry|submenu)[[:space:]]+('([^']|'\\'')*'|"([^"\\]|\\.)*"|` +
	`[^[:space:]{;'"]+)|linux(16|efi)?[[:space:]]+[^[:space:]]+)`

// grubMenu is what the bootloader step reads of GRUB's menu: the titles of
// its entries, in their order, and the releases of the kernels it boots.
type grubMenu struct {
	titles   []string
	releases []string
}

// menuChanges is how GRUB's menu changed since install saved the
// bootloader's files: the titles of the entries added and removed, those
// of a kernel and the others, an entry there once more than before being
// one added.
type menuChanges struct {
	kernelsAdded, kernelsRemoved []string
	othersAdded, othersRemoved   []string
}

// kernels reports whether entries of a kernel changed.
func (c menuChanges) kernels() bool {
	return len(c.kernelsAdded)+len(c.kernelsRemoved) > 0
}

// others reports whether entries that are not a kernel's changed.
func (c menuChanges) others() bool {
	return len(c.othersAdded)+len(c.othersRemoved) > 0
}

// endRows returns the rows that the end of the run tells of the changes:
// those of the kernels' entries, then those of the others, which the user
// kept.
func (c menuChanges) endRows() []string {
	var rows []string

	if c.kernels() {
		rows = append(rows, "the kernels' entries of GRUB's menu changed since the install: "+
			changeList(c.kernelsAdded, c.kernelsRemoved))
	}

	if c.others() {
		rows = append(rows, "entries of GRUB's menu that are not a kernel's changed since the install, and were kept: "+
			changeList(c.othersAdded, c.othersRemoved))
	}

	return rows
}

// changeList says the titles added and removed, each between quotes, since
// a title can hold a comma.
func changeList(added, removed []string) string {
	var parts []string

	if len(added) > 0 {
		parts = append(parts, "added "+quotedTitles(added))
	}

	if len(removed) > 0 {
		parts = append(parts, "removed "+quotedTitles(removed))
	}

	return strings.Join(parts, "; ")
}

// quotedTitles joins titles, each between double quotes.
func quotedTitles(titles []string) string {
	return `"` + strings.Join(titles, `", "`) + `"`
}

// compareMenu compares GRUB's menu in files, the check files that are
// there, with that of the copies install saved of them, once it has saved
// them, and says how it changed. When entries that are not a kernel's
// changed, it says where they come from and asks whether to keep the menu,
// to run the command again, which it reports with true, or to fail. It
// keeps the changes of a menu kept for the end of the run. A menu that
// cannot be read is said, and not compared.
func (s bootloaderStep) compareMenu(ctx context.Context, env pipeline.Env, files []string, release string) (
	bool, pipeline.Outcome,
) {
	s.upgrade.menu = menuChanges{kernelsAdded: nil, kernelsRemoved: nil, othersAdded: nil, othersRemoved: nil}

	if !s.upgrade.saved {
		return false, pipeline.Success()
	}

	changes, compared, err := s.menuChanges(ctx, env, files, release)

	switch {
	case err != nil:
		env.Printer.Notice("could not read the entries of GRUB's menu, which are not compared: " + err.Error())

		return false, pipeline.Success()
	case !compared:
		return false, pipeline.Success()
	}

	sayMenuChanges(env, changes, "since the install", "before the install")

	if changes.others() {
		return s.askMenu(ctx, env, changes)
	}

	s.upgrade.menu = changes

	return false, pipeline.Success()
}

// menuChanges reads GRUB's menu in the copies install saved, then in files,
// and returns how it changed, and whether either had entries to compare.
// An entry is a kernel's when its title names, as filesNaming has it, a
// release installed, the running kernel's among them, the new kernel's,
// release, or that of a kernel the menu booted or boots.
func (s bootloaderStep) menuChanges(ctx context.Context, env pipeline.Env, files []string, release string) (
	menuChanges, bool, error,
) {
	var none menuChanges

	copies := make([]string, 0, len(s.upgrade.bootloaderSaved))
	for _, file := range s.upgrade.bootloaderSaved {
		copies = append(copies, path.Join(s.upgrade.backup, bootloaderFiles, file))
	}

	before, err := readGrubMenu(ctx, env.Runner, copies)
	if err != nil {
		return none, false, err
	}

	after, err := readGrubMenu(ctx, env.Runner, files)
	if err != nil {
		return none, false, err
	}

	releases := slices.Concat(installedReleases(env.Root), []string{release}, before.releases, after.releases)

	return compareMenus(before, after, releases), len(before.titles)+len(after.titles) > 0, nil
}

// compareMenus returns how GRUB's menu changed, from before to after, an
// entry being a kernel's when its title names, as filesNaming has it, one
// of releases.
func compareMenus(before, after grubMenu, releases []string) menuChanges {
	kernels := func(title string) bool {
		return slices.ContainsFunc(releases, func(release string) bool { return namesRelease(title, release) })
	}

	var changes menuChanges

	for _, title := range extraTitles(after.titles, before.titles) {
		if kernels(title) {
			changes.kernelsAdded = append(changes.kernelsAdded, title)
		} else {
			changes.othersAdded = append(changes.othersAdded, title)
		}
	}

	for _, title := range extraTitles(before.titles, after.titles) {
		if kernels(title) {
			changes.kernelsRemoved = append(changes.kernelsRemoved, title)
		} else {
			changes.othersRemoved = append(changes.othersRemoved, title)
		}
	}

	return changes
}

// askMenu asks, once entries that are not a kernel's changed, whether to
// keep the menu, then kept for the end of the run with changes; to run the
// command again, when there is one, which it reports with true; or to fail
// the step, so that the menu of before is put back at the end of the run.
// Under --yes it keeps the menu.
func (s bootloaderStep) askMenu(ctx context.Context, env pipeline.Env, changes menuChanges) (bool, pipeline.Outcome) {
	keep := ui.Action{Key: 'y', Name: "keep the menu as it is"}
	fail := ui.Action{Key: 'f', Name: "fail the step: the menu of before is put back at the end of the run"}
	actions := []ui.Action{keep}

	var again ui.Action
	if len(s.config.Command) > 0 {
		again = ui.Action{
			Key: 'r', Name: "run " + path.Base(s.config.Command[0]) + " again, once /etc/default/grub is changed",
		}
		actions = append(actions, again)
	}

	action, err := env.Menu.Ask(ctx, "Keep GRUB's menu with these entries?", append(actions, fail)...)

	switch {
	case err != nil:
		return false, unanswered(err)
	case action == fail:
		return false, pipeline.Fail("entries of GRUB's menu that are not a kernel's changed since the install")
	case action == again:
		return true, pipeline.Success()
	}

	s.upgrade.menu = changes

	return false, pipeline.Success()
}

// sayMenuChanges says how GRUB's menu changed since, as "since the
// install", what it is compared with: the kernels' entries, then the
// others', with the settings of GRUB that turn them off; or that it did
// not, the entries being those it had before.
func sayMenuChanges(env pipeline.Env, changes menuChanges, since, before string) {
	if !changes.kernels() && !changes.others() {
		env.Printer.Info("GRUB's menu has the entries it had " + before)

		return
	}

	if changes.kernels() {
		env.Printer.Info("the kernels' entries of GRUB's menu changed " + since + ":")
		sayTitles(env, changes.kernelsAdded, changes.kernelsRemoved)
	}

	if !changes.others() {
		return
	}

	env.Printer.Info("entries of GRUB's menu that are not a kernel's changed " + since + ":")
	sayTitles(env, changes.othersAdded, changes.othersRemoved)
	env.Printer.Info("they come from the scripts of /etc/grub.d, which the settings of /etc/default/grub turn on and off")

	changed := slices.Concat(changes.othersAdded, changes.othersRemoved)

	if slices.ContainsFunc(changed, func(title string) bool { return strings.HasSuffix(title, "(EFI BootNext)") }) {
		env.Printer.Info(`those of the firmware's boot entries, "(EFI BootNext)", are turned off by ` +
			"GRUB_DISABLE_BOOTNEXT=true")
	}

	if slices.ContainsFunc(changed, func(title string) bool { return strings.Contains(title, "(on /dev/") }) {
		env.Printer.Info(`those of the systems os-prober finds, "(on <device>)", are left out by ` +
			"GRUB_OS_PROBER_SKIP_LIST, with the UUIDs of their file systems, or all of them by " +
			"GRUB_DISABLE_OS_PROBER=true")
	}
}

// sayTitles says the titles of the entries added, then of those removed, a
// row each.
func sayTitles(env pipeline.Env, added, removed []string) {
	for _, title := range added {
		env.Printer.Row(ui.KindPlain, fmt.Sprintf("%-7s  %s", "added", title))
	}

	for _, title := range removed {
		env.Printer.Row(ui.KindPlain, fmt.Sprintf("%-7s  %s", "removed", title))
	}
}

// readGrubMenu reads, as root, GRUB's menu in files and in the files under
// those that are directories, with grep, which prints only what
// grubMenuPattern matches. Files without GRUB's entries give an empty
// menu.
func readGrubMenu(ctx context.Context, run runner.Runner, files []string) (grubMenu, error) {
	var menu grubMenu

	if len(files) == 0 {
		return menu, nil
	}

	result, err := run.Run(ctx, runner.Command{
		Args: slices.Concat([]string{
			grepProgram, recursiveOption, "--no-filename", "--only-matching", "--binary-files=without-match",
			"--extended-regexp", "--regexp=" + grubMenuPattern, "--",
		}, files),
		Mode: runner.Capture, Root: true, Env: nil, Watch: nil, Into: nil, Stdin: nil, Dir: "",
	})
	if err != nil {
		return menu, err //nolint:wrapcheck // the runner's own error
	}

	if result.ExitCode != 0 && result.ExitCode != grepNoMatch {
		return menu, exitError{command: grepProgram, code: result.ExitCode}
	}

	for _, line := range strings.FieldsFunc(string(result.Output), func(char rune) bool { return char == '\n' }) {
		keyword, word := firstWord(line)

		switch keyword {
		case "menuentry", "submenu":
			menu.titles = append(menu.titles, grubWord(word))
		default:
			if _, release, found := strings.Cut(path.Base(word), "-"); found {
				menu.releases = append(menu.releases, release)
			}
		}
	}

	return menu, nil
}

// firstWord returns the first word of line, past the blanks before it,
// and the rest of the line, past the blanks after it.
func firstWord(line string) (string, string) {
	line = strings.TrimLeftFunc(line, unicode.IsSpace)

	end := strings.IndexFunc(line, unicode.IsSpace)
	if end < 0 {
		return line, ""
	}

	return line[:end], strings.TrimLeftFunc(line[end:], unicode.IsSpace)
}

// grubWord returns the first word of text as GRUB reads it: up to a blank
// outside quotes, without its quotes, what single quotes hold taken as it
// is, a backslash elsewhere taking the character after it as it is.
func grubWord(text string) string {
	var (
		word    strings.Builder
		quote   rune
		escaped bool
	)

	for _, char := range text {
		switch {
		case escaped:
			word.WriteRune(char)

			escaped = false
		case quote != 0:
			quote, escaped = quoted(&word, quote, char)
		case char == '\\':
			escaped = true
		case char == '\'' || char == '"':
			quote = char
		case unicode.IsSpace(char):
			return word.String()
		default:
			word.WriteRune(char)
		}
	}

	return word.String()
}

// quoted takes char, which comes between quotes, quote, into word, and
// returns the quote that char leaves open, none when it closes it, and
// whether it is a backslash that takes the next character as it is, as it
// does between double quotes.
func quoted(word *strings.Builder, quote, char rune) (rune, bool) {
	switch {
	case char == quote:
		return 0, false
	case quote == '"' && char == '\\':
		return quote, true
	}

	word.WriteRune(char)

	return quote, false
}

// extraTitles returns the titles of these that those have fewer times, as
// many times more as these have them, in the order of these.
func extraTitles(these, those []string) []string {
	left := make(map[string]int, len(those))
	for _, title := range those {
		left[title]++
	}

	var extra []string

	for _, title := range these {
		if left[title] > 0 {
			left[title]--
		} else {
			extra = append(extra, title)
		}
	}

	return extra
}

// installedReleases returns the releases installed: the directories of
// /lib/modules, as the invoking user reads them.
func installedReleases(root fs.FS) []string {
	entries, _ := fs.ReadDir(root, relative(modulesDir))

	releases := make([]string, 0, len(entries))

	for _, entry := range entries {
		if entry.IsDir() {
			releases = append(releases, entry.Name())
		}
	}

	return releases
}

// namesRelease reports whether text names the kernel release as
// releasePattern has it: with neither a letter, a digit nor a dot before
// it, nor a letter, a digit, '-', '_' or '+' after it.
func namesRelease(text, release string) bool {
	if release == "" {
		return false
	}

	for from := 0; ; {
		at := strings.Index(text[from:], release)
		if at < 0 {
			return false
		}

		start, end := from+at, from+at+len(release)

		if (start == 0 || !releaseBefore(text[start-1])) && (end == len(text) || !releaseAfter(text[end])) {
			return true
		}

		from = start + 1
	}
}

// releaseBefore reports whether char, before a release, makes it part of
// a longer name.
func releaseBefore(char byte) bool {
	return isAlnum(char) || char == '.'
}

// releaseAfter reports whether char, after a release, makes it part of a
// longer one.
func releaseAfter(char byte) bool {
	return isAlnum(char) || char == '-' || char == '_' || char == '+'
}

// isAlnum reports whether char is an ASCII letter or digit.
func isAlnum(char byte) bool {
	return 'a' <= char && char <= 'z' || 'A' <= char && char <= 'Z' || '0' <= char && char <= '9'
}
