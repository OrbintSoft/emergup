// SPDX-License-Identifier: GPL-3.0-or-later

package ai

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// errRefused is the error of a use of a tool that the limits of the
// investigation do not allow.
var errRefused = errors.New("not allowed")

// The errors of a use of a tool that reads files with a wrong input.
var (
	errNotAbsolute = errors.New("no absolute path")
	errNegative    = errors.New(
		"offset is the first line to read, from 1, and limit how many lines: neither is negative")
	errNotDirectory = errors.New("no directory")
)

// fileKind is what kind of file a path names, as the tools that read files
// tell them apart: a set of kinds when a tool takes more than one.
type fileKind int

// The kinds of file: a regular file, a directory, and anything else, such
// as a device or a FIFO, which no tool reads.
const (
	kindRegular fileKind = 1 << iota
	kindDirectory
	kindOther
)

// bounds are how much one use of a tool that reads files returns and does.
type bounds struct {
	// lines is the most lines read_file returns, and lineBytes the most
	// bytes of one line any tool returns; the rest of the line is cut.
	lines, lineBytes int
	// resultBytes is the most bytes the text of one use holds.
	resultBytes int
	// entries is the most entries list_files returns.
	entries int
	// matches is the most lines search_files returns, matchBytes the most
	// bytes of one line it matches against, and searchBytes the most bytes
	// it reads.
	matches, matchBytes int
	searchBytes         int64
}

// mebibyte is a mebibyte, in bytes.
const mebibyte = 1 << 20

// The default bounds of the tools: about 16000 tokens of text at most for
// one use, within the budget of an investigation.
const (
	defaultLines       = 2000
	defaultLineBytes   = 2000
	defaultResultBytes = 64 << 10
	defaultEntries     = 500
	defaultMatches     = 100
	defaultMatchBytes  = 64 << 10
	defaultSearchBytes = 256 * mebibyte
)

// defaultBounds returns the default bounds of the tools.
func defaultBounds() bounds {
	return bounds{
		lines: defaultLines, lineBytes: defaultLineBytes, resultBytes: defaultResultBytes, entries: defaultEntries,
		matches: defaultMatches, matchBytes: defaultMatchBytes, searchBytes: defaultSearchBytes,
	}
}

// fileTools are the tools of an investigation through the API that read
// files, as the invoking user, in its directories only.
type fileTools struct {
	// dirs are the directories the investigation may read, as given.
	dirs []string
	// roots are dirs and the real paths of those that are symbolic links
	// or have one on the way to them: a path is read only when it is in one
	// of them, and so is the file it leads to.
	roots  []string
	bounds bounds
}

// newFileTools returns the tools that read the files of dirs, absolute
// paths; any other is left out.
func newFileTools(dirs []string) fileTools {
	tools := fileTools{dirs: make([]string, 0, len(dirs)), roots: make([]string, 0, len(dirs)), bounds: defaultBounds()}

	for _, dir := range dirs {
		if !filepath.IsAbs(dir) {
			continue
		}

		dir = filepath.Clean(dir)
		tools.dirs = append(tools.dirs, dir)
		tools.roots = append(tools.roots, dir)

		if resolved, err := filepath.EvalSymlinks(dir); err == nil && resolved != dir {
			tools.roots = append(tools.roots, resolved)
		}
	}

	return tools
}

// readInput is what read_file is given: the path of a file, the first
// line to read, from 1, and how many; 0 is the start, and as many as the
// bounds allow.
type readInput struct {
	Path   string `json:"path"`
	Offset int    `json:"offset"`
	Limit  int    `json:"limit"`
}

