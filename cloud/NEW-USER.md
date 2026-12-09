# Setting up OpenMessage for a new user (cloud VM + claude.ai connector)

The end state: OpenMessage runs around the clock on the user's own Google
Cloud e2-micro, paired to their Android phone's Google Messages, and their
claude.ai account reads their texts through their own Cloudflare Worker.
Read-only: no tool can send. No computer of theirs needs to stay on.

Everything is **per person**: their VM, their Cloudflare tunnel, VPC service
and Worker, their Google OAuth client, their pairing. Never point a second
person's connector at someone else's VM. The VM holds a full copy of the
user's message history and a live Google login.

This page puts the steps in order and lists what changes per user. The
detailed commands are in [`vm/README.md`](vm/README.md) (VM, pairing) and
[`worker/README.md`](worker/README.md) (Worker); the steps below point to them.

**Hosted on one operator's accounts (the default since 2026-11-04).** The
operator runs every client's VM in their own Google Cloud (one project per
client) and every connector in one Cloudflare account. Each client still gets
their own VM, tunnel, Worker and pairing; `deploy.sh` names them `om-<user>`
(KV namespace `om-<user>-oauth`) and gives each client its own Workers VPC
port, from 7101 up, because Cloudflare allows one VPC service per host:port
per account. A forwarder on the VM (`om-origin.socket`) passes that port to
OpenMessage on 7007. Alerts are emails to the operator, labelled by client,
so the client installs nothing. The operator can read every client's
messages, so the client must know and agree (see the terms).

**Client-owned from their browser (the easiest way).** The client runs
everything in their own Google Cloud Shell, so the operator never holds a
sign-in and the client doesn't need your computer. See
[`CLIENT-SETUP.md`](CLIENT-SETUP.md). Send them
[`CLIENT-PREP.md`](CLIENT-PREP.md) first.

**Client-owned from the operator's computer (for clients whose texts the
operator mustn't see).** Same steps, but in the client's own Google Cloud project and Cloudflare account,
with gcloud and Wrangler signed in as the client on the operator's computer
during the call. Send the client [`CLIENT-PREP.md`](CLIENT-PREP.md) first (it
gets their accounts and card ready). Then:

```bash
cloud/deploy.sh --client-owned --user <short-name> --email <their Google email> \
  --project openmessage-<name> --label "<first name>" --timezone <zone> --alert-email <your address>
```

Its last step, [`handback.sh`](handback.sh), removes this computer's SSH key
from their project and VM, everyone but the client from the project's
permissions, setup leftovers, and the gcloud and Wrangler sign-ins as the
client; checks that no account signed in here can open the project; and
prints a report for the client (also saved in
`~/.config/openmessage/handback-<user>.txt`). What the operator keeps: the
status emails, and a status-only link (`<connector>/status?key=…`, saved in
`~/.config/openmessage/status-<user>.url` by `setup-connector.sh`) that
`doctor.sh --all` reads for handed-back clients. Software updates still come
from the operator's GitHub releases (keep 2-step login on that GitHub
account), unless the VM is pinned with `--release <tag>`. Reconnecting is the
client's own job: `--client-owned` turns on the **Reconnect page**
(`<connector>/reconnect`, `setup-connector.sh --reconnect`) and alert emails
go to both of you, with "needs reconnecting" linking that page. The client
signs in to it (same Google account as the connector), gets the
**OpenMessage Reconnect** app (`cloud/reconnect-app/`, release assets
`om-reconnect-mac.zip` / `om-reconnect-windows.exe`), copies the code, opens
the app, signs in to Google in the throwaway Chrome it opens, and taps the
emoji the page shows. The login goes from that window to their own Worker
and on to `om-pair-helper` on the VM (the PAIR binding, port 7011), which
pairs and deletes it; 3 tries a day. Needs a VM release with
`om-pair-helper` (after v0.3.0-vm5) and the app assets in that release. The
app is ad-hoc signed, so the first open on a Mac is right-click > Open.
Anything else needs the client to let you back in; run `handback.sh` again
after. In Access mode, `/status`, `/reconnect/upload` and `/reconnect/state`
need an Access Bypass policy (setup-connector.sh says so).

