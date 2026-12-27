#!/usr/bin/env bash
# Removes one person's OpenMessage setup: the reverse of deploy.sh. Shows what
# it will delete and asks you to type the user name before deleting anything.
#
#   cloud/teardown.sh --user <short-name> [--project <id>] [--zone us-east1-b] [--name om-<user>]
#                     [--tunnel <name>] [--worker <name>] [--delete-project] [--dry-run] [--yes]
#
# Deletes, where it finds them:
#   - the VM (its disk and everything on it: messages, pairing, alerts)
#   - the connector Worker, its VPC services (origin, and the Reconnect page's
#     PAIR service if any) and KV namespace (from
#     cloud/worker/wrangler.<user>.toml), and the Cloudflare tunnel the VPC
#     service used, unless another VPC service still uses that tunnel
#   - the email alerts set-email-alerts.sh made in the project: the two alert
#     policies, the uptime check and the email channels. Kept if another VM is
#     still in the project (it uses them too); gone with --delete-project anyway
#   - with --delete-project: the whole Google Cloud project (Google keeps it
#     recoverable for 30 days) and its budget alert. That also removes the
#     Google OAuth client.
#   - the local records: wrangler.<user>.toml, the deploy state file, the
#     status and Reconnect links, the hand-back report, the fleet entry
# VM name, zone and project come from the fleet entry if there is one
# (doctor.sh --all); flags override. Wrangler must be signed in to the user's
# Cloudflare account. It then lists what to remove by hand (the claude.ai
# connector, a Cloudflare Access app).
# --tunnel deletes that tunnel even without a Worker config (same in-use check).
# --worker finds a Worker by name when wrangler.<user>.toml is gone (its VPC
# services <worker>-origin and <worker>-pair, and KV namespace <worker>-oauth).
# It keeps a Worker, VPC service or KV namespace that another wrangler*.toml in
# cloud/worker still uses (it can only see those configs).
set -euo pipefail

HERE=$(cd "$(dirname "$0")" && pwd)
USER_NAME= PROJECT= ZONE= NAME= TUNNEL= WORKER_ARG= DELETE_PROJECT=no DRY=no YES=no
while [ $# -gt 0 ]; do
  case "$1" in
    --user) USER_NAME=$2; shift 2 ;;
    --project) PROJECT=$2; shift 2 ;;
    --zone) ZONE=$2; shift 2 ;;
    --name) NAME=$2; shift 2 ;;
    --tunnel) TUNNEL=$2; shift 2 ;;
    --worker) WORKER_ARG=$2; shift 2 ;;
    --delete-project) DELETE_PROJECT=yes; shift ;;
    --dry-run) DRY=yes; shift ;;
    --yes) YES=yes; shift ;;
    -h|--help) sed -n '2,30p' "$0"; exit 0 ;;
    *) echo "unknown option: $1" >&2; exit 2 ;;
  esac
done
[[ "$USER_NAME" =~ ^[a-z0-9-]+$ ]] || { echo "--user <short-name> is required (lowercase letters, digits, -)" >&2; exit 2; }

STATE_DIR=$HOME/.config/openmessage
FLEET=${OM_FLEET_FILE:-$STATE_DIR/fleet.tsv}
DONE=$STATE_DIR/deploy-$USER_NAME.done
PORT_FILE=$STATE_DIR/port-$USER_NAME
WDIR=$HERE/worker
CFG=$WDIR/wrangler.$USER_NAME.toml
UUID='[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}'
W() { (cd "$WDIR" && npx --no-install wrangler "$@"); }

# Fleet entry: label name zone project connector
if [ -s "$FLEET" ]; then
  IFS=$'\t' read -r _ f_name f_zone f_project _ < <(awk -F'\t' -v l="$USER_NAME" '$1 == l' "$FLEET") || true
  NAME=${NAME:-${f_name:-}} ZONE=${ZONE:-${f_zone:-}} PROJECT=${PROJECT:-${f_project:-}}
fi
NAME=${NAME:-om-$USER_NAME} ZONE=${ZONE:-us-east1-b}

