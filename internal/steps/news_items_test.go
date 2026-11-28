// SPDX-License-Identifier: GPL-3.0-or-later

package steps

import (
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/OrbintSoft/emergup/internal/ai"
	"github.com/OrbintSoft/emergup/internal/runner/runnertest"
	"github.com/OrbintSoft/emergup/internal/ui"
)

// Where the news items of the repositories of newsRepositories are, and
// where Portage lists those unread.
const (
	gentooNews    = "var/db/repos/gentoo/metadata/news/"
	overlayNews   = "var/db/repos/overlay/metadata/news/"
	gentooUnread  = "var/lib/gentoo/news/news-gentoo.unread"
	overlayUnread = "var/lib/gentoo/news/news-overlay.unread"
	overlayName   = "overlay"
	gentooRead    = "var/lib/gentoo/news/news-gentoo.read"
	fooPosted     = "2026-09-01"
	fooName       = "2026-09-01-foo"
	fooText       = "Title: Foo moves\n"
)

// newsRepositories are the gentoo repository and an overlay.
func newsRepositories() []repository {
	return []repository{
		{name: mainRepository, location: gentooLocation, syncType: "rsync", autoSync: true},
		{name: overlayName, location: "/var/db/repos/overlay", syncType: gitSync, autoSync: true},
	}
}

// newsFile is a news item with its title and the date it was posted.
func newsFile(title, posted string) *fstest.MapFile {
	return &fstest.MapFile{Data: []byte("Title: " + title + "\nAuthor: A Developer <dev@example.org>\n" +
		"Posted: " + posted + "\nRevision: 1\nNews-Item-Format: 2.0\n\nTitle: not a header\n")}
}

// lines returns a file of the lines.
func lines(text string) *fstest.MapFile {
	return &fstest.MapFile{Data: []byte(text)}
}

// textOf returns the text of file.
func textOf(file *fstest.MapFile) string {
	return string(file.Data)
}

func TestUnreadNewsListsTheUnreadItemsOfEveryRepositoryByName(t *testing.T) {
	t.Parallel()

	bar := newsFile("Bar changes", "2026-10-02")
	foo := newsFile("Foo moves", fooPosted)
	baz := newsFile("Baz: a new slot", "2026-09-16")

	root := fstest.MapFS{
		gentooUnread:  lines("2026-10-02-bar\n2026-09-01-foo\n"),
		overlayUnread: lines("2026-09-15-baz\n"),
		gentooRead:    lines("2026-01-01-old\n"),
		gentooNews + "2026-10-02-bar/2026-10-02-bar.en.txt":  bar,
		gentooNews + "2026-09-01-foo/2026-09-01-foo.en.txt":  foo,
		gentooNews + "2026-01-01-old/2026-01-01-old.en.txt":  newsFile("Old news", "2026-01-01"),
		overlayNews + "2026-09-15-baz/2026-09-15-baz.en.txt": baz,
	}

	items, err := newsItems(root, newsRepositories(), []string{"en"}, false)
	require.NoError(t, err)
	assert.Equal(t, []newsItem{
		{repository: mainRepository, name: fooName, posted: fooPosted, title: "Foo moves", text: textOf(foo)},
		{
			repository: overlayName, name: "2026-09-15-baz", posted: "2026-09-16", title: "Baz: a new slot",
			text: textOf(baz),
		},
		{repository: mainRepository, name: "2026-10-02-bar", posted: "2026-10-02", title: "Bar changes", text: textOf(bar)},
	}, items)

	rows := make([]string, 0, len(items))
	for _, item := range items {
		rows = append(rows, item.row())
	}

	assert.Equal(t, []string{
		"2026-09-01  Foo moves",
		"2026-09-16  [overlay] Baz: a new slot",
		"2026-10-02  Bar changes",
	}, rows)
}

