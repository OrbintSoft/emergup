#!/bin/bash
# SPDX-License-Identifier: GPL-3.0-or-later
#
# A stand-in for an initramfs tool, such as dracut, in the integration
# tests, which build no real kernel: given a kernel release and a file, it
# writes into the file a line that names the release, as the initramfs of
# that kernel.

set -euo pipefail

if [[ $# -ne 2 ]]; then
	echo "usage: ${0##*/} <release> <file>" >&2
	exit 2
fi

printf 'the initramfs of %s\n' "$1" >"$2"