cfg_val() { { grep -E "^$1 = \"" "$CFG" 2>/dev/null || true; } | head -1 | sed -E 's/^[A-Za-z_]+ = "(.*)"$/\1/'; }
WORKER= VPC_ID= PAIR_ID= KV_ID= AUTH= URL=
if [ -f "$CFG" ]; then
  WORKER=$(cfg_val name)
  AUTH=$(cfg_val AUTH_MODE)
  URL=$(cfg_val PUBLIC_URL)
  VPC_ID=$(grep -oE "service_id = \"$UUID\"" "$CFG" | grep -oE "$UUID" | head -1 || true)
  PAIR_ID=$(grep -A1 '^binding = "PAIR"' "$CFG" | grep -oE "$UUID" | head -1 || true)
  KV_ID=$(grep -oE '^id = "[0-9a-f]{32}"' "$CFG" | grep -oE '[0-9a-f]{32}' | head -1 || true)
elif [ -n "$WORKER_ARG" ]; then
  WORKER=$WORKER_ARG
  who=$(W whoami --json 2>/dev/null) || { echo "Wrangler isn't signed in." >&2; exit 1; }
  named=$(W vpc service list 2>/dev/null || true)
  VPC_ID=$(grep -E "│ *$UUID *│ *$WORKER-origin *│" <<<"$named" | grep -oE "$UUID" | head -1 || true)
  PAIR_ID=$(grep -E "│ *$UUID *│ *$WORKER-pair *│" <<<"$named" | grep -oE "$UUID" | head -1 || true)
  KV_ID=$(W kv namespace list 2>/dev/null | node -e "let s='';process.stdin.on('data',d=>s+=d).on('end',()=>{try{console.log((JSON.parse(s).find(n=>n.title==='$WORKER-oauth')||{}).id||'')}catch{}})" || true)
fi

# --- what exists -----------------------------------------------------------
echo "Looking up $USER_NAME's setup ..."
VM=no
if [ -n "$PROJECT" ] && gcloud compute instances describe "$NAME" --zone "$ZONE" --project "$PROJECT" --format='value(name)' >/dev/null 2>&1; then
  VM=yes
fi
PROJ=no BILLING= BUDGET=
if [ -n "$PROJECT" ] && [ "$DELETE_PROJECT" = yes ] && gcloud projects describe "$PROJECT" --format='value(projectId)' >/dev/null 2>&1; then
  PROJ=yes
  BILLING=$(gcloud billing projects describe "$PROJECT" --format='value(billingAccountName)' 2>/dev/null | sed 's|billingAccounts/||' || true)
  [ -z "$BILLING" ] || BUDGET=$(gcloud billing budgets list --billing-account "$BILLING" \
    --filter="displayName=\"openmessage $PROJECT\"" --format='value(name)' 2>/dev/null | head -1 || true)
fi

# Email alerts (set-email-alerts.sh). Left behind, the uptime check would mail
# "server silent" about a server that's meant to be gone.
MON=https://monitoring.googleapis.com/v3
mon() { # method, path under $MON
  curl -sS -f -m 30 -X "$1" -H "Authorization: Bearer $MON_TOKEN" -H "X-Goog-User-Project: $PROJECT" "$MON/$2"
}
ALERTS=() ALERTS_NOTE=
if [ -n "$PROJECT" ] && [ "$PROJ" = no ]; then
  if ! others=$(gcloud compute instances list --project "$PROJECT" --format='value(name)' 2>/dev/null); then
    ALERTS_NOTE="couldn't check project $PROJECT for alerts"
  elif others=$(grep -vx "$NAME" <<<"$others" | paste -sd, -) && [ -n "$others" ]; then
    ALERTS_NOTE="keeping the email alerts: $others is still in project $PROJECT"
  else
    MON_TOKEN=$(gcloud auth print-access-token 2>/dev/null || true)
    # Policies first: a check or channel can't go while a policy uses it.
    for q in 'alertPolicies|^OpenMessage (alerts|server silent)$' 'uptimeCheckConfigs|^OpenMessage server$' 'notificationChannels|^OpenMessage alerts [(]'; do
      if found=$(mon GET "projects/$PROJECT/${q%%|*}?pageSize=100" 2>/dev/null | jq -r --arg k "${q%%|*}" --arg re "${q#*|}" \
          '.[$k][]? | select(.displayName // "" | test($re)) | .name'); then
        while read -r a; do [ -z "$a" ] || ALERTS+=("$a"); done <<<"$found"
      else
        ALERTS_NOTE="couldn't check all of project $PROJECT's alerts"
      fi
    done
  fi