func TestUnreadNewsReadsAnItemInTheFirstLanguageItHas(t *testing.T) {
	t.Parallel()

	italian := newsFile("Foo si sposta", fooPosted)
	english := newsFile("Bar changes", "2026-09-02")

	root := fstest.MapFS{
		gentooUnread: lines("2026-09-01-foo 2026-09-02-bar\n"),
		gentooNews + "2026-09-01-foo/2026-09-01-foo.en.txt": newsFile("Foo moves", fooPosted),
		gentooNews + "2026-09-01-foo/2026-09-01-foo.it.txt": italian,
		gentooNews + "2026-09-02-bar/2026-09-02-bar.en.txt": english,
	}

	items, err := newsItems(root, newsRepositories(), []string{"it_IT", "it", "en"}, false)
	require.NoError(t, err)
	require.Len(t, items, 2)
	assert.Equal(t, "Foo si sposta", items[0].title)
	assert.Equal(t, textOf(italian), items[0].text, "the text in the language of the title")
	assert.Equal(t, "Bar changes", items[1].title)
	assert.Equal(t, textOf(english), items[1].text)
}

func TestUnreadNewsFindsNoneWithoutUnreadItems(t *testing.T) {
	t.Parallel()

	for name, root := range map[string]fstest.MapFS{
		"no news at all":  {},
		"empty lists":     {gentooUnread: lines(""), overlayUnread: lines("\n")},
		"only read items": {gentooRead: lines("2026-09-01-foo\n")},
	} {
		items, err := newsItems(root, newsRepositories(), []string{"en"}, false)
		require.NoError(t, err, name)
		assert.Empty(t, items, name)
	}
}

func TestUnreadNewsShowsTheItemsItCannotRead(t *testing.T) {
	t.Parallel()

	const (
		untitled = "Posted: 2026-09-02\nNews-Item-Format: 2.0\n\nTitle: in the body\n"
		unposted = "Title: No date\nNews-Item-Format: 1.0\n\nBody\n"
	)

	root := fstest.MapFS{
		gentooUnread: lines("2026-09-01-gone\n2026-09-02-untitled\nundated\n2026-09-03-future\n" +
			"2026-09-04-unposted\n../secret\n"),
		gentooNews + "2026-09-02-untitled/2026-09-02-untitled.en.txt": lines(untitled),
		gentooNews + "2026-09-03-future/2026-09-03-future.en.txt": lines(
			"Title: Future\nPosted: 2026-09-03\nNews-Item-Format: 3.0\n\nBody\n"),
		gentooNews + "2026-09-04-unposted/2026-09-04-unposted.en.txt": lines(unposted),
		"var/db/repos/gentoo/metadata/secret.en.txt":                  newsFile("Secret", "2026-09-05"),
		overlayUnread: lines("2026-09-06-elsewhere\n"),
		"relative/overlay/metadata/news/2026-09-06-elsewhere/2026-09-06-elsewhere.en.txt": newsFile(
			"Read from the wrong place", "2026-09-06"),
	}
	repositories := []repository{
		newsRepositories()[0],
		{name: overlayName, location: "relative/overlay", syncType: "", autoSync: true},
	}

	items, err := newsItems(root, repositories, []string{"en"}, false)
	require.NoError(t, err)
	assert.Equal(t, []newsItem{
		{repository: mainRepository, name: "../secret", posted: "(no date)", title: "(../secret - removed?)"},
		{repository: mainRepository, name: "2026-09-01-gone", posted: fooPosted, title: "(2026-09-01-gone - removed?)"},
		{
			repository: mainRepository, name: "2026-09-02-untitled", posted: "2026-09-02",
			title: "(2026-09-02-untitled - no title)", text: untitled,
		},
		{
			repository: mainRepository, name: "2026-09-03-future", posted: "",
			title: "(2026-09-03-future - unknown format 3.0)",
		},
		{repository: mainRepository, name: "2026-09-04-unposted", posted: "2026-09-04", title: "No date", text: unposted},
		{
			repository: overlayName, name: "2026-09-06-elsewhere", posted: "2026-09-06",
			title: "(2026-09-06-elsewhere - removed?)",
		},
		{repository: mainRepository, name: "undated", posted: "(no date)", title: "(undated - removed?)"},
	}, items)
	assert.Equal(t, "            (2026-09-03-future - unknown format 3.0)", items[3].row())
}

