#!/bin/bash
# SPDX-License-Identifier: GPL-3.0-or-later
#
# The merge command of the integration tests: emergup-test-merge OUTPUT
# BASE. It appends to /tmp/emergup-test-merge a line with the user it runs
# as, its arguments and the conflicts OUTPUT marks when it starts, then
# writes BASE to OUTPUT, as a merge that keeps the base.

set -euo pipefail

output=$1
base=$2
conflicts=$(grep --count '^<<<<<<< ' -- "$output" || true)

printf 'user=%s output=%s base=%s conflicts=%s\n' "$(id -un)" "$output" "$base" "$conflicts" >> /tmp/emergup-test-merge
cat -- "$base" > "$output"