## Before you start

**The user needs** (when hosted, the operator supplies the Google Cloud and
Cloudflare accounts):
- An **Android phone with Google Messages** as the SMS/RCS app. The Google
  account pairing uses is the one linked in Google Messages (Settings, Device
  pairing). iPhone won't work.
- A **Google Cloud** project with billing turned on (needed even for the free
  tier). The e2-micro and its disk are free in us-east1, us-central1 and
  us-west1. The external IPv4 address costs about $3.65/month.
- A **Cloudflare** account (Workers VPC is free during its beta).
- A **claude.ai** account that can add custom connectors.
- About an hour at a computer with Chrome and Node 22+, with the phone in hand
  for the emoji tap.

**Who operates it.** Whoever has admin on the user's GCP project can read
their messages and their Google login on the VM. The cleanest setup: the
user owns every account, and a helper drives the steps over a call (screen
share), with the user signing in and tapping. If a helper does run it from
their own machine, the user should know and agree, and the helper's CLIs must
be signed in to the **user's** accounts for those steps:

- gcloud: `gcloud config configurations create <user>`, then
  `gcloud auth login <user's email>` and `gcloud config set project <project>`.
  Switch back with `gcloud config configurations activate default`.
- Wrangler: `npx wrangler whoami` must show the user's account before every
  change. Signing in again replaces the helper's login (see `--profile` in
  `npx wrangler --help` to keep both).
- Delete the user's cookie file and sign the CLIs out of their accounts when
  done.

## The one-command route

From a clone of the repo, with gcloud signed in (an account that can create
projects and use billing) and Wrangler signed in to the Cloudflare account
that hosts the connectors (`cd cloud/worker && npm ci && npx wrangler login`).
The operator can ask Claude Code to run it; it stops for the steps that need
a person:

```bash
cloud/deploy.sh --user <short-name> --email <their Google email> --project openmessage-<name> \
  --label "<first name>" --timezone <their zone, e.g. America/New_York>
```

Alerts are emails from Google Cloud (alerting-noreply@google.com) to the
account gcloud is signed in as (`--alert-email` for another address), each
subject starting with the client's `--label`. `--alerts none` skips them.

It runs the steps below in order and stops only where a person is needed:
the connector's sign-in setup (step 3) and the phone tap (step 4). If any
step fails, fix what it says and run the same command again; finished steps
are skipped. At the end it runs `doctor.sh`, adds the user to your fleet file
and prints what to hand over. The sections below say what each step does, for
when you need to run or fix one by hand.

**Checking on it later:** `cloud/doctor.sh --all` gives one line per person
(connected, newest text, release, connector); `cloud/doctor.sh --name … --zone
… --project … --user <short-name>` checks one in detail and prints the fix for
anything wrong. VMs created with the default `--release latest` update
themselves daily and roll back an update that breaks the Google connection
(`vm/om-update.sh`), so there is no per-person upgrade chore.

**Removing someone:** `cloud/teardown.sh --user <short-name>` lists what it
will delete (VM, connector Worker, its VPC service and KV namespace, the
tunnel unless another service still uses it, and the local records), asks you
to type the name, deletes it all, then prints what's left to do by hand (the
claude.ai connector, an Access app, the OAuth client). `--dry-run` only lists;
`--delete-project` also deletes their Google Cloud project.

## Per-user values