// readFile returns the lines of input's file that it asks for, each with
// its number, and how many lines the file has, so that its end can be read
// next.
func (f fileTools) readFile(ctx context.Context, input readInput) (string, error) {
	if input.Offset < 0 || input.Limit < 0 {
		return "", errNegative
	}

	first, limit := max(input.Offset, 1), input.Limit
	if limit == 0 || limit > f.bounds.lines {
		limit = f.bounds.lines
	}

	file, err := f.open(input.Path, kindRegular)
	if err != nil {
		return "", err
	}
	defer file.close()

	text := boundedText{limit: f.bounds.resultBytes, Builder: strings.Builder{}}

	total, last, err := readLines(ctx, newLineReader(file.file, f.bounds.lineBytes), first, limit, &text)
	if err != nil {
		return "", fmt.Errorf("reading %s: %w", input.Path, err)
	}

	return text.String() + readSummary(first, last, total), nil
}

// readLines adds to text the lines of lines from first, limit of them at
// most, each with its number, while they fit, and returns how many lines
// there are and the last one added.
func readLines(ctx context.Context, lines lineReader, first, limit int, text *boundedText) (int, int, error) {
	total, last := 0, first-1

	for {
		line, cut, err := lines.next(ctx)
		if errors.Is(err, io.EOF) {
			return total, last, nil
		}

		if err != nil {
			return 0, 0, err
		}

		total++

		if total == last+1 && total < first+limit && text.add(fmt.Sprintf("%6d\t%s\n", total, shownLine(line, cut))) {
			last = total
		}
	}
}

// readSummary says which lines of a file of total lines read_file returned:
// first to last.
func readSummary(first, last, total int) string {
	switch {
	case total == 0:
		return "The file is empty."
	case first > total:
		return fmt.Sprintf("The file has %d lines, none from line %d.", total, first)
	case last < total:
		return fmt.Sprintf("Lines %d to %d of %d; read on from line %d.", first, last, total, last+1)
	}

	return fmt.Sprintf("Lines %d to %d of %d.", first, last, total)
}

// listInput is what list_files is given: a directory, and a pattern its
// entries' names match, as in the shell, or nothing for every entry.
type listInput struct {
	Directory string `json:"directory"`
	Pattern   string `json:"pattern"`
}

// listFiles returns the entries of input's directory that match its
// pattern, by name: a directory ends with a slash, a symbolic link says
// where it leads, a regular file its size.
func (f fileTools) listFiles(input listInput) (string, error) {
	if _, err := filepath.Match(input.Pattern, ""); err != nil {
		return "", fmt.Errorf("the pattern %q: %w", input.Pattern, err)
	}

	dir, err := f.open(input.Directory, kindDirectory)
	if err != nil {
		return "", err
	}
	defer dir.close()

	entries, err := dir.file.ReadDir(-1)
	if err != nil {
		return "", fmt.Errorf("listing %s: %w", input.Directory, err)
	}

	slices.SortFunc(entries, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })

	text := boundedText{limit: f.bounds.resultBytes, Builder: strings.Builder{}}
	shown, more := 0, 0

	for _, entry := range entries {
		if matched, _ := filepath.Match(input.Pattern, entry.Name()); input.Pattern != "" && !matched {
			continue
		}

		if shown == f.bounds.entries || !text.add(describeEntry(dir.resolved, entry)+"\n") {
			more++

			continue
		}

		shown++
	}

	return text.String() + listSummary(shown, more, input.Pattern), nil
}

// describeEntry returns the line of list_files about entry, of the
// directory whose real path is dir.
func describeEntry(dir string, entry fs.DirEntry) string {
	name := shownLine([]byte(entry.Name()), false)

	switch mode := entry.Type(); {
	case mode.IsDir():
		return name + "/"
	case mode&fs.ModeSymlink != 0:
		target, err := os.Readlink(filepath.Join(dir, entry.Name()))
		if err != nil {
			return name + " -> ?"
		}

		return name + " -> " + shownLine([]byte(target), false)
	case mode.IsRegular():
		info, err := entry.Info()
		if err != nil {
			return name
		}

		return name + " (" + strconv.FormatInt(info.Size(), 10) + " bytes)"
	}

	return name + " (" + kindName(entry.Type()) + ")"
}

