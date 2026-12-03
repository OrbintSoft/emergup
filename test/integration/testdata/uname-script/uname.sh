#!/bin/bash
# SPDX-License-Identifier: GPL-3.0-or-later
#
# A stand-in for uname in the integration tests, whose containers run the
# host's kernel. Asked for the release alone (-r), as emergup asks, it
# prints the release in /etc/emergup-test-release: that of the running
# kernel the test sets up. Anything else goes to the real uname.

set -euo pipefail

if [[ $# -eq 1 && "$1" == -r ]]; then
	cat /etc/emergup-test-release
	exit 0
fi

exec /usr/bin/uname "$@"
