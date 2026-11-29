// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !linux

package ai

import (
	"errors"
	"os"
)

// openChecked would open path once allow accepts the real path of its
// file; only Linux tells emergup the real path of a file it has opened, so
// on this system no file is read.
func openChecked(path string, _ func(resolved string, kind fileKind) error) (*os.File, string, error) {
	return nil, "", errors.New(path + ": files are read only on Linux, where the real path of an open file is known")
}
