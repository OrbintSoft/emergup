#!/bin/bash
# SPDX-License-Identifier: GPL-3.0-or-later
#
# A stand-in for a cleaner of old kernels that fails partway, in the
# integration tests: it removes the paths it was given, then exits with
# status 1, as a cleaner that removed some kernels before an error does.

set -euo pipefail

rm --recursive --force -- "$@"
exit 1
