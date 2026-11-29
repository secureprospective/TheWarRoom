# RESUME — Draft day live UI hot patching (Sun 2026-11-29, Tom head brain)

Written 13:55 CT by Tom (Beelink) during compact-safe. Christopher is about to draft players live
(Rehearsal Test, Franchise 32, on the clock at 1.03). Original handoff: `~/fleet/briefs/HANDOFF-tom-draftday-1129.md`
(sections 3–5, 7, 9 still hold: stream state, kit, hot-patch recipe, laptop install, follow-ups).

## 1. What we are doing
Taking Christopher's live draft-room requests, building each on a branch with tests, hot patching the Lab
(CT 260, https://twr-lab-260.secureprospective.com), verifying, logging. Repo worktree:
`~/work/TheWarRoom/.worktrees/draftroom-board-1129`, branch **`session/draftroom-header-1129`** (stacked on
`session/draftroom-board-1129`). Every new UI patch stacks on this branch (a patch from plain main would remove
today's changes from the Lab).

## 2. Done looks like
1. Each approved request → branch + test → hot patch → verified → CHANGE-LOG. **Met so far (v112–v117).**
2. Practice drafts finish; O-Line auction closed (handoff §4 step 5). **Not met** — Christopher drafting now.
3. Laptop practice install/undo/reinstall, each on his go (handoff §7). **Not started.**
4. End of day: PRs for main (his sign-off), CHANGE-LOG written, follow-ups to Hermes tracker. **Not met.**

## 3. Agents + harnesses
- Neon (Gemini 4 Neon High) via `~/fleet/bin/agy-run.sh <job> <brief> "<model>" <workdir>`; run dir
  `~/fleet/runs/<job>-1129/` (exit file = done, report.md = result).
- GPT weekly ~10% (emergencies only, resets Tue ~5 AM). Gemini pool used twice today by Neon.

## 4. Gates / status
| Item | State |
|---|---|
| Lab | **v117 = 8b765b13b**, healthy 13:49 CT |
| Branch session/draftroom-header-1129 | pushed, even with origin (CHANGE-LOG v112–v117 included) |
| Frontend tests (v3, draftroom, controls) | 116 pass at 8b765b13b |
| Go tests store/history, commissioner | pass |
| Autorelease hold | still ON (`~/fleet/runs/twr-lab-autorelease/hold`) until Christopher says drafts done |
| bare-fix guard | `~/fleet/runs/overnight-twr-holiday-1126/bare-fix.sh` (pid in bare-fix.pid) |

## 5. What is live on the Lab (v112 → v117)
- v112 collapse clock/board, My picks filter, position chips, resizable panels.
- v113 chips/search/sort in Player board header; Name sort works; chips light up (`active` not `selected`).
- v114 queue shows names/team/ranks; drag board→queue and reorder.
- v115 **Sort fix** (server ranked with season 0 → ranks empty; now uses draft's own season), chips from league
  `lineup.positions` setting, optimistic queue saves, **option C staged-pick bar** with Hold to draft.
- v116 **scouting card = centred popup** (`v3/DraftScoutCard.tsx`) with Player News / Stats / Projections tabs,
  Hold to draft, Stage; fixed card titled with player id; flat chips in draft room.
- v117 **player board is a real `<table>`** (`v3/DraftBoardTable.tsx`): Player group (#, Pos, Player, Team),
  Our engine group (Season, Dynasty, Scouting, Games from `draft.read` `values`), click-sort headers, default
  Dynasty desc, unscored last, narrow window scrolls sideways.
- Mocks: `docs/ui/mocks/draft-pick-confirm-1129.html` (C chosen), `docs/ui/mocks/draft-board-columns-1129.html`
  (approved layout), copies in `~/Downloads/`.

## 6. In-flight work
- **Neon: `neon-draftboard-stats`** started 13:45 CT. Brief `~/fleet/briefs/neon-draftboard-stats-1129.md`.
  Worktree `~/work/TheWarRoom/.worktrees/draftboard-stats-1129`, branch `session/draftboard-stats-1129`
  (stacked on 8b765b13b). Adds depth chart + 2025 season stats to draft.read and the table.
  - Alive: `kill -0 $(cat ~/fleet/runs/neon-draftboard-stats-1129/pid)`; done = `~/fleet/runs/neon-draftboard-stats-1129/exit`.
  - Output: `report.md`, `notes.md`, `out.log` in that run dir; commits on the branch.
  - Its diagnosis (notes.md 13:52): twr-server never runs the season-stats/depth ingestion (only the desktop
    sources console did); plans `cmd/twr-server/nfl_reference.go` wired into `startHostedBackground` + a
    `refresh-nfl-reference` CLI. **Check: no new per-league code, archive transport used, no data overwrite.**
  - On done: review diff (Argon unavailable before Tue → Tom reviews line by line + plant one mutant), run tests,
    render-check the table at 2340 and 1200 widths with a jsdom harness (pattern below), then ask Christopher's go
    before hot patching. Lab then needs the refresh step Neon names.
- Background watcher in this Claude session (task bz6eore7k) waits on Neon's exit file; may not survive compaction.

## 7. Known issues / current bugs
- Player card reads on the Lab log `value.read` 409 ("player records and fitted parameters are not available on
  this host") and 400 "this league action is not available here"; card shows "Not available" for those. Not yet
  investigated. Hypothesis (unproven): card calls desktop-only commands.
- If Season/Dynasty columns show dashes on the Lab: draft.read `values` empty → check `latestModelRun` on Lab
  reference.db (model_runs has 1 run, 2,277 model_scores — so expected to work).
- Hold to draft through the bar/card not yet observed making a real pick.

## 8. Hypotheses refuted — do not retest
- "Ranks missing because no model run on Lab": refuted — model_runs=1, model_scores=2277. Real cause was season 0.
- "Drag latency from duplicate code": refuted — it waited on each server save; now optimistic.
- "Player card CSS missing in popup": refuted — `playerCard.css` is imported by `shell/PlayerCard.tsx`; harness lacked it.
- Lab `twr` CLI (kit `bin/twr`) has no `draft.read` command; `twr-server help` needs -fixture. Use code + DB copy.
- Brave headless on the Beelink hangs; **render on Claude-OS**: `scp page.html claudeos:/tmp/h.html; ssh claudeos
  'timeout 25 chromium --headless=new --disable-gpu --hide-scrollbars --window-size=W,H --virtual-time-budget=3000
  --screenshot=/tmp/h.png file:///tmp/h.html'`. Page = jsdom vitest harness writing `host.innerHTML` +
  `v3.css` + `playerCard.css` inside `<body class="pal-war">` (delete the `zzharness.test.tsx` before commit).

## 9. Decisions (Christopher, today)
- Pick confirm = **option C** (staged bar + hold to draft), card = **centred popup** with drawer tabs.
- Position chips follow the league's settings, not a hard-coded list.
- Board columns order: Player → Depth → 2025 stats → Our engine. Columns must align (one table).
- **Warn and get his go before every Lab hot patch** (restart pauses sign-ins + wall ~3 min). After v114 broke the wall briefly.
- Render-check every UI change on screen before shipping ("double check so we don't waste turns").
- Step 2 (stats + depth) delegated to Neon High.

## 10. Ledger
All committed and pushed on `session/draftroom-header-1129` (head after this doc's commit). Nothing uncommitted.

## 11. Next actions
1. Support Christopher's live drafting: answer questions, take UI requests (branch, test, render-check, ask go, hot patch, CHANGE-LOG).
2. When Neon finishes: review + test + render-check `session/draftboard-stats-1129`, then ask go to hot patch.
3. Investigate player card 409/400 reads (§7).
4. After drafts: O-Line close (handoff §4), remove release hold on his word, laptop install on his go (handoff §7).
5. End of day: PRs to main for today's branches (his sign-off), tracker cards on Hermes for handoff §9 + new follow-ups.

## 12. Needs Christopher
- Go for each hot patch. Merges to main. Laptop commands. "Drafts are done" to lift the release hold.

## 13. Honest status
Draft room is far better but unproven on real picks via the new bar/card; engine columns unverified on the Lab
with real data; stats/depth depend on Neon's server work and a Lab data refresh (time unknown).
