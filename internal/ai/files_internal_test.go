// SPDX-License-Identifier: GPL-3.0-or-later

package ai

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

// sandbox is where the tests of the file tools read: first and second, the
// directories an investigation may read, and outside, one it may not, with
// a file in it.
type sandbox struct {
	first, second, outside, secret string
	tools                          fileTools
}

// newSandbox returns a sandbox of empty directories, but for the secret.
func newSandbox(t *testing.T) sandbox {
	t.Helper()

	base := t.TempDir()
	box := sandbox{
		first: filepath.Join(base, "first"), second: filepath.Join(base, "second"),
		outside: filepath.Join(base, "outside"), secret: filepath.Join(base, "outside", "secret"),
	}

	for _, dir := range []string{box.first, box.second, box.outside} {
		require.NoError(t, os.Mkdir(dir, 0o750))
	}

	writeFile(t, box.secret, "the secret\n")
	box.tools = newFileTools([]string{box.first, box.second})

	return box
}

// writeFile writes content to the file at path.
func writeFile(t *testing.T, path, content string) {
	t.Helper()
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
}

// symlink makes path a symbolic link to target.
func symlink(t *testing.T, target, path string) {
	t.Helper()
	require.NoError(t, os.Symlink(target, path))
}

func TestReadFileNumbersTheLinesAndSaysHowManyThereAre(t *testing.T) {
	t.Parallel()

	box := newSandbox(t)
	writeFile(t, filepath.Join(box.first, "log"), "a\nb\nc\n")
	writeFile(t, filepath.Join(box.first, "unended"), "a\nb")

	got, err := box.tools.readFile(t.Context(), readInput{Path: filepath.Join(box.first, "log")})
	require.NoError(t, err)
	assert.Equal(t, "     1\ta\n     2\tb\n     3\tc\nLines 1 to 3 of 3.", got)

	got, err = box.tools.readFile(t.Context(), readInput{Path: filepath.Join(box.first, "unended")})
	require.NoError(t, err)
	assert.Equal(t, "     1\ta\n     2\tb\nLines 1 to 2 of 2.", got, "a last line without a newline is a line")
}

// fiveLines is the content of a file of five lines.
const fiveLines = "a\nb\nc\nd\ne\n"

