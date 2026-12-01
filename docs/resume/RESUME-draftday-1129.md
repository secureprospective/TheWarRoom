# RESUME — Draft day → auction draft build (Sun 2026-11-29, Tom head brain)

Updated 21:40 CT by Tom (Beelink), fourth compact-safe. Snake draft done enough; laptop installed; Lab v129.
Next workstream: AUCTION draft + HYBRID auction/snake (ruling 12). Original handoff: `~/fleet/briefs/HANDOFF-tom-draftday-1129.md`.


## OVERNIGHT RUN 11-30 (read first)
Run dir `~/fleet/runs/overnight-auction-1130/` (PLAN.md done lines, REPORT.md log). Christopher 07:15: Lab hot
patches allowed freely tonight (tests first, CHANGE-LOG each, Claude-OS check). Offload only to Haiku-high subagents.
Claude-OS driver `~/scratch/auction-1130/` (up.sh signs in tomlab + opens tomtest Rules>Draft; change.sh <row> <js>;
cdp.py mouse <re> [holdSecs] — Confirm is press-and-hold 3 s). Commissioner proof lasts 5 min after sign-in.
Done so far: v130 (4 auction settings, Claude-OS proven), v131 3dedf97ea (Change buttons short + aria; change tray
v3 panel at #app; 403 "needs a fresh authenticator code" wording) — tray proven on Claude-OS 07:38.
Engine 5774b61f4 `internal/engine/rookiedraft/auction.go` (ReplayAuction, MaxBid; 10 tests, 4 mutants).
v131 fully proven 07:43 incl. lapsed wording; CHANGE-LOG f05d9451f. Setup 39036055b `auction_setup.go`
NewAuctionSetup(r, order, SelectionBasis) (quota, spots=startupRounds, min=startup salary, raise=Cap.Quantum
because bids.minimumIncrement is bid POINTS not money: flag to Christopher, maybe a draft.auctionRaise setting).
DONE (2) 39e8a3b9e: commissioner/draft_auction.go (ReadAuction, checkAuctionAppend via engine CheckAuctionAct,
authorizeAuction own franchise / sale only DraftAutoPickPrincipal, DueAuctionSale, applyDraftSale with Act.Years),
store/history/draft_auction.go ProcessDueAuctionSales in due_worker before autopicks; draft_startup.go split:
startupBasis + replayStartupPicks + auctionHoldsPicks (auction startup = picks never start, words "auction room");
checkStartupOpen uses startupBasis. Test store/history/draft_auction_test.go. Gaps: nominate does not yet check the
player is in the draft pool/unrostered (needs facts); undo/pause/end commands not wired; pure-auction completion
(close draft when Done) and hybrid picks phase not built.
DONE (3, code) d10652d3b reading (commissioner/draft_auction_room.go DraftAuction, addAuction; board drops sold/
on-block), c41d8e993 nominate refuses rostered players, 81b32893c+next UI: frontend draftroom/auction.ts (parser,
leastBid, dollars), shell/warroomDraftReads.ts sendWarRoomAuction, v3/AuctionBlock.tsx (+test, styles .auction in
v3.css) replaces the stage bar in WarDraftV3 when draft.auction; staged player = nominee; uses draftroom useNow
(setInterval is banned by performance.test). ALL PUSHED. NOT YET ON LAB.
UPDATE 06:30 CT 12-01: desktop soak done (Haiku agent, 95 screens + Control Room re-run; reports in
~/fleet/runs/desktop-soak-1130/). Lab v160 6db5329e8: app keeps at most 12 reads open (was ~70 "server busy"
503s per league opened; now 0), server logs INFO "change recorded" per successful change, busy refusals log
asked=<command>. v161 0ef37364e: Control Room Server/Feedback footer no longer says "Reading" after a refusal.
Team name on join PROVEN on v161: "You now own Gotham Rogues"; join list shows "GR Gotham Rogues, taken by
rogue27954" (earlier failures were the test script: a hash-only URL change never reloads the page; cdp.py
`joinlink <league>` now loads it fresh from the kit file, never in argv). Hybrid join link ROTATED 06:20 CT.
Control Room needs a fresh commissioner sign-in (high-security code lapses); with one, all tabs read.
NEXT: PR for session/team-name-claim (merge needs Christopher); then T695 Sleeper projections step 1 (due Dec 3).

