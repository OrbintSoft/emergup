// SPDX-License-Identifier: GPL-3.0-or-later

package steps

import (
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
)

// The regular expressions of grep's -E and Go's agree on what
// releasePattern uses: alternation, anchors, bracket expressions with
// character classes, and characters escaped with a backslash.

func TestReleasePatternMatchesTheReleaseAlone(t *testing.T) {
	t.Parallel()

	pattern := regexp.MustCompile(releasePattern("6.12.8-gentoo"))

	for _, line := range []string{
		"6.12.8-gentoo",
		"\tlinux\t/vmlinuz-6.12.8-gentoo root=UUID=0 ro",
		"\tinitrd\t/initramfs-6.12.8-gentoo.img",
		"menuentry 'Gentoo GNU/Linux, with Linux 6.12.8-gentoo' {",
		"linux /6.12.8-gentoo/linux",
		"version 6.12.8-gentoo",
	} {
		assert.True(t, pattern.MatchString(line), line)
	}

	for _, line := range []string{
		"\tlinux\t/vmlinuz-6.12.8-gentoo-r1 root=UUID=0 ro",
		"\tinitrd\t/initramfs-6.12.8-gentoo-r1.img",
		"6.12.8-gentoo+",
		"6.12.8-gentoo_dist",
		"6.12.8-gentoox",
		"6.12.8-gentoo2",
		"16.12.8-gentoo",
		"v6.12.8-gentoo",
		"2.6.12.8-gentoo",
		"6x12.8-gentoo",
	} {
		assert.False(t, pattern.MatchString(line), line)
	}
}

func TestReleasePatternEscapesTheSpecialCharacters(t *testing.T) {
	t.Parallel()

	const release = `6.12.8-a+b*c?d(e)f|g{1}h[i]j^k$l\m`

	pattern := regexp.MustCompile(releasePattern(release))

	assert.True(t, pattern.MatchString("vmlinuz-"+release))
	assert.False(t, pattern.MatchString("vmlinuz-6x12.8-aab*c?d(e)f|g{1}h[i]j^k$l\\m"), "a dot is a dot")
	assert.False(t, pattern.MatchString("vmlinuz-6.12.8-a+b*c?d(e)f"), "a bar is a bar, not an alternation")
}