// kindName names the kind of file mode is, neither a regular file, a
// directory nor a symbolic link.
func kindName(mode fs.FileMode) string {
	switch {
	case mode&fs.ModeNamedPipe != 0:
		return "a FIFO"
	case mode&fs.ModeSocket != 0:
		return "a socket"
	case mode&fs.ModeDevice != 0:
		return "a device"
	}

	return "neither a file nor a directory"
}

// listSummary says what list_files returned: shown entries, more left out,
// and whether a pattern chose them.
func listSummary(shown, more int, pattern string) string {
	switch {
	case shown == 0 && more == 0 && pattern != "":
		return "No entry matches."
	case shown == 0 && more == 0:
		return "The directory is empty."
	case more > 0:
		return fmt.Sprintf("And %d more: a pattern narrows the list.", more)
	}

	return ""
}

// searchInput is what search_files is given: the text, or with Regex the
// regular expression, its lines are searched for; the file, or the
// directory whose files are searched, and theirs; and a pattern of the
// names of those files, as in the shell, or nothing for every file.
type searchInput struct {
	Pattern string `json:"pattern"`
	Path    string `json:"path"`
	Regex   bool   `json:"regex"`
	Name    string `json:"name"`
}

// Why a search stopped before its end.
var (
	errEnoughMatches = errors.New("enough matches")
	errEnoughRead    = errors.New("enough read")
)

// searchFiles returns the lines of input's files that match, each with its
// path and number. The files of a directory are searched in the order of
// their names, binary files left out, and only those that are in the
// investigation's directories, whichever symbolic links lead to them.
func (f fileTools) searchFiles(ctx context.Context, input searchInput) (string, error) {
	source := regexp.QuoteMeta(input.Pattern)
	if input.Regex {
		source = input.Pattern
	}

	pattern, err := regexp.Compile(source)
	if err != nil {
		return "", fmt.Errorf("the pattern %q is no regular expression: %w", input.Pattern, err)
	}

	if _, err := filepath.Match(input.Name, ""); err != nil {
		return "", fmt.Errorf("the name %q: %w", input.Name, err)
	}

	start, err := f.open(input.Path, kindRegular|kindDirectory)
	if err != nil {
		return "", err
	}

	search := &fileSearch{
		tools: f, pattern: pattern, name: input.Name,
		text: boundedText{limit: f.bounds.resultBytes, Builder: strings.Builder{}}, matches: 0, read: 0, binary: 0, left: 0,
	}

	if start.kind == kindRegular {
		err = search.file(ctx, start, input.Path, false)
	} else {
		start.close()
		err = search.tree(ctx, start.resolved, input.Path)
	}

	if err != nil && !errors.Is(err, errEnoughMatches) && !errors.Is(err, errEnoughRead) {
		return "", err
	}

	return search.text.String() + search.summary(err), nil
}

// fileSearch is a search of search_files under way: for pattern, in the files
// named as name matches, what it has found, and how far it went.
type fileSearch struct {
	tools   fileTools
	pattern *regexp.Regexp
	name    string
	text    boundedText
	// matches is how many lines matched, read how many bytes were read,
	// binary how many binary files were left out, and left how many
	// files it may not or cannot read.
	matches int
	read    int64
	binary  int
	left    int
}

// tree searches the files of the directory whose real path is dir, shown
// as shown, and of each directory in it, without following a symbolic link
// to a directory.
func (s *fileSearch) tree(ctx context.Context, dir, shown string) error {
	//nolint:wrapcheck // The errors of the search's own, which it reads.
	return filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}

		if err != nil {
			s.left++

			return nil //nolint:nilerr // What cannot be read is counted and the search goes on.
		}

		if entry.IsDir() {
			return nil
		}

		if matched, _ := filepath.Match(s.name, entry.Name()); s.name != "" && !matched {
			return nil
		}

		file, err := s.tools.open(path, kindRegular)
		if err != nil {
			// A symbolic link to a directory is not followed.
			if !errors.Is(err, errNotRegular) || entry.Type()&fs.ModeSymlink == 0 {
				s.left++
			}

			return nil
		}

		relative, _ := filepath.Rel(dir, path)

		return s.file(ctx, file, filepath.Join(shown, relative), true)
	})
}