fi

CF=no
if [ -n "$WORKER$TUNNEL" ]; then
  [ -d "$WDIR/node_modules" ] || { echo "Run npm ci in cloud/worker first." >&2; exit 1; }
  who=$(W whoami --json 2>/dev/null) || { echo "Wrangler isn't signed in: cd cloud/worker && npx wrangler login (as the user)." >&2; exit 1; }
  CF_ACCT=$(node -e 'const d=JSON.parse(process.argv[1]);console.log(d.accounts.map(a=>a.name).join(", ")+" ("+d.email+")")' "$who")
  CF=yes
  vpcs=$(W vpc service list 2>/dev/null || true)
  tunnels=$(W tunnel list 2>/dev/null || true)
  [ -z "$VPC_ID" ] || grep -q "$VPC_ID" <<<"$vpcs" || VPC_ID=
  [ -z "$PAIR_ID" ] || grep -q "$PAIR_ID" <<<"$vpcs" || PAIR_ID=
  TUNNEL_ID=
  if [ -n "$VPC_ID" ]; then
    TUNNEL_ID=$(W vpc service get "$VPC_ID" 2>/dev/null | grep -oE "Tunnel ID: $UUID" | grep -oE "$UUID" || true)
  fi
  if [ -n "$TUNNEL" ]; then
    TUNNEL_ID=$(grep -E "│ *$UUID *│ *$TUNNEL *│" <<<"$tunnels" | grep -oE "$UUID" | head -1 || true)
  fi
  TUNNEL_NAME= TUNNEL_SHARED=
  if [ -n "$TUNNEL_ID" ]; then
    TUNNEL_NAME=$(grep -E "│ *$TUNNEL_ID *│" <<<"$tunnels" | awk -F'│' '{gsub(/ /,"",$3); print $3}' | head -1 || true)
    # Already deleted: nothing left to remove, and the rest still can be.
    [ -n "$TUNNEL_NAME" ] || [ -z "$tunnels" ] || TUNNEL_ID=
    # The list shows a tunnel id's first 8 characters. Other services on it keep it alive.
    TUNNEL_SHARED=$(grep -E "│ *${TUNNEL_ID:0:8}\.\.\. *│" <<<"$vpcs" | { [ -n "$VPC_ID" ] && grep -v "$VPC_ID" || cat; } | { [ -n "$PAIR_ID" ] && grep -v "$PAIR_ID" || cat; } \
      | awk -F'│' '{gsub(/ /,"",$3); print $3}' | paste -sd, - || true)
  fi
  WORKER_EXISTS=no
  [ -z "$WORKER" ] || { W deployments list --name "$WORKER" >/dev/null 2>&1 && WORKER_EXISTS=yes; }
  [ -z "$KV_ID" ] || W kv namespace list 2>/dev/null | grep -q "\"$KV_ID\"" || KV_ID=
fi

