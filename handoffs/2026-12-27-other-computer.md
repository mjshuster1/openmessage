# Handoff: other-computer and several-picture fixes, not yet released (2026-12-27)

Rules: `~/.claude/CLAUDE.md` and its pages. This file adds only what is
specific to this work.

## Goal

Matt asked for the smaller gaps left by the 2026-12-26 audit to be fixed, and
to be shown them before a release.

## Done

- Matt's server runs `v0.3.0-vm16` (seen in the Texts connector's handshake,
  2026-12-27) and was connected, with its last catch-up complete.
- Google Messages opened on another computer: reported, taken back, caught up
  (`internal/app/google_elsewhere.go`; runbook, "Google Messages open on
  another computer").
- Several pictures in one message: all kept (`extra_media`), counted by the
  read tools, shown in the web UI. Several text parts: joined
  (`ExtractMessageBody`), where only the first was kept before. Texts already
  stored are not refetched.

## Left

1. **Release `v0.3.0-vm17`: waiting on Matt's yes**, with the take-back delays
   (5 minutes, growing to an hour) as his call. Afterwards, check it live: open
   Messages for web on another computer, see the warning, then the take-back.
2. **Client setups** (not started): rerunning a half-failed `cloud/deploy.sh`
   never installs the tunnel; `teardown.sh` leaves the alert policies and
   uptime check; client-owned setups get operator wording in alert emails.
3. **Smaller**: the viz monthly chart repeats the yearly total every month
   (`buildMonthlyChartData`) and can leave out photos (`distributePhotos`);
   WhatsApp text imports misread some dates; re-served history can appear twice
   after a phone switch; removed reactions never clear.
4. **Docs and automation**: `.github/workflows/gmessages-fork-drift.yml`
   records an old fork pin. Actions have never run on this fork, so it is inert.
   Workflow changes need Matt's yes first.
5. **v2 store only** (not in use on the server; fix before any cutover): a full
   disk quarantines frames (`internal/ingest/quarantine.go`), and one group
   member without a number quarantines the whole group snapshot
   (`internal/ingest/worker.go`, `refreshConversation`). The v2 decoder
   keeps only the first of several attachments (`internal/ingest/googledecoder.go`).

## Decisions

- Unused upstream code, website images and `fastlane/` stay: deleting them makes
  upstream updates harder to pull in.

## What failed

- Cloud sessions can't publish GitHub releases (403). Publish from the Mac mini:
  connect to its `openmessage` folder, show Matt the commit, fast-forward to it
  on his yes, then run the release script.
- Building the Reconnect app off a Mac gives an unsigned, Apple-silicon-only
  app. Build it on the Mac.
- `TestRunSignalCLIHoldsAReceiveStoringAnAttachmentUntilTheStallWindow` fails in
  cloud containers with and without these changes. Signal isn't used.
- `TestChromeDevToolsPath` failed once on temp-folder cleanup, then passed.

## How to check it works

```bash
go vet ./... && go test ./...
bash cloud/tests/setup_test.sh                 # 113 passed
python3 -m unittest discover -s cloud/vm/tests
gh api repos/mjshuster1/openmessage/releases/latest --jq .tag_name
```

Release, on the Mac: `cloud/vm/release-vm.sh v0.3.0-vmN`. Live check: the Texts
connector's `get_status`. Its version shows in the MCP `initialize` reply and on
the Reconnect page.

## Kickstart prompt

```text
First, check that ~/.claude/CLAUDE.md contains 'Session names'. If it doesn't, Matt's rules aren't installed in this environment: tell Matt in one line before any other work.

Continue the OpenMessage work in mjshuster1/openmessage from handoffs/2026-12-27-other-computer.md. If I've said yes to the release, publish v0.3.0-vm17 from the Mac mini; otherwise show me what it changes and ask.
```