// file searches file, shown as shown, then closes it; a file of a tree that
// is binary is left out.
func (s *fileSearch) file(ctx context.Context, file checkedFile, shown string, tree bool) error {
	defer file.close()

	counted := &countingReader{reader: file.file, read: &s.read}
	reader := bufio.NewReader(counted)

	if tree {
		if head, _ := reader.Peek(binaryPeek); bytes.IndexByte(head, 0) >= 0 {
			s.binary++

			return nil
		}
	}

	lines := lineReader{reader: reader, keep: s.tools.bounds.matchBytes, line: nil, count: 0}

	for number := 1; ; number++ {
		line, _, err := lines.next(ctx)
		if errors.Is(err, io.EOF) {
			return nil
		}

		if err != nil {
			s.left++

			return nil
		}

		if s.pattern.Match(line) {
			shownLine := shownLine(line[:min(len(line), s.tools.bounds.lineBytes)], len(line) > s.tools.bounds.lineBytes)
			if !s.text.add(fmt.Sprintf("%s:%d: %s\n", shown, number, shownLine)) {
				return errEnoughMatches
			}

			s.matches++
			if s.matches == s.tools.bounds.matches {
				return errEnoughMatches
			}
		}

		if s.read > s.tools.bounds.searchBytes {
			return errEnoughRead
		}
	}
}

// summary says what the search found, and why it stopped, as stopped says.
func (s *fileSearch) summary(stopped error) string {
	var said []string

	switch {
	case errors.Is(stopped, errEnoughMatches):
		said = append(said, "It stopped at the most lines one search returns: a narrower search finds any more.")
	case errors.Is(stopped, errEnoughRead):
		said = append(said, "It stopped at the most bytes one search reads: a narrower search finds any more.")
	case s.matches == 0:
		said = append(said, "No line matches.")
	}

	if s.binary > 0 {
		said = append(said, fmt.Sprintf("Binary files left out: %d.", s.binary))
	}

	if s.left > 0 {
		said = append(said, fmt.Sprintf("Files left out, which it may not or cannot read: %d.", s.left))
	}

	return strings.Join(said, " ")
}

// binaryPeek is how many bytes of a file are looked at to tell a binary
// file: one with a NUL byte among them.
const binaryPeek = 8 << 10

// countingReader is reader, which adds to read the bytes read from it.
type countingReader struct {
	reader io.Reader
	read   *int64
}

func (c *countingReader) Read(data []byte) (int, error) {
	n, err := c.reader.Read(data)
	*c.read += int64(n)

	return n, err //nolint:wrapcheck // A reader's errors, io.EOF among them, as they are.
}

// checkedFile is a file open for reading whose real path is in the
// investigation's directories: resolved, as the kernel has it.
type checkedFile struct {
	file     *os.File
	resolved string
	kind     fileKind
}

// close closes the file, which was only read.
func (c checkedFile) close() {
	_ = c.file.Close()
}

// errNotRegular is the error of a path that names no regular file, where
// a tool reads one.
var errNotRegular = errors.New("not a regular file")

