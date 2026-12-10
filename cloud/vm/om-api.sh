#!/bin/sh
# Calls OpenMessage on this server with its control token, so the call still
# works once the server refuses calls without it (OPENMESSAGES_CONTROL_AUTH=enforce,
# upstream #261). Every script on the VM that talks to OpenMessage uses this.
#
#   om-api /api/status -s -m 5        any curl options after the path
#
# The token goes to curl on stdin (-K -), never on the command line, so it
# doesn't show in a process list. Without a readable token it calls without
# one, which works while the server is in accept-and-log mode. Run it as root
# or as the openmessage user: the token file is theirs (mode 600).
TOKEN_FILE=${OM_CONTROL_TOKEN_FILE:-/var/lib/openmessage/control.token}
BASE=${OM_API_BASE:-http://127.0.0.1:7007}
path=${1:?usage: om-api <path> [curl options]}
shift
tok=$( { tr -d '[:space:]' < "$TOKEN_FILE"; } 2>/dev/null || true)
case "$tok" in
  *[!0-9a-fA-F]*|'') curl "$@" "$BASE$path" ;;
  *) printf 'header = "Authorization: Bearer %s"\n' "$tok" | curl -K - "$@" "$BASE$path" ;;
esac
