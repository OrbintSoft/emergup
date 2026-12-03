#!/bin/bash
# SPDX-License-Identifier: GPL-3.0-or-later
#
# Runs a command with the text of the first argument on its standard
# input, a pipe that ends with the text. The integration tests give a
# command its input so, inside the container: docker exec can fail to end
# the standard input it passes on when the host is busy, and the command
# then waits for the end of its input forever.
#
# usage: emergup-test-input <input> <command> [<argument>...]

set -euo pipefail

input=$1
shift

exec "$@" < <(printf '%s' "$input")
