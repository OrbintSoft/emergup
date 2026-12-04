#!/bin/bash
# SPDX-License-Identifier: GPL-3.0-or-later
#
# A stand-in for a cleaner of old kernels, such as eclean-kernel, in the
# integration tests: it removes nothing, and records the arguments it was
# given in /var/tmp/emergup-test-cleaner, as the user it runs as.

set -euo pipefail

printf '%s\n' "$*" >/var/tmp/emergup-test-cleaner