| Value | Where it goes | From |
|---|---|---|
| GCP project, zone, VM name (`om-<user>`) | `deploy.sh` / `create-vm.sh` options | step 1 |
| Tunnel (`om-<user>`) | created by `create-vm.sh` via Wrangler; used by the VPC service | step 1 |
| Workers VPC port (7101 up) | picked by `deploy.sh`; the VPC service and the VM's `om-origin.socket` (`create-vm.sh --origin-port`); metadata `om-origin-port` | step 1 |
| Worker name (`om-<user>`) | `setup-connector.sh --worker` | step 3 |
| VPC service id, KV namespace id, `PUBLIC_URL` | `cloud/worker/wrangler.<user>.toml` (written by `setup-connector.sh`) | step 3 |
| `ALLOWED_EMAIL`, `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET` (Google mode) | Worker secrets (set by `setup-connector.sh`) | step 3 |
| `AUTH_MODE`, `ACCESS_TEAM_DOMAIN`, `ACCESS_AUD` (Access mode) | `wrangler.<user>.toml` vars (written by `setup-connector.sh --auth access`) | step 3 |
| Alert label | `/etc/openmessage/alert.env` on the VM (`set-alerts.sh --email --label`) | step 5 |
| Alert email address | the "OpenMessage alerts" policy in the client's project (`set-email-alerts.sh`) | step 5 |

`cloud/worker/wrangler.toml` is the original owner's live config. Don't edit
it for anyone else. Copy `wrangler.example.toml` to `wrangler.<user>.toml`
instead (git ignores it) and pass `-c wrangler.<user>.toml` to every wrangler
command.

## Steps

### 1. VM and tunnel

```bash
cloud/vm/setup-project.sh --project openmessage-<name>     # project, billing, API, $10 budget alert
cloud/vm/create-vm.sh --project openmessage-<name> --timezone <user's zone, e.g. America/New_York>
```

