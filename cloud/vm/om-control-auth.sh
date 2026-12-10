#!/bin/sh
# Turns stricter access on or off for this server (upstream #261).
#
#   sudo om-control-auth enforce   refuse calls to OpenMessage without its key
#   sudo om-control-auth log       accept them and log them (the default)
#   om-control-auth                show the current setting
#
# The setting lives in /etc/openmessage/control-auth.env, which updates never
# touch, and openmessage.service reads it. Switch it on only once this
# server's Claude connector sends the key (setup-connector.sh puts it there):
# otherwise the connector, the status page and the Reconnect page get refused.
set -eu
F=${OM_CONTROL_AUTH_FILE:-/etc/openmessage/control-auth.env}
case "${1:-}" in
  '') sed -n 's/^OPENMESSAGES_CONTROL_AUTH=//p' "$F" 2>/dev/null | grep . || echo log ;;
  enforce|log)
    install -d -m 750 -o root -g openmessage "$(dirname "$F")" 2>/dev/null || install -d -m 755 "$(dirname "$F")"
    printf 'OPENMESSAGES_CONTROL_AUTH=%s\n' "$1" > "$F.tmp" && chmod 644 "$F.tmp" && mv "$F.tmp" "$F"
    systemctl restart openmessage
    echo "OpenMessage restarted with stricter access: $1" ;;
  *) echo "usage: om-control-auth [enforce|log]" >&2; exit 2 ;;
esac