UPDATE 21:40 CT (compact 7): PR #560 (draft night) SQUASH-MERGED to main 0ea39b8a4 with Christopher's "merge it"
(CI fix first: real-clock tests had trade deadline 2026-12-01; moved to 2099, 83f8e3173). Lab auto-release is on
HOLD (draft day/game window), so it will not overwrite hot patches. Sol/GPT unavailable until ~6:20 AM CT 12-01.
NOW: "name your team when you claim a seat" (ruling 11-29) on branch session/team-name-claim (worktree
.worktrees/draftboard-stats-1129): cbf3472de feature + 2ad21efa0 line-budget reason; pushed; Lab v159 = 2ad21efa0.
Join page asks optional Team name + Short name; claim seats owner then records commish.franchise.edit as the link
issuer; bad name refused before account (400); name failure after seat -> owner stays seated, response.note.
Tests: serverhttp TestJoinClaimNamesTheTeam, accounts TestJoinClaimTeamName; serverhttp full pkg ok.
IN FLIGHT: bg join click-through (~/scratch/auction-1130/join.sh -> join.log, shots join-form/join-done).
THIRD try (21:45) also: empty team grid, "start: not found", no claim. Do not assume the pause: check twr-status, then the /v1/auth/join/franchises reply in the browser (fetch hook) before rerunning.
NEXT: (1) read join.log; if pause still on, rerun join.sh; expect done "You now own Gotham Rogues." and list
shows Gotham. (2) ROTATE the Hybrid join link after (tidy-check printed it from process args): run
~/scratch/auction-1130/mint-hybrid-link.sh; fix join.sh to pass the link via a file, not argv. (3) check the
AFC/NFC tabs on a non-twin league are expected. (4) CHANGE-LOG v159 entry; open PR for session/team-name-claim
(merge needs Christopher's OK). (5) Then the tracker list: Sleeper projections step 1 before Thu Dec 3 (T695);
Dec 6 wall/recording/phone sweep prep. Run dir ~/fleet/runs/overnight-auction-1130 (REPORT.md).

UPDATE 18:20 CT (draft-day build DONE on the Lab): Lab v158 = 6787159e3, status OK. PROVEN on Claude-OS:
Auction Test pause -> undo the last sale (643 -> 642, stays paused, no reload) -> resume; Hybrid Test end the
auction mid-way -> "AUCTION DONE", snake begins; earlier: hybrid snake runs to close. v155-v158 fixes: undo list
is sales only; paused undo stays paused, written into the undo's outcome (DraftOutcome.Held) at record time,
never decided on replay (v156 tried replay and broke older ledgers); no false "ledger requires the desktop app";
board rereads after a tray change (useRereadOnDraftChange). Change log v151-v158 in deploy/CHANGE-LOG.md.
NEXT: only Christopher's items (REPORT.md "Needs Christopher"): merge sign-off; lapsed-code stream; busy
sign-in page; watch the twice-missed "End the auction now" press. Test browser and 9333 tunnel stopped.

UPDATE 16:45 CT (compact 6): Lab v153 = 2ec913065 OK; v154 = d49da5486 PATCHING (run-watch hotpatch-v154,
log ~/fleet/runs/overnight-auction-1130/hotpatch-v154.log). Since 15:00: v150 closed startup draft shows in room
(draftReadingKey) + sale labels; v151 tray sends football evidence (nativeApi footballFor) + preview refusals
worded; v152 undo allowed mid-auction (checkLiveDraft short path); v153 Undo only while paused + auction
wording in restore preview; v154 pause/resume/end/undo exempt from exact league version while auction runs
(AuctionRunningFor in view_revision.go, like autodraft). PROVEN on Claude-OS: Hybrid snake ran to close by
itself, room shows "The draft is complete"; undo tray lists sales by name, preselects the one before latest,
preview "5 later changes set aside, no blockers". NOT YET PROVEN: an undo/pause actually landing (refused stale
on v152/v153 -> v154 fix). cdp tips: league click regex '^AT\s+Auction Test'; full room via
'^OPEN THE DRAFT ROOM'; reason via textarea native setter; confirm = mouse hold 1.5 s; app reloads itself
after each release (start from Home); fresh sign-in = SIGN OUT then signin.
NEXT: (1) v154 healthy -> fresh sign-in, Auction Test: Pause (lands?), Undo the last sale (sold count -1),
Resume; (2) rebuild Hybrid Test (~/scratch/auction-1130/make-hybrid-league.sh), End the auction mid-way ->
snake begins; (3) CHANGE-LOG v151-v154 entry; (4) REPORT Needs Christopher (merge sign-off for branch;
stream path for lapsed-code commissioner still Left; sign-in "server is busy" bare text page after restart),
tidy-check, stop test browser + 9333 tunnel at close.

UPDATE 15:00 CT (after compact 5): "stuck snake" was the SCREEN: a copy of the Lab league
(~/scratch/auction-1130/hyb, opened with history.LeagueSchemaVersion) showed 1.32 + 2.1 picked 14:03:06. Room
re-reads every 5 s while a pick clock runs (draftMoving in draftroom/draft.ts) = v146 e74798806. v147 f2cce8f0d:
commissioner proxy preview/execute go over hostedWorkflow (proxy.ts hostedChange). v148 0f8c332af+8bcd234a9: undo
sales = draft.revert to a sale (auction steps are liveDraftEntry; auctionActs honours Active, DraftRevert ->
engine AuctionRestart settled to Since; checkpoints list sales not bids; request keys + AuctionEpoch); room
"Undo the last sale". v149 7b27f8526: draft.timer "end" (TimerEnd -> EndAuction; picks start from the end;
refused once done). f6760640c (Control Room side panels show refusal) pushed, rides next patch. CHANGE-LOG has
v144-v147. Stream for a lapsed-code commissioner still Left (ADR 0009); polling covers the room.
NEXT: Claude-OS checks on v149: (1) Hybrid Test 3.31 pick -> 3.32 computer pick shows without reopening, draft
closes; (2) fresh sign-in, Auction Test: Undo the last sale (tray preview + confirm, sales -1); (3) rebuild Hybrid
Test (make-hybrid-league.sh), End the auction mid-way -> snake begins; (4) v150 patch, CHANGE-LOG v148-v150,
REPORT Needs Christopher, tidy-check, stop the test browser + 9333 tunnel at close.

UPDATE 14:10 CT (compact 5): Lab v145 = 4dc819077 installed, status OK. PROVEN: tomlab drafted Drake London
at 1.31 (hold-to-draft, no fresh code = ADR 0009 works for owner picks). OPEN BUG (top of NEXT): Hybrid Test
snake STUCK at 1.32 Franchise 21 (computer, no seat) since 14:03 CT, though the worker is alive (Auction Test
kept selling 305 -> 306 at 14:07) and v145's 5 s wake is live. So DueAutoPick returns no turn (or the pick is
refused silently) for the hybrid picks phase after a HUMAN pick; before the restart it also stopped at 1.08.
Not reproduced by TestDueWorkerRunsAuctionThenPicks (all computer teams). Next: reproduce in that worker test
with franchise.01 seated (owner picks via exec as owner, then worker passes); suspects: readDraft at worker
`at` vs the picks phase start / my draftActs filter (acts Before(basis.start)), computerTurnDue, the auction
reading (ReadAuction) erroring inside DueAutoPick's `continue`, or holdVacantDraftTurn. Restart unsticks it.
Also still to do: CHANGE-LOG v141-v145 "Checks after" line (entry exists, says PENDING).

