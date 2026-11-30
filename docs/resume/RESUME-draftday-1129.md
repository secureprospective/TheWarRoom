# RESUME — Draft day live UI hot patching (Sun 2026-11-29, Tom head brain)

Updated 20:10 CT by Tom (Beelink), third compact-safe. Christopher is drafting live in "Rehearsal Test"
(native.rehtest-default, Franchise 32). Original handoff: `~/fleet/briefs/HANDOFF-tom-draftday-1129.md`.

## 1. What we are doing
Live draft-room fixes on the Lab (CT 260, https://twr-lab-260.secureprospective.com): branch, test,
render-check, **ask Christopher's go**, hot patch, CHANGE-LOG. Worktree now
`~/work/TheWarRoom/.worktrees/draftboard-stats-1129`, branch **`session/draftboard-stats-1129`** (stacked on
draftroom-header-1129 → draftroom-board-1129). Every new patch stacks on this branch.

## 2. Done looks like
1. Each request → branch + test → patch → verified → CHANGE-LOG. **Met through v128** (Christopher confirmed live picks,
   strip, reveal, autodraft on/off on screen).
2. Practice drafts finish; O-Line close (handoff §4 step 5). **Not met** — Christopher: "draft is in good shape"; not finished.
3. Laptop install/undo/reinstall on his go (handoff §7). **Not started.**
4. End of day: PRs to main (his sign-off), tracker cards. **Not met.**

## 4. Gates / status
| Item | State |
|---|---|
| Lab | **v128 = 8b56f93f3, healthy 20:01 CT** |
| Branch | pushed, even with origin at 3f9313c70 (+ this doc) |
| prepush timeout | raised 10m → 20m (serverhttp takes 12.6 min on loaded Beelink) |
| Autorelease hold | still ON until Christopher says drafts done |

## 5. Live on the Lab (v118 → v128)
- v118 depth chart + 2025 stats columns (Neon); nflverse reference refresh in twr-server (start + 6 h).
- v119 picks through /v1/native/workflow judged by league pin (were all refused "reread the pinned football").
- v120 draft room rereads on league topic (draftLive.ts) without blanking; draft.read caches per-player stat/depth lines (draft_board_cache.go).
- v121 drafted players darkened in My queue ("Drafted 1.03 · Franchise 32"), ✕ still works.
- v122 startup board + autopicker use rookiedraft admission (no incoming 2026 rookies; owners were refused, autopick skipped 8/turn).
- v123 **browser never heard live updates**: transport passed server frame {protocol,serverEpoch,league,topics}
  to parseChanges which needs {authGeneration,seq,state} → every hint dropped. Fixed in nativeApi.fromServerFrame +
  hostedReads.consume (empty generation = current sign-in). Test: hostedReads.test.ts "hears the hosted server's own
  invalidation frame". **Confirmed on his screen.**
- v124 top strip: on the clock, next 8 picks (his amber), picks until him; amber pulse + tab title on his turn.
- v125 picks reveal one by one 0.7 s with glow + announcer line; queue "Not in this draft" for off-board ids.
- v126 owner **autodraft** switch: new ledger command `draft.autodraft` (internal/commissioner/draft_autodraft.go),
  DueAutoPick/AutomaticDraftTurn honour it; worker takes owner's queue first (history.SetDraftQueues, wired in
  cmd/twr-server via leagueFiles.draftQueue) for autodraft AND expired-clock picks; draft.read `autodraft` list;
  AUTO tag on strip; switch in My queue header. Test store/history/draft_autodraft_test.go.
- v127 autodraft judged by league football pin (serverhttp workflowFootball); queue errors shown at top;
  refused workflows log the command name.
- v128 autodraft exempt from league-version check (view_revision.go); button optimistic. Confirmed on/off by him.

## 6. In-flight
- Nothing running. Scratch `~/scratch/v124-1129` (render harness render.test.ts + screenshots; KEEP.md) and
  `~/scratch/stream-1129` (watch.py/read.py; KEEP.md). Render check = copy render.test.ts into src/app/v3 as
  zz-render.scratch.test.ts, run vitest, delete; screenshot with chromium on Claude-OS (headless Brave hangs here).