# Never delete what another Worker config here still uses (a test Worker can
# point at a live VPC service). Cloudflare can't say which Workers bind a
# service, so this only sees configs in cloud/worker.
KEEP=()
users_of() { # $1 = line pattern; prints the other configs that match, comma-separated
  local f hits=()
  for f in "$WDIR"/wrangler*.toml; do
    [ -f "$f" ] && [ "$f" != "$CFG" ] && [ "$f" != "$WDIR/wrangler.example.toml" ] || continue
    grep -qE "$1" "$f" && hits+=("$(basename "$f")")
  done
  [ ${#hits[@]} -eq 0 ] || (IFS=,; echo "${hits[*]}")
}
if [ -n "${WORKER:-}" ] && [ "${WORKER_EXISTS:-no}" = yes ] && u=$(users_of "^name = \"$WORKER\"") && [ -n "$u" ]; then
  KEEP+=("Worker $WORKER ($u deploys it too)"); WORKER_EXISTS=no
fi
if [ -n "$VPC_ID" ] && u=$(users_of "service_id = \"$VPC_ID\"") && [ -n "$u" ]; then
  KEEP+=("VPC service $VPC_ID ($u uses it too)"); VPC_ID=
  [ -z "${TUNNEL_ID:-}" ] || TUNNEL_SHARED=${TUNNEL_SHARED:-"the VPC service kept above"}
fi
if [ -n "$KV_ID" ] && u=$(users_of "^id = \"$KV_ID\"") && [ -n "$u" ]; then
  KEEP+=("KV namespace $KV_ID ($u uses it too)"); KV_ID=
fi

# --- plan ------------------------------------------------------------------
echo
echo "This will delete:"
n=0
item() { echo "  - $*"; n=$((n + 1)); }
[ "$VM" = no ] || item "VM $NAME ($ZONE, project $PROJECT) and its disk"
[ ${#ALERTS[@]} -eq 0 ] || item "its email alerts in project $PROJECT (${#ALERTS[@]} parts: policies, uptime check, email channels)"
[ -z "$ALERTS_NOTE" ] || echo "  ($ALERTS_NOTE)"
if [ "$PROJ" = yes ]; then
  item "Google Cloud project $PROJECT (recoverable for 30 days)"
  [ -z "$BUDGET" ] || item "its budget alert \"openmessage $PROJECT\""
fi
if [ "$CF" = yes ]; then
  [ "${WORKER_EXISTS:-no}" = no ] || item "Worker $WORKER ($URL)"
  [ -z "$VPC_ID" ] || item "VPC service $VPC_ID"
  [ -z "$PAIR_ID" ] || item "VPC service $PAIR_ID (Reconnect page)"
  [ -z "$KV_ID" ] || item "KV namespace $KV_ID"
  if [ -n "${TUNNEL_ID:-}" ]; then
    if [ -n "$TUNNEL_SHARED" ]; then
      echo "  (keeping tunnel $TUNNEL_NAME: VPC service(s) $TUNNEL_SHARED still use it)"
    else
      item "Cloudflare tunnel $TUNNEL_NAME ($TUNNEL_ID)"
    fi
  fi
  for k in ${KEEP[@]+"${KEEP[@]}"}; do echo "  (keeping $k)"; done
  echo "  Cloudflare account: $CF_ACCT"
fi
local_files=()
EXTRA_FILES=("$STATE_DIR/status-$USER_NAME.url" "$STATE_DIR/reconnect-$USER_NAME.url" "$STATE_DIR/handback-$USER_NAME.txt")
for f in "$CFG" "$DONE" "$PORT_FILE" "${EXTRA_FILES[@]}"; do [ -f "$f" ] && local_files+=("$f"); done
in_fleet=no
[ -s "$FLEET" ] && awk -F'\t' -v l="$USER_NAME" '$1 == l {f=1} END {exit !f}' "$FLEET" && in_fleet=yes
[ ${#local_files[@]} -eq 0 ] || item "local files: ${local_files[*]/#$HOME/~}"
[ "$in_fleet" = no ] || item "the $USER_NAME line in ${FLEET/#$HOME/~}"
[ -n "$PROJECT" ] || echo "  (no project known for $USER_NAME, so no VM: pass --project to include it)"
if [ $n -eq 0 ]; then echo "  nothing found for $USER_NAME."; exit 0; fi
[ "$DRY" = no ] || { echo "(--dry-run: nothing deleted)"; exit 0; }

if [ "$YES" = no ]; then
  read -rp "Type $USER_NAME to delete all of this: " answer
  [ "$answer" = "$USER_NAME" ] || { echo "Stopped; nothing deleted."; exit 1; }
fi

# --- delete ----------------------------------------------------------------
fail=0
run() { local what=$1; shift; if out=$("$@" 2>&1); then echo "  ✓ $what"; else echo "  ✗ $what:"; tail -3 <<<"$out" | sed 's/^/      /'; fail=1; fi; }
echo
if [ "$VM" = yes ]; then
  run "VM $NAME deleted" gcloud compute instances delete "$NAME" --zone "$ZONE" --project "$PROJECT" --quiet
  # Backups already taken expire on their 7-day schedule, or go with the project.
  [ "$PROJ" = yes ] || gcloud compute resource-policies delete om-nightly --region "${ZONE%-*}" --project "$PROJECT" --quiet >/dev/null 2>&1 || true
fi
for a in ${ALERTS[@]+"${ALERTS[@]}"}; do
  case "$a" in
    */alertPolicies/*) what="alert policy" ;;
    */uptimeCheckConfigs/*) what="uptime check" ;;
    *) what="alert email channel" ;;
  esac
  run "$what deleted" mon DELETE "$a"
done
if [ "$CF" = yes ]; then
  [ "$WORKER_EXISTS" = no ] || run "Worker $WORKER deleted" bash -c "yes | (cd '$WDIR' && npx --no-install wrangler delete --name '$WORKER' --force)"
  [ -z "$VPC_ID" ] || run "VPC service deleted" W vpc service delete "$VPC_ID"
  [ -z "$PAIR_ID" ] || run "Reconnect VPC service deleted" W vpc service delete "$PAIR_ID"
  [ -z "$KV_ID" ] || run "KV namespace deleted" W kv namespace delete --namespace-id "$KV_ID" -y
  if [ -n "${TUNNEL_ID:-}" ] && [ -z "$TUNNEL_SHARED" ]; then
    # The VM's connection takes a moment to drop after the VM is gone.
    for try in 1 2 3 4 5 6; do
      W tunnel delete "$TUNNEL_ID" -y >/dev/null 2>&1 && break
      [ $try -lt 6 ] && sleep 10
    done
    if W tunnel list 2>/dev/null | grep -q "$TUNNEL_ID"; then
      echo "  ✗ tunnel $TUNNEL_NAME still there: npx wrangler tunnel delete $TUNNEL_ID -y (from cloud/worker)"; fail=1
    else
      echo "  ✓ tunnel $TUNNEL_NAME deleted"
    fi
  fi
fi
if [ "$PROJ" = yes ]; then
  [ -z "$BUDGET" ] || run "budget alert deleted" gcloud billing budgets delete "$BUDGET" --quiet
  run "project $PROJECT deleted" gcloud projects delete "$PROJECT" --quiet
fi
if [ $fail -eq 0 ]; then
  rm -f "$CFG" "$DONE" "$PORT_FILE" "${EXTRA_FILES[@]}"
  if [ -s "$STATE_DIR/handed-back" ]; then
    tmp=$(mktemp); grep -vx "$USER_NAME" "$STATE_DIR/handed-back" > "$tmp" || true; mv "$tmp" "$STATE_DIR/handed-back"
  fi
  if [ "$in_fleet" = yes ]; then
    tmp=$(mktemp); awk -F'\t' -v l="$USER_NAME" '$1 != l' "$FLEET" > "$tmp" && mv "$tmp" "$FLEET"
  fi
  [ ${#local_files[@]} -eq 0 ] && [ "$in_fleet" = no ] || echo "  ✓ local records removed"
else
  echo "  (local records kept so you can re-run after fixing the ✗ above)"
fi

echo
echo "By hand:"
case "$ALERTS_NOTE" in keeping*) echo "  - Google Cloud > Monitoring > Uptime checks (project $PROJECT): if \"OpenMessage server\" watches $USER_NAME's connector, delete it and the \"OpenMessage server silent\" policy, or it will email that the server is down" ;; esac
case "$ALERTS_NOTE" in couldn*) echo "  - Google Cloud > Monitoring > Alerting (project $PROJECT): delete anything named OpenMessage" ;; esac
echo "  - $USER_NAME removes the connector: claude.ai > Settings > Connectors > ... > Remove"
echo "  - $USER_NAME removes the paired device: Google Messages > Device pairing"
if [ "$AUTH" = access ]; then
  echo "  - Cloudflare Zero Trust > Access controls > Applications: delete the $WORKER app"
fi
if [ "$AUTH" = google ] && [ "$PROJ" = no ] && [ -n "$PROJECT" ]; then
  echo "  - Google Cloud > APIs & Services > Credentials (project $PROJECT): delete the connector's OAuth client"
fi
exit $fail
