#!/bin/bash
# SPDX-License-Identifier: GPL-3.0-or-later
#
# The Claude Code of the integration tests. `claude auth status` appends
# to /tmp/emergup-test-claude-auth a line with the user it runs as and its
# arguments, and says in JSON that the user is logged in, unless
# /tmp/emergup-test-claude-logged-out exists: then that they are not, and
# exits with 1, as Claude Code does. Every other call appends to
# /tmp/emergup-test-claude a line with the user it runs as, its working
# directory and its arguments. With -p it saves the request it reads on
# its standard input to /tmp/emergup-test-claude-request-<session> and
# answers with the events of Claude Code's stream-json output: those of the
# proposal of the tests for a request for commands, and those of the
# investigation of the tests for a request in don't ask mode, when a test
# has installed them; otherwise it is a chat that writes one line and ends.

set -euo pipefail

if [[ "${1:-}" == "auth" ]]; then
	printf 'user=%s args=%s\n' "$(id -un)" "$*" >>/tmp/emergup-test-claude-auth

	if [[ -e /tmp/emergup-test-claude-logged-out ]]; then
		echo '{"loggedIn":false,"authMethod":"none","apiProvider":"firstParty"}'
		exit 1
	fi

	echo '{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","email":"tester@example.org"}'
	exit 0
fi

printf 'user=%s dir=%s args=%s\n' "$(id -un)" "$PWD" "$*" >>/tmp/emergup-test-claude

session=""
print=false
investigating=false
previous=""

for argument in "$@"; do
	case "$previous" in
	--session-id | --resume) session="$argument" ;;
	--permission-mode) [[ "$argument" == "dontAsk" ]] && investigating=true ;;
	esac

	if [[ "$argument" == "-p" ]]; then
		print=true
	fi

	previous="$argument"
done

if ! "$print"; then
	echo "The chat of the integration tests, in session $session."
	exit 0
fi

request="/tmp/emergup-test-claude-request-$session"
cat >"$request"

investigation=/usr/local/share/emergup-test/claude-investigation.jsonl

if "$investigating" && [[ -e "$investigation" ]]; then
	sed "s/@SESSION@/$session/g" "$investigation"
	exit 0
fi

proposal=/usr/local/share/emergup-test/claude-proposal.jsonl

if [[ -e "$proposal" ]] && grep -q '^Answer with one JSON object and nothing else' "$request"; then
	sed "s/@SESSION@/$session/g" "$proposal"
	exit 0
fi

event() {
	printf '%s\n' "$1"
}

event '{"type":"system","subtype":"init","session_id":"'"$session"'"}'
event '{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"The compile phase of "}},"session_id":"'"$session"'"}'
event '{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"emergup-test/upgrade-1.2 dies.\n"}},"session_id":"'"$session"'"}'
event '{"type":"assistant","message":{"content":[{"type":"text","text":"not shown twice"}]},"session_id":"'"$session"'"}'
event '{"type":"result","subtype":"success","is_error":false,"result":"done","session_id":"'"$session"'"}'
