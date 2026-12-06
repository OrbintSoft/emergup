#!/bin/bash
# SPDX-License-Identifier: GPL-3.0-or-later
#
# Stands in for the kernel's scripts/config in the kernel trees of the
# integration tests: it sets options in a configuration file, one command
# after the other, as the kernel's does, an option named with CONFIG_ or
# without; for each it writes a new file next to the configuration, the
# option's old line left out and its new one at the end, and renames it
# over the configuration.
#
# usage: config --file <configuration> <command>...
# where a command is --enable, --module or --disable <option>,
# --set-val <option> <value>, or --set-str <option> <string>.

set -euo pipefail

usage() {
	echo "usage: ${0##*/} --file <configuration> <command>..." >&2
	exit 2
}

[[ $# -ge 2 && $1 == --file ]] || usage
file=$2
shift 2

while [[ $# -gt 0 ]]; do
	[[ $# -ge 2 ]] || usage
	option=CONFIG_${2#CONFIG_}

	case $1 in
	--enable) line="$option=y" ;;
	--module) line="$option=m" ;;
	--disable) line="# $option is not set" ;;
	--set-val)
		[[ $# -ge 3 ]] || usage
		line="$option=$3"
		shift
		;;
	--set-str)
		[[ $# -ge 3 ]] || usage
		line="$option=\"$3\""
		shift
		;;
	*) usage ;;
	esac
	shift 2

	{
		grep -v -e "^$option=" -e "^# $option is not set\$" "$file" || true
		printf '%s\n' "$line"
	} >"$file.swp"
	mv "$file.swp" "$file"
done