UPDATE 13:55 CT (compact 4): Lab v144 = ac854c638; v145 = 4dc819077 hot patching (run-watch hotpatch-v145).
Christopher: stats.queue.read stays commissioner-only (A). Since compact 3: v142 = fde3b3035 (pause/resume via
draft.timer, hybrid price curve over every startup spot, proxy bid counts a computer holder's limit: two
computer teams traded single raises forever, test TestComputerTeamsDoNotTradeRaisesForever); v143 "Pause the
auction" in DraftClock.tsx; v144 War Room passes commissioner={L.commish} -> DraftRoom mayChangeRules (the
embedded full room never showed ANY commissioner draft control); v145 (9554c44aa) NextDraftDeadline wakes in
5 s while a computer team is on the clock (Lab: hybrid snake stopped at pick 1.08 until a restart) + worker
test TestDueWorkerRunsAuctionThenPicks + trayAction auction wording + no "Open the startup draft" once an
auction runs. PROVEN on Lab (Claude-OS): hybrid handover "Auction done: 32 players sold. Snake rounds begin."
(shot 26), prices fall $79M -> $46M (4-spot test league), no stuck lot.
BIGGEST OPEN GAP (pre-existing): the commissioner draft TRAY (draftroom/DraftTray.tsx -> useChangePreview ->
commissioner/proxy.ts readPreview; confirm = HoldToFire -> commands 'commissioner.execute' -> leagueState
desktop proxy) is DESKTOP-ONLY: on hosted it says "The league ledger requires the desktop app." So no hosted
commissioner can pause/skip/set/restore/close a draft from the room. Hosted route to copy:
commissioner/HostedLeague.tsx command() -> {command, mode:'preview'|'execute', arguments:<same body>} via
hostedRoom port; data parses with parsePreview / parseReceipt. Plan: give DraftTray a port (DraftRoom has
`port`) used by useChangePreview and the confirm; Claude-OS check: pause+resume Auction Test from the room
with a FRESH sign-in (cdp.py signin after SIGN OUT; sign-ins pause ~3 min after a restart).
NEXT: (1) v145 check: Hybrid Test snake keeps moving (tomlab on clock at 1.31 now; pick for tomlab in the
room), CHANGE-LOG v141-v145 check lines; (2) hosted draft tray (above); (3) undo last sale + end auction
early (design note in compact 3 block); (4) Control Room side panels "Reading league jobs..." on refusal;
(5) invalidation stream owner path; (6) REPORT.md.

