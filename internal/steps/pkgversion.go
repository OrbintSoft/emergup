// SPDX-License-Identifier: GPL-3.0-or-later

package steps

import (
	"cmp"
	"regexp"
	"strings"
)

// packageVersion is the version of a package, as the package manager
// specification defines it: "6.13.2b_rc3_p1-r2" has the numbers 6, 13 and
// 2, the letter b, the suffixes _rc3 and _p1, and the revision 2.
type packageVersion struct {
	numbers  []string
	letter   string
	suffixes []versionSuffix
	revision string
}

// versionSuffix is one suffix of a version: its kind, by rank, and its
// number, "" for none.
type versionSuffix struct {
	rank   int
	number string
}

// The ranks of the suffixes, in the order of the specification: _alpha <
// _beta < _pre < _rc < _p.
const (
	rankAlpha = iota
	rankBeta
	rankPre
	rankRC
	rankP
)

// suffixRanks gives the rank of each kind of suffix.
//
//nolint:gochecknoglobals // A table of the specification.
var suffixRanks = map[string]int{"alpha": rankAlpha, "beta": rankBeta, "pre": rankPre, "rc": rankRC, "p": rankP}

// The patterns of a version and of one of its suffixes.
var (
	versionPattern = regexp.MustCompile(
		`^([0-9]+(?:\.[0-9]+)*)([a-z]?)((?:_(?:alpha|beta|pre|rc|p)[0-9]*)*)(?:-r([0-9]+))?$`)
	suffixPattern = regexp.MustCompile(`_(alpha|beta|pre|rc|p)([0-9]*)`)
)

// parseVersion reads text as a version, and reports whether it is one.
func parseVersion(text string) (packageVersion, bool) {
	match := versionPattern.FindStringSubmatch(text)
	if match == nil {
		return packageVersion{numbers: nil, letter: "", suffixes: nil, revision: ""}, false
	}

	version := packageVersion{
		numbers: strings.Split(match[1], "."), letter: match[2], suffixes: nil, revision: match[4],
	}

	for _, suffix := range suffixPattern.FindAllStringSubmatch(match[3], -1) {
		version.suffixes = append(version.suffixes, versionSuffix{rank: suffixRanks[suffix[1]], number: suffix[2]})
	}

	return version, true
}

// compareVersions returns -1, 0 or +1 as left is older than, the same as
// or newer than right, by the algorithms of the specification: the
// numbers, the letter, the suffixes, then the revision.
func compareVersions(left, right packageVersion) int {
	if order := compareNumbers(left.numbers, right.numbers); order != 0 {
		return order
	}

	if order := strings.Compare(left.letter, right.letter); order != 0 {
		return order
	}

	if order := compareSuffixes(left.suffixes, right.suffixes); order != 0 {
		return order
	}

	return compareIntegers(left.revision, right.revision)
}

// compareNumbers compares the numbers of two versions. The first ones are
// integers; a later one that starts with 0 is a fraction, compared as a
// string without its trailing zeros, so 1.1 is newer than 1.01. With the
// shared ones equal, more numbers are newer.
func compareNumbers(left, right []string) int {
	if order := compareIntegers(left[0], right[0]); order != 0 {
		return order
	}

	for index := 1; index < min(len(left), len(right)); index++ {
		var order int
		if strings.HasPrefix(left[index], "0") || strings.HasPrefix(right[index], "0") {
			order = strings.Compare(strings.TrimRight(left[index], "0"), strings.TrimRight(right[index], "0"))
		} else {
			order = compareIntegers(left[index], right[index])
		}

		if order != 0 {
			return order
		}
	}

	return cmp.Compare(len(left), len(right))
}

// compareSuffixes compares the suffixes of two versions in turn, by rank
// then by number. With the shared ones equal, a further suffix makes a
// version newer when it is _p, and older otherwise: 6.13_rc3_p1 is newer
// than 6.13_rc3, and 6.13_rc3 newer than 6.13_rc3_beta.
func compareSuffixes(left, right []versionSuffix) int {
	for index := range min(len(left), len(right)) {
		if order := cmp.Compare(left[index].rank, right[index].rank); order != 0 {
			return order
		}

		if order := compareIntegers(left[index].number, right[index].number); order != 0 {
			return order
		}
	}

	switch {
	case len(left) > len(right):
		return furtherSuffix(left[len(right)])
	case len(right) > len(left):
		return -furtherSuffix(right[len(left)])
	}

	return 0
}

// furtherSuffix returns how a version with suffix after the suffixes it
// shares with another compares with it.
func furtherSuffix(suffix versionSuffix) int {
	if suffix.rank == rankP {
		return 1
	}

	return -1
}

// compareIntegers compares two decimal integers of any length, "" being
// 0.
func compareIntegers(left, right string) int {
	left, right = strings.TrimLeft(left, "0"), strings.TrimLeft(right, "0")
	if order := cmp.Compare(len(left), len(right)); order != 0 {
		return order
	}

	return strings.Compare(left, right)
}