func TestTheNewsMaterialIsTheTextOfEachItemThatHasOne(t *testing.T) {
	t.Parallel()

	items := []newsItem{
		{repository: mainRepository, name: fooName, text: fooText},
		{repository: mainRepository, name: "2026-09-02-gone"},
		{repository: overlayName, name: "2026-09-15-baz", text: "Title: Baz: a new slot\n"},
	}

	assert.Equal(t, []ai.Part{
		{Title: "The news item " + fooName, Text: fooText},
		{Title: "The news item 2026-09-15-baz of overlay", Text: "Title: Baz: a new slot\n"},
	}, newsMaterial(items))
	assert.Empty(t, newsMaterial(items[1:2]), "an item without a text has nothing to send")
}

func TestTheNewsHaveAIActionsOnlyWithATextToSend(t *testing.T) {
	t.Parallel()

	assistant := &ai.Assistant{Backend: ai.Command{Runner: &runnertest.Fake{}, Args: []string{"ask-ai"}}}
	items := []newsItem{
		{repository: mainRepository, name: "2026-09-02-gone"},
		{repository: mainRepository, name: fooName, text: fooText},
	}

	helps := newsHelps(assistant, items, nil)
	require.Len(t, helps, 1)
	assert.Equal(t, ui.Action{Key: 'e', Name: "explain the news items"}, helps[0].Action)

	assert.Empty(t, newsHelps(assistant, items[:1], &runnertest.Fake{}), "no text to send")
	assert.Empty(t, newsHelps(nil, items, &runnertest.Fake{}), "no AI")
}

func TestUnreadNewsFailsWhenAListCannotBeRead(t *testing.T) {
	t.Parallel()

	root := fstest.MapFS{gentooUnread + "/not-a-file": lines("")}

	_, err := newsItems(root, newsRepositories(), []string{"en"}, false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), gentooUnread)
}

func TestNewsLanguages(t *testing.T) {
	t.Parallel()

	tests := []struct {
		lcAll, lang string
		want        []string
	}{
		{"", "", []string{"en"}},
		{"", "C", []string{"en"}},
		{"", "POSIX", []string{"en"}},
		{"", "C.UTF-8", []string{"en"}},
		{"", "en", []string{"en"}},
		{"", "en_GB.UTF-8", []string{"en_GB", "en"}},
		{"", "fr", []string{"fr", "en"}},
		{"", "it_IT.UTF-8", []string{"it_IT", "it", "en"}},
		{"", "sr_RS@latin", []string{"sr_RS", "sr", "en"}},
		{"de_DE.UTF-8", "it_IT.UTF-8", []string{"de_DE", "de", "en"}},
	}

	for _, test := range tests {
		assert.Equal(t, test.want, newsLanguages(test.lcAll, test.lang), "LC_ALL=%q LANG=%q", test.lcAll, test.lang)
	}
}

func TestNewsItemsListTheReadOnesTooWhenAsked(t *testing.T) {
	t.Parallel()

	root := fstest.MapFS{
		gentooUnread:                            lines("2026-09-01-foo\n"),
		gentooRead:                              lines("2026-08-01-old\n"),
		"var/lib/gentoo/news/news-overlay.read": lines("2026-10-01-later\n"),
		gentooNews + "2026-09-01-foo/2026-09-01-foo.en.txt":      newsFile("Foo moves", fooPosted),
		gentooNews + "2026-08-01-old/2026-08-01-old.en.txt":      newsFile("Old news", "2026-08-01"),
		overlayNews + "2026-10-01-later/2026-10-01-later.en.txt": newsFile("Later news", "2026-10-01"),
	}

	unread, err := newsItems(root, newsRepositories(), []string{"en"}, false)
	require.NoError(t, err)
	assert.Equal(t, []newsItem{{
		repository: mainRepository, name: fooName, posted: fooPosted, title: "Foo moves", read: false,
		text: textOf(root[gentooNews+"2026-09-01-foo/2026-09-01-foo.en.txt"]),
	}}, unread, "only the unread ones")

	all, err := newsItems(root, newsRepositories(), []string{"en"}, true)
	require.NoError(t, err)

	rows := make([]string, 0, len(all))
	for _, item := range all {
		rows = append(rows, item.row())
	}

	assert.Equal(t, []string{
		"2026-08-01  Old news (read)",
		"2026-09-01  Foo moves",
		"2026-10-01  [overlay] Later news (read)",
	}, rows, "every item by name, those read marked")
}