// open opens path, an absolute path, for reading, once both path and the
// real path of the file it leads to are in the investigation's
// directories, and the file is of a kind of want. The file is opened
// before its real path is checked, so that the check holds for the file
// read, whatever symbolic links or .. led to it, and a link from one of
// the directories to another, such as /etc/portage/make.profile, is
// followed; and opened so as to read nothing until then, so that no
// device and no FIFO is ever opened for reading.
func (f fileTools) open(path string, want fileKind) (checkedFile, error) {
	if !filepath.IsAbs(path) {
		return checkedFile{}, fmt.Errorf("%q is %w: give the whole path, from /", path, errNotAbsolute)
	}

	if !f.allows(filepath.Clean(path)) {
		return checkedFile{}, f.refusal(path)
	}

	var kind fileKind

	file, resolved, err := openChecked(path, func(resolved string, found fileKind) error {
		kind = found

		switch {
		case !f.allows(resolved):
			return f.refusal(path)
		case found&want != 0:
			return nil
		case found == kindDirectory:
			return fmt.Errorf("%s is a directory: %w", path, errNotRegular)
		case want == kindDirectory:
			return fmt.Errorf("%s is %w", path, errNotDirectory)
		}

		return fmt.Errorf("%s is neither a file nor a directory: %w", path, errNotRegular)
	})
	if err != nil {
		return checkedFile{}, err
	}

	return checkedFile{file: file, resolved: resolved, kind: kind}, nil
}

// allows reports whether path, absolute and clean, is in one of the
// investigation's directories.
func (f fileTools) allows(path string) bool {
	return slices.ContainsFunc(f.roots, func(root string) bool {
		return path == root || strings.HasPrefix(path, strings.TrimSuffix(root, "/")+"/")
	})
}

// refusal returns the error of a path outside the investigation's
// directories, which names them.
func (f fileTools) refusal(path string) error {
	return fmt.Errorf("%w: %s is outside the directories this investigation may read: %s", errRefused, path,
		strings.Join(f.dirs, ", "))
}

// boundedText is text that holds at most limit bytes.
type boundedText struct {
	strings.Builder

	limit int
}

// add adds s, when it fits, or when the text is empty, and reports whether
// it did.
func (b *boundedText) add(s string) bool {
	if b.Len() > 0 && b.Len()+len(s) > b.limit {
		return false
	}

	_, _ = b.WriteString(s)

	return true
}

// shownLine returns line as text, its bytes that are no UTF-8 replaced,
// and marked when it was cut.
func shownLine(line []byte, cut bool) string {
	text := strings.ToValidUTF8(string(line), "\uFFFD")
	if cut {
		return text + " [cut]"
	}

	return text
}

// lineReader reads lines from reader, keeping at most keep bytes of each.
type lineReader struct {
	reader *bufio.Reader
	keep   int
	// line is the buffer of the line last read, and count how many lines
	// were read.
	line  []byte
	count int
}

// newLineReader returns the lineReader of file that keeps keep bytes of
// each line.
func newLineReader(file io.Reader, keep int) lineReader {
	return lineReader{reader: bufio.NewReader(file), keep: keep, line: nil, count: 0}
}

// linesBetweenChecks is how many lines are read before the context is
// checked again.
const linesBetweenChecks = 1024

// check returns the error of ctx, once every linesBetweenChecks lines.
func (l *lineReader) check(ctx context.Context) error {
	l.count++

	if l.count%linesBetweenChecks != 1 {
		return nil
	}

	return ctx.Err() //nolint:wrapcheck // The run's own error.
}

// next returns the next line, without its newline, and whether it was cut;
// io.EOF once there is none. The line is valid until the next call.
func (l *lineReader) next(ctx context.Context) ([]byte, bool, error) {
	if err := l.check(ctx); err != nil {
		return nil, false, err
	}

	line, cut := l.line[:0], false

	for {
		chunk, err := l.reader.ReadSlice('\n')

		complete := err == nil
		if complete {
			chunk = chunk[:len(chunk)-1]
		}

		if room := l.keep - len(line); len(chunk) > room {
			chunk, cut = chunk[:room], true
		}

		line = append(line, chunk...)

		switch {
		case complete:
			l.line = line

			return line, cut, nil
		case errors.Is(err, bufio.ErrBufferFull):
			continue
		case errors.Is(err, io.EOF) && (len(line) > 0 || cut):
			l.line = line

			return line, cut, nil
		}

		return nil, false, err //nolint:wrapcheck // The reader's error, io.EOF among them.
	}
}