UPDATE 12:55 CT (compact 3): Lab v141 = 25e5e8bdf (status OK). Pushed HEAD 05813be2d (NOT on Lab: 8a188b379
pause/resume + 05813be2d hybrid pricing) -> next hot patch is v142. Done + proven today after compact 2:
v139 sales land 2-5 s after the bid clock hits 0 (Claude-OS); v140 lapsed-code words "Your commissioner access
needs a fresh authenticator code..." on Control Room jobs (Claude-OS shot 20) + rule preview refused w/o code
(log); pure auction closes like a draft after its last pick (draft_startup.go auctionFinished; waits for the
last DraftSale RECORD: the replay sells before the record lands); hybrid picks phase = startup rounds - quota,
startup order, clock from last sale (picksAfterAuction; room keeps sales, frontend liveAuction() in
draftroom/draft.ts, line "Auction done: N players sold. Snake rounds begin."); pause/resume = draft.timer on a
running auction (checkAuctionStep/checkAuctionTimer; set refused "clocks are league settings"); engine passes
over stop/go after Done; picks replay drops acts before its start. Hybrid FOUND ON LAB v141: every computer
team paid its whole cap ($124,010,000) for its one auction player -> fixed 05813be2d (price curve over every
startup spot, bought or picked; pure auction unchanged). Lab disk: 43 /root/labrel-* uploads (3.5 GB) pruned,
4.7 GB free; ~/fleet/bin/twr-lab-hotpatch.sh now keeps newest 3 by version (~/fleet is not a git repo).
Test leagues: native.rehtest-auction (pure, mid-auction) and native.rehtest-hybrid ("Hybrid Test", 4 rounds,
1 at auction, 15 s bid / 30 s nomination clocks; ~/scratch/auction-1130/make-hybrid-league.sh, join link to
kit file, not printed). CHANGE-LOG has v138-v140; v141+ still to add.
NEXT: (1) watch Hybrid Test hand over to the snake on v141 (shot 22), tomlab makes a pick in the room;
(2) v142 hot patch + CHANGE-LOG v141/v142; rebuild Hybrid Test, check prices sane + commissioner pause/resume
from the room (does the room's clock control send startup:true during an auction? check); (3) undo last sale:
DESIGN NOTE: draft.revert restores to a checkpoint and sets aside later live entries; auctionActs does NOT
filter Active yet and liveDraftEntry may not list nominate/bid/sale; a restore mid-auction must restart the
clocks at the revert instant BEFORE settle (else the old block sells at its old deadline): add an engine
"restart" act applied without settling first; the engine's own UndoSale (turn back to the sale's nominator)
is the simpler "undo last sale" if a command for it is preferred; (4) end auction early (pure: close;
hybrid: picks begin); (5) Control Room Season clock + League health panels stay "Reading league jobs..." when
the jobs read is refused (pre-existing; should show the same words); (6) invalidation stream owner path
(ADR 0009 Left); (7) REPORT.md Needs Christopher.

