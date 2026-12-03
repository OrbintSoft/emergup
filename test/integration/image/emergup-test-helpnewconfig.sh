#!/bin/bash
# SPDX-License-Identifier: GPL-3.0-or-later
#
# Stands in for the kernel's make helpnewconfig in the kernel trees of the
# integration tests, run in a tree: the options the tree knows are those
# its own configuration, .config, sets. For each of them that the
# configuration given has no value for, it writes a help, as the kernel
# writes one, between two lines of dashes. A tree without a configuration
# knows no option.
#
# usage: emergup-test-helpnewconfig <configuration>

set -euo pipefail

given=$1

[[ -e .config ]] || exit 0

comm -23 \
	<(sed -n 's/^\(CONFIG_[A-Za-z0-9_]*\)=.*/\1/p' .config | sort) \
	<(sed -n -e 's/^\(CONFIG_[A-Za-z0-9_]*\)=.*/\1/p' -e 's/^# \(CONFIG_[A-Za-z0-9_]*\) is not set$/\1/p' "$given" | sort) |
	while read -r option; do
		printf -- '-----\n\n%s:\n\nThe help of %s.\n\nSymbol: %s [=n]\nType  : bool\n\n-----\n' \
			"$option" "$option" "${option#CONFIG_}"
	done