func TestReadFileReadsTheLinesAskedFor(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		content       string
		offset, limit int
		want          string
	}{
		{"some lines", fiveLines, 2, 2, "     2\tb\n     3\tc\nLines 2 to 3 of 5; read on from line 4."},
		{"the end", fiveLines, 4, 0, "     4\td\n     5\te\nLines 4 to 5 of 5."},
		{"past the end", fiveLines, 9, 1, "The file has 5 lines, none from line 9."},
		{
			"more than may be read", fiveLines, 1, 9,
			"     1\ta\n     2\tb\n     3\tc\nLines 1 to 3 of 5; read on from line 4.",
		},
		{"an empty file", "", 0, 0, "The file is empty."},
		{"a line too long", "abcdefgh\n", 0, 0, "     1\tabcd [cut]\nLines 1 to 1 of 1."},
		{
			"a line longer than what is read at once", strings.Repeat("x", 5000) + "\nb\n", 0, 0,
			"     1\txxxx [cut]\n     2\tb\nLines 1 to 2 of 2.",
		},
		{"no UTF-8", "a\xffb\n", 0, 0, "     1\ta\uFFFDb\nLines 1 to 1 of 1."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			box := newSandbox(t)
			box.tools.bounds.lines, box.tools.bounds.lineBytes = 3, 4
			path := filepath.Join(box.first, "file")
			writeFile(t, path, tt.content)

			got, err := box.tools.readFile(t.Context(), readInput{Path: path, Offset: tt.offset, Limit: tt.limit})
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestReadFileReturnsNoMoreThanItsBound(t *testing.T) {
	t.Parallel()

	box := newSandbox(t)
	box.tools.bounds.resultBytes = 20
	path := filepath.Join(box.first, "file")
	writeFile(t, path, "a\nb\nc\n")

	got, err := box.tools.readFile(t.Context(), readInput{Path: path})
	require.NoError(t, err)
	assert.Equal(t, "     1\ta\n     2\tb\nLines 1 to 2 of 3; read on from line 3.", got, "9 bytes a line")

	box.tools.bounds.resultBytes = 1
	got, err = box.tools.readFile(t.Context(), readInput{Path: path, Offset: 2})
	require.NoError(t, err)
	assert.Equal(t, "     2\tb\nLines 2 to 2 of 3; read on from line 3.", got, "one line at least")
}

func TestReadFileRefusesANegativeLine(t *testing.T) {
	t.Parallel()

	box := newSandbox(t)
	path := filepath.Join(box.first, "file")
	writeFile(t, path, "a\n")

	for _, input := range []readInput{{Path: path, Offset: -1}, {Path: path, Limit: -1}} {
		_, err := box.tools.readFile(t.Context(), input)
		require.ErrorIs(t, err, errNegative)
		require.NotErrorIs(t, err, errRefused, "a wrong input, not the limits")
	}
}

func TestReadFileStopsWithTheRun(t *testing.T) {
	t.Parallel()

	box := newSandbox(t)
	path := filepath.Join(box.first, "file")
	writeFile(t, path, "a\n")

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := box.tools.readFile(ctx, readInput{Path: path})
	require.ErrorIs(t, err, context.Canceled)
}

func TestTheFileToolsReadOnlyInTheirDirectories(t *testing.T) {
	t.Parallel()

	box := newSandbox(t)
	writeFile(t, filepath.Join(box.second, "profile"), "the profile\n")
	symlink(t, box.secret, filepath.Join(box.first, "to-secret"))
	symlink(t, box.outside, filepath.Join(box.first, "to-outside"))
	symlink(t, filepath.Join(box.second, "profile"), filepath.Join(box.first, "make.profile"))
	symlink(t, "../outside/secret", filepath.Join(box.first, "relative"))

	refused := []struct{ name, path string }{
		{"a file outside", box.secret},
		{"a missing file outside", filepath.Join(box.outside, "missing")},
		{"a way out with ..", filepath.Join(box.first, "..", "outside", "secret")},
		{"a link out", filepath.Join(box.first, "to-secret")},
		{"a relative link out", filepath.Join(box.first, "relative")},
		{"through a link to a directory outside", filepath.Join(box.first, "to-outside", "secret")},
	}
	for _, tt := range refused {
		_, err := box.tools.readFile(t.Context(), readInput{Path: tt.path})
		require.ErrorIs(t, err, errRefused, tt.name)
		require.ErrorContains(t, err, "is outside the directories this investigation may read: "+box.first+", "+
			box.second, tt.name)
	}

	got, err := box.tools.readFile(t.Context(), readInput{Path: filepath.Join(box.first, "make.profile")})
	require.NoError(t, err, "a link from one of the directories to another")
	assert.Contains(t, got, "the profile")
}

func TestTheFileToolsSayWhatTheyCannotRead(t *testing.T) {
	t.Parallel()

	box := newSandbox(t)
	pipe := filepath.Join(box.first, "pipe")
	require.NoError(t, unix.Mkfifo(pipe, 0o600))
	require.NoError(t, os.Mkdir(filepath.Join(box.first, "dir"), 0o750))

	_, err := box.tools.readFile(t.Context(), readInput{Path: "first/file"})
	require.ErrorIs(t, err, errNotAbsolute)
	require.NotErrorIs(t, err, errRefused)

	_, err = box.tools.readFile(t.Context(), readInput{Path: filepath.Join(box.first, "missing")})
	require.ErrorIs(t, err, fs.ErrNotExist)
	require.NotErrorIs(t, err, errRefused)

	_, err = box.tools.readFile(t.Context(), readInput{Path: filepath.Join(box.first, "dir")})
	require.ErrorIs(t, err, errNotRegular)
	require.ErrorContains(t, err, "is a directory")

	done := make(chan error)

	go func() {
		_, err := box.tools.readFile(t.Context(), readInput{Path: pipe})
		done <- err
	}()

	select {
	case err := <-done:
		require.ErrorIs(t, err, errNotRegular, "a FIFO is not read")
		require.ErrorContains(t, err, "is neither a file nor a directory")
	case <-time.After(5 * time.Second):
		require.FailNow(t, "the FIFO was opened for reading, which waits for a writer")
	}
}

func TestTheFileToolsReadThroughADirectoryThatIsALink(t *testing.T) {
	t.Parallel()

	box := newSandbox(t)
	writeFile(t, filepath.Join(box.first, "log"), "a\n")
	link := filepath.Join(box.outside, "link-to-first")
	symlink(t, box.first, link)
	tools := newFileTools([]string{link, "relative/dir"})

	for _, path := range []string{filepath.Join(link, "log"), filepath.Join(box.first, "log")} {
		got, err := tools.readFile(t.Context(), readInput{Path: path})
		require.NoError(t, err, path)
		assert.Contains(t, got, "Lines 1 to 1 of 1.", path)
	}

	_, err := tools.readFile(t.Context(), readInput{Path: box.secret})
	require.EqualError(t, err, "not allowed: "+box.secret+" is outside the directories this investigation may read: "+
		link, "only absolute directories are kept")
}

func TestListFilesListsADirectory(t *testing.T) {
	t.Parallel()

	box := newSandbox(t)
	writeFile(t, filepath.Join(box.first, "build.log"), "abc")
	require.NoError(t, os.Mkdir(filepath.Join(box.first, "sub"), 0o750))
	symlink(t, "../second/profile", filepath.Join(box.first, "make.profile"))
	require.NoError(t, unix.Mkfifo(filepath.Join(box.first, "pipe"), 0o600))

	got, err := box.tools.listFiles(listInput{Directory: box.first})
	require.NoError(t, err)
	assert.Equal(t, "build.log (3 bytes)\nmake.profile -> ../second/profile\npipe (a FIFO)\nsub/\n", got, "by name")

	got, err = box.tools.listFiles(listInput{Directory: box.first, Pattern: "*.log"})
	require.NoError(t, err)
	assert.Equal(t, "build.log (3 bytes)\n", got)

	got, err = box.tools.listFiles(listInput{Directory: box.first, Pattern: "*.txt"})
	require.NoError(t, err)
	assert.Equal(t, "No entry matches.", got)

	got, err = box.tools.listFiles(listInput{Directory: box.second})
	require.NoError(t, err)
	assert.Equal(t, "The directory is empty.", got)

	box.tools.bounds.entries = 3
	got, err = box.tools.listFiles(listInput{Directory: box.first})
	require.NoError(t, err)
	assert.Equal(t, "build.log (3 bytes)\nmake.profile -> ../second/profile\npipe (a FIFO)\n"+
		"And 1 more: a pattern narrows the list.", got)
}

func TestListFilesSaysWhatItCannotList(t *testing.T) {
	t.Parallel()

	box := newSandbox(t)
	writeFile(t, filepath.Join(box.first, "file"), "a\n")

	_, err := box.tools.listFiles(listInput{Directory: box.first, Pattern: "["})
	require.ErrorIs(t, err, filepath.ErrBadPattern)

	_, err = box.tools.listFiles(listInput{Directory: filepath.Join(box.first, "file")})
	require.ErrorIs(t, err, errNotDirectory)

	_, err = box.tools.listFiles(listInput{Directory: box.outside})
	require.ErrorIs(t, err, errRefused)
}

// searched is the text the search tests look for.
const searched = "abc"

// searchSandbox returns a sandbox whose first directory has files to
// search: a log, a log in a subdirectory, a binary file and links out.
func searchSandbox(t *testing.T) sandbox {
	t.Helper()

	box := newSandbox(t)
	writeFile(t, filepath.Join(box.first, "build.log"), "a.c\nabc\nerror: a.c\n")
	require.NoError(t, os.Mkdir(filepath.Join(box.first, "sub"), 0o750))
	writeFile(t, filepath.Join(box.first, "sub", "other.log"), "nothing\nabc again\n")
	writeFile(t, filepath.Join(box.first, "binary"), "abc\x00")
	symlink(t, box.secret, filepath.Join(box.first, "to-secret"))
	symlink(t, box.outside, filepath.Join(box.first, "to-outside"))
	writeFile(t, filepath.Join(box.outside, "abc"), "abc\n")
	symlink(t, box.second, filepath.Join(box.first, "to-second"))
	writeFile(t, filepath.Join(box.second, "notes"), "abc\n")

	return box
}

func TestSearchFilesSearchesAFileOrATree(t *testing.T) {
	t.Parallel()

	box := searchSandbox(t)
	log := filepath.Join(box.first, "build.log")
	other := filepath.Join(box.first, "sub", "other.log")
	// The links out, to a file and to a directory, are left out; the link to
	// a directory in, not followed, is not counted.
	leftOut := "Binary files left out: 1. Files left out, which it may not or cannot read: 2."

	tests := []struct {
		name  string
		input searchInput
		want  string
	}{
		{"a text", searchInput{Pattern: "a.c", Path: log}, log + ":1: a.c\n" + log + ":3: error: a.c\n"},
		{
			"a regular expression",
			searchInput{Pattern: "^a.c", Path: log, Regex: true},
			log + ":1: a.c\n" + log + ":2: abc\n",
		},
		{"nothing found", searchInput{Pattern: "missing", Path: log}, "No line matches."},
		{
			"a tree",
			searchInput{Pattern: searched, Path: box.first},
			log + ":2: abc\n" + other + ":2: abc again\n" + leftOut,
		},
		{"names", searchInput{Pattern: searched, Path: box.first, Name: "other.*"}, other + ":2: abc again\n"},
		{
			"a binary file asked for",
			searchInput{Pattern: searched, Path: filepath.Join(box.first, "binary")},
			filepath.Join(box.first, "binary") + ":1: abc\x00\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := box.tools.searchFiles(t.Context(), tt.input)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestSearchFilesShowsThePathsAsAskedFor(t *testing.T) {
	t.Parallel()

	box := searchSandbox(t)
	link := filepath.Join(box.second, "first")
	symlink(t, box.first, link)

	got, err := box.tools.searchFiles(t.Context(), searchInput{Pattern: "abc again", Path: link})
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(got, filepath.Join(link, "sub", "other.log")+":2: abc again\n"), got)
}

func TestSearchFilesReturnsNoMoreThanItsBounds(t *testing.T) {
	t.Parallel()

	box := searchSandbox(t)
	log := filepath.Join(box.first, "build.log")

	box.tools.bounds.matches = 2
	got, err := box.tools.searchFiles(t.Context(), searchInput{Pattern: "a", Path: log})
	require.NoError(t, err)
	assert.Equal(t, log+":1: a.c\n"+log+":2: abc\n"+
		"It stopped at the most lines one search returns: a narrower search finds any more.", got)

	box.tools.bounds.matches, box.tools.bounds.resultBytes = 100, len(log)+10
	got, err = box.tools.searchFiles(t.Context(), searchInput{Pattern: "a", Path: log})
	require.NoError(t, err)
	assert.Equal(t, log+":1: a.c\n"+
		"It stopped at the most lines one search returns: a narrower search finds any more.", got, "as many as fit")

	box.tools.bounds.resultBytes, box.tools.bounds.searchBytes = 1000, 5
	got, err = box.tools.searchFiles(t.Context(), searchInput{Pattern: "a", Path: log})
	require.NoError(t, err)
	assert.Equal(t, log+":1: a.c\n"+
		"It stopped at the most bytes one search reads: a narrower search finds any more.", got)

	box.tools.bounds.searchBytes, box.tools.bounds.lineBytes = 1000, 3
	got, err = box.tools.searchFiles(t.Context(), searchInput{Pattern: "error", Path: log})
	require.NoError(t, err)
	assert.Equal(t, log+":3: err [cut]\n", got)
}

func TestSearchFilesSaysWhatItCannotSearch(t *testing.T) {
	t.Parallel()

	box := searchSandbox(t)

	_, err := box.tools.searchFiles(t.Context(), searchInput{Pattern: "(", Path: box.first, Regex: true})
	require.ErrorContains(t, err, `the pattern "(" is no regular expression`)

	_, err = box.tools.searchFiles(t.Context(), searchInput{Pattern: "a", Path: box.first, Name: "["})
	require.ErrorIs(t, err, filepath.ErrBadPattern)

	_, err = box.tools.searchFiles(t.Context(), searchInput{Pattern: "a", Path: box.outside})
	require.ErrorIs(t, err, errRefused)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err = box.tools.searchFiles(ctx, searchInput{Pattern: "a", Path: box.first})
	require.ErrorIs(t, err, context.Canceled)

	_, err = box.tools.searchFiles(ctx, searchInput{Pattern: "a", Path: box.first, Name: "none"})
	require.ErrorIs(t, err, context.Canceled, "even when no file is read")
}