UPDATE 11:30 CT (compact 2): Lab now v138 = 2ec240175 (status OK). Pushed HEAD afe4b6659 (NOT on Lab:
worker wakes on auction clocks). Built+proven today: bid pad (v133); computer teams nominate/bid, nomination
timeout, pool check, names, sales column (v134); worker admission allows draft.sale/nominate/bid (v135, test
leagueservice/due_auction_test.go runs a whole computer auction through real admission); pacing by money left +
depth want 0.5 (v136); price curve keeps sold players' places (v137); ADR 0009 (Christopher: fresh authenticator
code ONLY for commissioner powers) = serverhttp/hosted.go commissionerPower + commissionerReading (commish.* default
proof) + commissioner/owner_action.go; Haiku security review found backdate hole -> fixed (Effective != now keeps
proof); own lineup.read is owner read. PROVEN on Claude-OS v137: room loads+updates 13 min after sign-in, tomlab
one-tap bid won Bosa $13.02M with no code, prices falling. Christopher OK'd $10,000 min raise (no new setting).
Test league native.rehtest-auction ("Auction Test", 32 teams, tomlab f.01) rebuilt with
~/scratch/auction-1130/make-auction-league.sh (if its confirm step flakes, rerun apply.sh per file).
Kit CLI ~/scratch/commish-1123/bin/twr rebuilt from branch (old one did not know new settings' gravity).
NEXT: (1) v139 hot patch (afe4b6659) + CHANGE-LOG v138/v139; check on Claude-OS sale happens at 0s, and Control
Room jobs/ledger still ask for code after 5 min; (2) pure-auction close when Done (CloseFinishedDrafts) and
hybrid snake after quota (step 5); undo/pause/end commands; (3) invalidation stream owner-view path (ADR 0009
"Left"; 5 s auction poll AUCTION_LOOK_MS is the stopgap); (4) zen-ask free model returned empty: note in REPORT;
(5) final REPORT.md Needs Christopher: stats.queue.read commissioner-only?; Lab disk ~1.9 GB, -0.3 GB/patch.
OLD RESUME HERE: (a) run v132 hot patch in background + run-watch add (keep git push in its own command: the
force-push guard misreads combined lines); (b) make a fresh Lab auction league (tomlab; see
~/scratch/commish-1123/make-load-league.sh), set draft.startupMethod=auction, open startup draft, Claude-OS:
nominate/bid/sale, screenshot, UI clean; (c) CHANGE-LOG v132; (d) step 4 computer bidder + nomination timeout,
pure-auction close, undo/pause/end commands, step 5 hybrid; flag to Christopher: minimum raise = cap money step.
OLD: NEXT (3): draft.read gains auction (block, nominator, clocks, each team room/spent/max bid/bought) ->
frontend draftroom/draft.ts parser -> WarDraftV3 auction block + bid buttons; Claude-OS check on a fresh Lab
league with startupMethod=auction. OLD PLAN TEXT FOLLOWS: (2) commissioner wiring, template =
draft.autodraft commit 7f1f5a4de (wire, command.go member list, deputy_permissions, governance authorize,
native_mutations, draft_commands check, reading/room, nativegen x2): commands draft.nominate / draft.bid (owner
own franchise), draft.sale recorded by due worker at bid-clock expiry, projector signs at salary for startupYears;
AuctionSetup from startup open (order = first round, quota, spots = startupRounds, min = startup salary, raise =
bids.minimumIncrement, room from nativecheck.CheckCap). Seam: readStartupDraft draft_startup.go:115.
(3) room reading + UI (block, bid buttons, cap room/max bid), (4) computer bidder, (5) hybrid (snake for
Rounds-quota after auction Done), (6) Lab test drafts.

## 1. What we are doing
Build auction + auction-then-snake as draft TYPES inside the one existing draft app (engine, commands, room UI),
driven by real commissioner settings (`draft.*` on the Draft settings board). Step by step like today: branch,
test, render-check, **ask Christopher's go**, hot patch Lab, CHANGE-LOG. Spec + existing-code map:
**`docs/specs/auction-draft.md`** (approved: "yes"). Worktree `~/work/TheWarRoom/.worktrees/draftboard-stats-1129`,
branch `session/draftboard-stats-1129` (decide: new branch `session/auction-draft-1130` off it is cleaner).

## 2. Done looks like (auction)
1. Lab practice league runs full auction-then-snake, his team live + 31 computer teams, rosters legal/under cap. Not met.
2. Pure auction league same. Not met.
3. Every bid rule has a failing-without test. Not met.
4. He drives it on stream and it reads clearly. Not met.
Earlier done lines: draft-day patches met through v129; laptop install/undo/reinstall met (practice).

## 4. Gates / status
| Item | State |
|---|---|
| Lab | **v129 = 049ee2965, healthy 20:56 CT** (lineup mid-week fix T1858 + restart-pause wording) |
| Draft branch | pushed, head 1e37e2fd1 (spec + map) |
| Season laptop 192.168.1.162 | v128 installed clean 20:41 CT via installer 13fd59dff (chrony); local-only, write-paused (no R2) |
| Installer branch session/season-installer-1126 | pushed 3addb4599 (`--keep-data`, T1855), tests 11/11 + mutant; laptop proof not run |
| Autorelease hold | still ON until Christopher says drafts are done |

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
- Nothing running. Scratch `~/scratch/v124-1129` and `~/scratch/stream-1129` (KEEP.md each). Render check = copy
  `~/scratch/v124-1129/render.test.ts` into src/app/v3 as zz-render.scratch.test.ts, run vitest, delete; screenshot
  with chromium on Claude-OS.

## 7. Known issues
- T1857 player card value/tradelens on Lab: no fitted params/player records; tradelens.read not in hosted catalogue.
- T1858 lineup fix: test-proven; live proof = next lineup window (hour before Monday night kickoff, Mon Nov 30 ~23:15 UTC).
  Log check: `grep -c "starting observation" /var/lib/twr/server.log` was 1912 before patch; must not grow.
- Lab disk 2.4 GB free of 8.4 GB.
- Practice kit has no usable commissioner seat for Tom → cannot prove commish.franchise.edit on Lab yet.
- Board loads 0.3–3.5 s.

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

## 9. Decisions
- (earlier today) Option C pick bar; warn + go before each Lab patch; render-check UI; autodraft defaults.
- **Ruling 12 (repo `docs/reset/REHEARSAL-SEASON-1122.md`)**: NO outside humans Tue Dec 1. Build auction + hybrid before
  any human. Auction = LIVE, bid clock resets on every bid; money = SALARY-CAP room (bid = salary); hybrid = AUCTION
  FIRST, THEN SNAKE at min salary; teams TAKE TURNS nominating (computer for auto teams / timeout).
- One draft app, types plug in; settings via the real commish settings board, no new screens (11-29).
- Team naming: "better" = owner names team at seat claim; queued after auction. Commish rename `commish.franchise.edit`
  already exists (commissioner-only).
- Tom assumptions to confirm: auction applies to the STARTUP draft only (rookie drafts stay picks); auction contracts =
  `draft.startupYears`. Open question to him: move Stage 7 (T681/T682, was Wed Dec 2) to after Dec 6?

## 10. Ledger
Draft branch: all committed + pushed (1e37e2fd1). CHANGE-LOG on draft branch through v129; Season entries
(install, chrony, uninstall, purge, reinstall) on installer branch 8fd1704e0. Untracked: docs/ui/mocks/draft-live-feedback-1129.html.
Memory: `twr-auction-before-humans.md`.

## 11. Next actions (plan + ETA given to him)
1. Wait for "go step 1". Step 1 settings (Mon 11-30): add `draft.startupMethod` (picks/auction/auctionThenPicks),
   `draft.auctionPlayers`, `draft.bidClock`, `draft.nominationClock` to `internal/leaguerules/draft.go` + catalogue +
   rules_owners.go CM-040 gravity; unset = picks; appears on HostedRules Draft board. Lab patch on go.
2. Step 2 bidding rules (Tue–Wed): pure auction phase in internal/engine/rookiedraft; `draft.nominate`/`draft.bid` via
   draft_wire/draft_commands (new-command checklist: deputy perms, gravity, native_mutations, authorizeOwnFranchise,
   workflowFootball pin, view_revision, nativegen x2); sale on expiry in draft_autopick due path; undo via restore.
3. Step 3 room UI (Wed–Thu): block + bid buttons, strip nominator/bid clock, SOLD rows, cap room/max bid.
4. Step 4 computer bidder (Thu). 5. Hybrid (Fri). 6. Full Lab test drafts (Sat 12-5 / Sun 12-6 on stream).
7. Then: name-at-claim, join links without restart, PRs to main (T1859), laptop R2 (T1856), T1855 laptop proof.
8. Mon night: check T1858 live (log count stays 1912).

## 12. Needs Christopher
"go step 1"; Stage 7 date; go per Lab patch; merges to main; laptop commands; R2 bucket/token/age recipient; "drafts are done".

## 13. Honest status
Auction: spec + code map only; zero code. ETA auction+hybrid on Lab Sat 12-5/Sun 12-6; step 2 is the risk.
Unproven: T1858 live; --keep-data on the laptop; commish rename on hosted league.
