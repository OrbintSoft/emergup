#!/bin/bash
# SPDX-License-Identifier: GPL-3.0-or-later
#
# Stands in for the kernel's make olddefconfig in the kernel trees of the
# integration tests, on the configuration given: it gives the new option
# of the tests, CONFIG_EMERGUP_NEW, its default, y, unless the
# configuration has a value for it, and drops the value of
# CONFIG_EMERGUP_UNMET, an option whose dependencies are never met. As
# kconfig does, it writes a new file next to the configuration and renames
# it over it, the old one kept as <configuration>.old, unless
# KCONFIG_OVERWRITECONFIG is set: then it writes the configuration in
# place, which keeps its owner and its mode.
#
# usage: emergup-test-olddefconfig <configuration>

set -euo pipefail

config=$1

# The command substitution drops the last newline, which printf puts back.
made=$(
	grep -v -e '^CONFIG_EMERGUP_UNMET=' -e '^# CONFIG_EMERGUP_UNMET is not set$' "$config" || true
	grep -q -e '^CONFIG_EMERGUP_NEW=' -e '^# CONFIG_EMERGUP_NEW is not set$' "$config" ||
		echo 'CONFIG_EMERGUP_NEW=y'
)

if [[ -n ${KCONFIG_OVERWRITECONFIG:-} ]]; then
	printf '%s\n' "$made" >"$config"
else
	printf '%s\n' "$made" >"$config.$$.tmp"
	mv "$config" "$config.old"
	mv "$config.$$.tmp" "$config"
fi
