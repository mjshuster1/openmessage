# Handoff: other-computer and several-picture fixes, released as v0.3.0-vm17 (2026-12-27)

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

1. **Other-computer test: done 12/28, no takeover happened.** With Messages
   for web open on Matt's computer, vm17 stayed active and got a new text live
   at 12:40 PM ET, as did the browser. So the warning and take-back have still
   only run in tests. No reason found to hold vm17 back from clients.
   GitHub publishing: the Linux drill passed 12/28 (run 52299278417). The
   publish step worked with vm18 (12/29). Bump `actions/checkout` when
   convenient: v4.2.2 warns about Node 20.
2. **Client setups: fixed, simulated only** (`cloud/tests/setup_test.sh`, 151).
   Watch the next real `deploy.sh` and `teardown.sh`. The email wording
   (`om-alert.sh`, `om-update.sh`, `om-pair-helper.py`) reaches existing
   servers with the next `-vmN` release.
   **Sent texts showing twice: fixed on `main` 12/29, in v0.3.0-vm18** (published
   12/29 through GitHub; on Matt's server since 4:34 PM ET,
   where it removed 9 old doubles; a new send is still to be seen). The phone reports a sent text with no tmp ID, so its placeholder
   stayed. Now paired by text and time, and old doubles are removed at start
   (`internal/db/sent_placeholder.go`).
   **Web page called yesterday's texts "Today": fixed 12/29, in
   v0.3.0-vm18**.
3. **Smaller**: the viz monthly chart repeats the yearly total every month
   (`buildMonthlyChartData`) and can leave out photos (`distributePhotos`);
   WhatsApp text imports misread some dates; re-served history can appear twice
   after a phone switch; removed reactions never clear.
4. **Docs and automation**: `.github/workflows/gmessages-fork-drift.yml`
   records an old fork pin. It is disabled on this fork (see `cloud/vm/README.md`).
   Workflow changes need Matt's yes first.
5. **v2 store only** (not in use on the server; fix before any cutover): a full
   disk quarantines frames (`internal/ingest/quarantine.go`), and one group
   member without a number quarantines the whole group snapshot
   (`internal/ingest/worker.go`, `refreshConversation`). The v2 decoder
   keeps only the first of several attachments (`internal/ingest/googledecoder.go`).

## Decisions

- Matt chose the take-back wait of 5 minutes, growing to an hour, and approved
  the release (2026-12-27).
- Unused upstream code, website images and `fastlane/` stay: deleting them makes
  upstream updates harder to pull in.

## What failed

- Cloud sessions can't publish GitHub releases (403). Change
  `cloud/vm/RELEASE` and have Matt approve on GitHub. By hand, from the Mac mini:
  connect to its `openmessage` folder, show Matt the commit, fast-forward to it
  on his yes, then run the release script.
- Building the Reconnect app off a Mac gives an unsigned, Apple-silicon-only
  app, so `release-vm.sh` copies the last one until its source changes.
- GitHub's Macs: two runs waited 15 minutes for one and gave up (12/27).
- `TestRunSignalCLIHoldsAReceiveStoringAnAttachmentUntilTheStallWindow` fails in
  cloud containers with and without these changes. Signal isn't used.
- `TestChromeDevToolsPath` failed once on temp-folder cleanup, then passed.

## How to check it works

```bash
go vet ./... && go test ./...
bash cloud/tests/setup_test.sh                 # 151 passed
python3 -m unittest discover -s cloud/vm/tests
gh api repos/mjshuster1/openmessage/releases/latest --jq .tag_name
```

Release: put `v0.3.0-vmN` in `cloud/vm/RELEASE` on `main`; Matt approves on GitHub. Live check: the Texts
connector's `get_status`. Its version shows in the MCP `initialize` reply and on
the Reconnect page.

## Kickstart prompt

```text
First, check that ~/.claude/CLAUDE.md contains 'Session names'. If it doesn't, Matt's rules aren't installed in this environment: tell Matt in one line before any other work.

Continue the OpenMessage work in mjshuster1/openmessage from handoffs/2026-12-27-other-computer.md. First, check that texts are syncing. Then tell me what's worth doing from "Left".
```