## 7. Known issues
- Board loads 0.3–3.5 s (first after restart slowest).
- Player card / War Room "Not available": value.read 409 "player records and fitted parameters are not available on
  this host" — Lab holds no engine model data. The 400 is `tradelens.read` (War Room trade/pool), not in the hosted
  workflow catalogue AND needs fitted params. Fix = load model data on Lab + catalogue tradelens.read (not started).
- Due worker logs "record due lineups: read kickoff roster: roster history before the starting observation" every 10 s
  for both rehearsal leagues (again since ~01:19 UTC). Not investigated.
- Due worker logged "record due lineups: roster history before the starting observation" every 10 s until 21:24 UTC; not since.

## 8. Refuted — do not retest
- "Draft stalled at 4.31": false, it was on Christopher at 5.03; his screen was stale (v123 bug).
- "Server not announcing autopicks": false. Stream as commissioner showed `league` topics per pick (17:06:42–44).
- "Reply cache serves stale draft.read": keyed on league head; fine.
- Brave CDP on :9222 refuses /json (404) — cannot inspect his tab that way.
- Agent tokens cannot send commish.seat.* (not in workflow catalogue); use commissioner session:
  `cd ~/scratch/commish-1123 && TWR_LAB_KIT=$PWD python3 -I labcommish.py change preview|execute <file>` (new subcommand;
  needs `expected` = league version from a preview blocker). Role changes need `"visibility":"private"`.

- Card 400s are news reads: false. player.news.read / usage / agearc all answer for the commissioner session; the
  log (v127) named tradelens.read.

## 9. Decisions (today)
- Option C pick bar; centred scouting card; chips from league settings; one aligned table.
- Warn + get go before each Lab patch. Render-check UI before shipping.
- Franchise 1 freed: Christopher granted Commissioner (private), lab commissioner removed from F01 seat
  (lab acct 13d4c223 still holds Commissioner role). Files `~/fleet/runs/unseat-f01-1129/`.
- Christopher wants strong live feedback: approved direction = mock `docs/ui/mocks/draft-live-feedback-1129.html`
  (top strip with next 8 picks, YOUR PICK amber pulse + tab title, picks reveal one by one ~0.7 s with board row
  "DRAFTED" fold-out and pick-row glow, announcer line, LIVE dot). Built: strip, reveal, glow, announcer (no board-row
  fold-out, no LIVE dot). Pace 0.7 s accepted ("looks good"); chime not asked again.
- Autodraft (Tom's defaults, he did not object): queue empty → best available by league ranking; AUTO visible to league.

## 10. Ledger
All committed and pushed on session/draftboard-stats-1129 at 3f9313c70 plus this doc. CHANGE-LOG complete through v128.
Untracked: docs/ui/mocks/draft-live-feedback-1129.html (mock; commit with the PR).

## 11. Next actions
Christopher (20:10): "draft is in good shape — we have more to do with the laptop and other things; get those started".
1. Season laptop practice install (handoff `~/fleet/briefs/HANDOFF-tom-draftday-1129.md` §7): PR #559 installer.
   Ask which build (recommend current Lab v128 bundle `~/fleet/runs/labrel-v128-hotpatch-11291955/release-v128/*.tar.gz`,
   compute sha256), hand him the exact install command, run ONLY on his go; read-only checks; uninstall on go;
   reinstall on go; CHANGE-LOG each. R2 backups need his bucket/token/age recipient (stays write-paused till then).
2. Handoff §9 follow-ups → tracker cards on Hermes (:8790): sign-in pause message, seat-link restart, team names
   (check Tuesday's league names before Tue Dec 1), core.bare, draft UI list, splitter keyboard, autopick kit
   (no commissioner seat), tradelens/model data on Lab, due-lineup error spam, hosted-route test for owner changes.
3. PRs to main (his sign-off each): today's stacked branches draftroom-board → draftroom-header → draftboard-stats
   (one PR or squash chain), plus merge queue §9.9. Release hold stays until he says drafts are done.
4. O-Line close (handoff §4 step 5) when the practice draft finishes.

## 12. Needs Christopher
Go per patch; merges to main; laptop commands; "drafts are done".

## 13. Honest status
Draft room live updates, strip, reveal and autodraft all seen working by Christopher on the Lab. Not proven: an
autodraft pick made from his queue while browser closed (test-proven only). Laptop, PRs, cards not started.