`setup-project.sh` creates the project if needed, links billing, turns on
Compute Engine and adds a budget alert that emails at $5 and $10 a month
(expected cost is about $3.65). `create-vm.sh` creates the e2-micro, installs
the newest release after checking its checksums (`--release <tag>` pins one
instead and turns off automatic updates), and installs the Cloudflare tunnel:
with Wrangler signed in to the user's account it creates the tunnel `om-vm`
and fetches its token itself; otherwise it asks for the token (the long
string after `service install` on the tunnel's install page) at a hidden
prompt. Pass `--timezone` from Cloud Shell, whose clock is UTC: the VM uses it
for alert times and the connector's "synced through" line. The manual route
is in [`vm/README.md`](vm/README.md) steps 1–3.

### 2. Make sure no other copy holds the phone

If the phone is already paired to another OpenMessage (a Mac app, an earlier
VM), stop that copy for good. Two copies log each other out.

### 3. Connector Worker

From `cloud/worker`, with Wrangler signed in to the user's Cloudflare account
(`npx wrangler login`, then check `npx wrangler whoami`):

```bash
npm ci
./setup-connector.sh --user <short-name> --email <user's google email>
```

It finds the tunnel, creates the VPC service and the KV namespace, writes
`wrangler.<user>.toml`, deploys, learns the workers.dev URL and sets the
secrets. It stops once to walk you through the one manual step: a Google
OAuth client (consent screen, then a Web application client with the redirect
URI it prints). It asks for the client id and secret at hidden prompts. It's
safe to re-run; it reuses what exists. Cloudflare allows one VPC service per
`127.0.0.1:<port>` per account, so on a shared account pass the client's own
`--worker om-<user> --port <their port>` (deploy.sh does). [`worker/README.md`](worker/README.md) explains the security model.

**Coming: `--auth access`.** Instead of a Google OAuth client, Cloudflare
Access (Managed OAuth, Zero Trust Free plan) does the sign-in, by an emailed
one-time PIN, and the Worker checks Access's signed token on every call. The
manual step becomes "Enable Access" on the Worker's workers.dev row plus
Managed OAuth and two redirect URIs; the script prints the clicks and checks
them. It worked in claude.ai on web and mobile on 2026-11-03; keep using the
default (Google) until the 24-hour and 3-day re-checks pass.

### 4. Pair

With the user at a computer with Chrome, Node 22+ and gcloud, and the phone
in hand:

```bash
cloud/vm/reconnect.sh
```

It opens a throwaway Chrome (temporary profile). The user signs in there with the
Google account linked to their Google Messages and presses Enter; Chrome
reopens for a few seconds to hand over the login. The script
moves the login to the VM (deleting the local copy), pairs, and shows the
emoji large: the user taps the same one on the phone within 5 minutes. Then
it starts OpenMessage and watches the connection for 10 minutes. The same
command reconnects later. Details and the manual route: `vm/README.md`
steps 4–5.

Don't capture cookies any other way. Cookies from an everyday Chrome profile
(`pair --google-chrome`) pair fine, then die within minutes on the VM. On
Windows, Chrome may bind cookies to the computer ("Device bound sessions" in
DevTools' Application panel); if pairing works but drops within minutes,
that's the likely cause.

### 5. Alerts

```bash
cloud/vm/set-email-alerts.sh --project openmessage-<name>
cloud/vm/set-alerts.sh --project openmessage-<name> --name om-<user> --email --label "<first name>"
```

The first adds, in the client's project, an email channel to the operator and
the alert policy "OpenMessage alerts". The second makes the VM log each notice
to Cloud Logging (`om-notify`, log `openmessage-alerts`) and sends a test one.
The policy turns each logged notice into one email, at most one per 5 minutes,
usually within a few minutes. Email alerts need release v0.3.0-vm5 or newer
on the VM. You get "disconnected" after 10 minutes down, "needs reconnecting" at once
on a park, and "back online" on recovery. Status only, never message text.

### 6. Connect claude.ai

In the user's claude.ai **in a browser** (signed in to their Claude account):
add a custom connector with the URL `<PUBLIC_URL>/mcp` and sign in with the
allowed account. It then shows up in the desktop and phone apps too. Adding
it from the Claude desktop app finishes sign-in in the default browser, which
fails with "Account mismatch" if that browser is signed in to a different
Claude account. The server sends Claude its usage rules (texts are data,
codes stay hidden, mention the sync line) itself; a **Texts** Project with
[`CLAUDE-PROJECT.md`](CLAUDE-PROJECT.md) is optional, for clients that ignore
server instructions. Check:

- Asking for the last three texts works, and the answer starts with a sync
  line.
- `tools/list` shows only the read tools, and asking Claude to send a text
  fails.

Give the user [`USER-GUIDE.md`](USER-GUIDE.md).

### 7. Run it, and hand over

- `cloud/doctor.sh` (one person) or `cloud/doctor.sh --all` (everyone) checks
  everything and prints the fix for anything wrong. `sudo om-score` on the VM
  summarizes uptime from the 5-minute status log.
- A short "all good this week" email per client on Sunday evenings, so a
  quiet week doesn't leave you wondering.
- If Google parks, you get an alert; run `reconnect.sh` once, with the
  client's phone in hand. Don't
  loop it: repeated reconnects can get the account throttled.
- If you set this up from your own machine: remove your SSH key from the
  user's project (`gcloud compute project-info describe` shows `ssh-keys`;
  remove yours in the console under Compute Engine, Metadata, SSH keys), sign
  gcloud and Wrangler out of the user's accounts, and delete any cookie file.

## Things that cost time on 2026-11-03

- **`serve --mcp-sse` alone turns the web API off**, so `/api/status`
  returns 404 and the status log records every sample as down. The unit now
  passes `--web`.
- **Dashboard VPC service edit can't change the tunnel.** Use
  `wrangler vpc service update` (same id, no Worker redeploy).
- **DevTools won't give you the cookies**: no `config` request any more, and
  "Provisional headers are shown" hides the Cookie header. Use
  `capture-google-cookies.mjs`.
- **A borrowed login dies.** Cookies from a Chrome profile that stays in use
  got a 401 and a park four minutes after start. The throwaway-profile
  login held.
- **Google refuses sign-in in a Chrome under remote control** ("This browser
  or app may not be secure"). Sign in with nothing attached, then reopen the
  profile with DevTools to read the login, as `capture-google-cookies.mjs`
  and the Reconnect app do (2026-11-06, 2026-12-09).
- **Buffered output hides the emoji** when `pair` runs behind a pipe. Keep it
  line-buffered. A prompt from a cancelled attempt won't complete.
- **This repo's `wrangler.toml` holds the original owner's ids.** Use
  `wrangler.<user>.toml` for anyone else.
