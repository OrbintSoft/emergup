// SPDX-License-Identifier: GPL-3.0-or-later

// Package tempfile writes the temporary files that a command run as root
// reads, such as a file it puts in place: they are the invoking user's,
// and no other user reads them.
package tempfile

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Files writes them in Dir; "" is the directory of os.TempDir.
type Files struct {
	Dir string
}

// Write writes content to a new file, which it names emergup- followed by
// digits, and returns its absolute path.
func (f Files) Write(content string) (string, error) {
	dir := f.Dir
	if dir == "" {
		dir = os.TempDir()
	}

	// A relative TMPDIR would name a file that a command run in another
	// directory does not find.
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("writing a temporary file in %s: %w", f.Dir, err)
	}

	file, err := os.CreateTemp(dir, "emergup-*")
	if err != nil {
		return "", fmt.Errorf("writing a temporary file in %s: %w", dir, err)
	}

	_, err = file.WriteString(content)

	if err := errors.Join(err, file.Close()); err != nil {
		_ = os.Remove(file.Name())

		return "", fmt.Errorf("writing %s: %w", file.Name(), err)
	}

	return file.Name(), nil
}

// Remove removes the file at path.
func (Files) Remove(path string) error {
	return os.Remove(path) //nolint:wrapcheck // The error names the file.
}
