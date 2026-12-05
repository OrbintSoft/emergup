#!/bin/bash
# SPDX-License-Identifier: GPL-3.0-or-later
#
# Stands in for dracut in the integration tests, which build no real
# kernel. Given a kernel release with --kver and a file, it writes into the
# file a line that names the release, as the initramfs of that kernel;
# --force, with which dracut overwrites the file, changes nothing here.
#
# usage: dracut [--force] --kver <release> <file>

set -euo pipefail

usage() {
	echo "usage: ${0##*/} [--force] --kver <release> <file>" >&2
	exit 2
}

release=

while [[ $# -gt 1 ]]; do
	case $1 in
	--force)
		shift
		;;
	--kver)
		[[ $# -gt 2 ]] || usage
		release=$2
		shift 2
		;;
	*)
		usage
		;;
	esac
done

[[ $# -eq 1 && -n $release ]] || usage

printf 'the initramfs of %s\n' "$release" >"$1"
