#!/bin/bash
# SPDX-License-Identifier: GPL-3.0-or-later
#
# The AI of the integration tests, a command backend. It saves the request
# it reads on its standard input to /tmp/emergup-test-ai-request, after a
# first line naming the user it runs as, and answers with two fixed lines;
# a request for commands it answers with the proposal of the tests instead,
# a request for a merged configuration file with the merge of the tests,
# and a request for values of kernel options with the values of the
# tests, when a test has installed them.

set -euo pipefail

{
	printf 'user=%s\n' "$(id -un)"
	cat
} >/tmp/emergup-test-ai-request

merge=/usr/local/share/emergup-test/merge.json

if [[ -e "$merge" ]] && grep -q '^{"file": "the whole merged file' /tmp/emergup-test-ai-request; then
	cat "$merge"
	exit 0
fi

values=/usr/local/share/emergup-test/values.json

if [[ -e "$values" ]] && grep -q '^{"values": \[{"option": "CONFIG_NAME"' /tmp/emergup-test-ai-request; then
	cat "$values"
	exit 0
fi

proposal=/usr/local/share/emergup-test/proposal.json

if [[ -e "$proposal" ]] && grep -q '^Answer with one JSON object and nothing else' /tmp/emergup-test-ai-request; then
	cat "$proposal"
	exit 0
fi

echo "The compile phase of emergup-test/upgrade-1.2 dies: this version does not build."
echo "This answer comes from the AI of the integration tests."
