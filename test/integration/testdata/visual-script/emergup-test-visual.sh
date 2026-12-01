#!/bin/bash
# SPDX-License-Identifier: GPL-3.0-or-later
#
# The graphical tool of the integration tests:
#
#   emergup-test-visual diff CURRENT NEW
#   emergup-test-visual merge OUTPUT NEW
#
# It appends to /tmp/emergup-test-visual a line with the user it runs as,
# the display it would open, and its arguments; a merge writes NEW to
# OUTPUT, a merge that takes the package's version.

set -euo pipefail

printf 'user=%s display=%s %s\n' "$(id -un)" "${DISPLAY-}" "$*" >> /tmp/emergup-test-visual

if [[ $1 == merge ]]; then
	cat -- "$3" > "$2"
fi
