// SPDX-License-Identifier: GPL-3.0-or-later

package ai

import (
	"fmt"
	"io/fs"
	"os"
	"strconv"

	"golang.org/x/sys/unix"
)

// openChecked opens path for reading once allow, given the real path of
// the file it leads to and its kind, returns nil, and returns the file and
// that real path. The file is first opened with O_PATH, which reads
// nothing, opens no device and waits for no FIFO; its real path is read
// back from /proc and its kind from the descriptor itself; then it is
// opened for reading through /proc, which opens that same file whatever
// has changed on the way to it since.
func openChecked(path string, allow func(resolved string, kind fileKind) error) (*os.File, string, error) {
	descriptor, err := unix.Open(path, unix.O_PATH|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, "", &fs.PathError{Op: "open", Path: path, Err: err}
	}
	defer func() { _ = unix.Close(descriptor) }()

	link := "/proc/self/fd/" + strconv.Itoa(descriptor)

	resolved, err := os.Readlink(link)
	if err != nil {
		return nil, "", fmt.Errorf("the real path of %s: %w", path, err)
	}

	var stat unix.Stat_t
	if err := unix.Fstat(descriptor, &stat); err != nil {
		return nil, "", &fs.PathError{Op: "stat", Path: path, Err: err}
	}

	if err := allow(resolved, kindOf(stat.Mode)); err != nil {
		return nil, "", err
	}

	readable, err := unix.Open(link, unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, "", &fs.PathError{Op: "open", Path: path, Err: err}
	}

	return os.NewFile(uintptr(readable), path), resolved, nil
}

// kindOf returns the kind of file whose mode, as stat has it, is mode.
func kindOf(mode uint32) fileKind {
	switch mode & unix.S_IFMT {
	case unix.S_IFREG:
		return kindRegular
	case unix.S_IFDIR:
		return kindDirectory
	}

	return kindOther
}
