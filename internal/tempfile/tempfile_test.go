// SPDX-License-Identifier: GPL-3.0-or-later

package tempfile_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/OrbintSoft/emergup/internal/tempfile"
)

// content is what the tests write.
const content = "[ai]\nbackend = \"claude-code\"\n"

func TestAFileIsWrittenThenRemoved(t *testing.T) {
	t.Parallel()

	files := tempfile.Files{Dir: t.TempDir()}

	first, err := files.Write(content)
	require.NoError(t, err)

	second, err := files.Write(content)
	require.NoError(t, err)
	assert.NotEqual(t, first, second, "each file is new")

	assert.True(t, filepath.IsAbs(first), "a command run elsewhere finds it")
	assert.Equal(t, files.Dir, filepath.Dir(first))
	assert.Regexp(t, `^emergup-[0-9]+$`, filepath.Base(first), "it says whose it is")

	data, err := os.ReadFile(first) //nolint:gosec // The file the test wrote, in its own directory.
	require.NoError(t, err)
	assert.Equal(t, content, string(data))

	info, err := os.Stat(first)
	require.NoError(t, err)
	assert.Equal(t, fs.FileMode(0o600), info.Mode().Perm(), "no other user reads it")

	require.NoError(t, files.Remove(first))

	_, err = os.Stat(first)
	require.ErrorIs(t, err, fs.ErrNotExist)
}

func TestFilesSayWhatFailed(t *testing.T) {
	t.Parallel()

	missing := filepath.Join(t.TempDir(), "missing")
	files := tempfile.Files{Dir: missing}

	_, err := files.Write(content)
	require.ErrorIs(t, err, fs.ErrNotExist)
	require.ErrorContains(t, err, "a temporary file in "+missing)

	err = files.Remove(filepath.Join(missing, "emergup-1"))
	require.ErrorIs(t, err, fs.ErrNotExist)
}

func TestTheTemporaryDirectoryIsTheDefault(t *testing.T) {
	t.Parallel()

	written, err := tempfile.Files{Dir: ""}.Write(content)
	require.NoError(t, err)

	t.Cleanup(func() { _ = os.Remove(written) })

	assert.Equal(t, filepath.Clean(os.TempDir()), filepath.Dir(written))
}

func TestARelativeDirectoryGivesAnAbsolutePath(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	cwd, err := os.Getwd()
	require.NoError(t, err)

	relative, err := filepath.Rel(cwd, dir)
	require.NoError(t, err)

	written, err := tempfile.Files{Dir: relative}.Write(content)
	require.NoError(t, err)
	assert.Equal(t, dir, filepath.Dir(written), "the elevated command may run in another directory")
}
