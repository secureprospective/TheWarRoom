# Hot patch and upgrade log

Every Lab hot patch, every Season server install, upgrade or rollback, and every release hold gets
one entry here (CLAUDE.md, Environments, rules 7 and 8). Routine automatic Lab releases are recorded
in their own release folders and are not repeated here. Newest entry first. Times are Central.

The point is to learn the hot-patch and upgrade cadence on the Lab before it is used anywhere else.
So record what went wrong and what to change, not only what was done.

## Entry template

### YYYY-MM-DD HH:MM · lab | season · hot patch | install | upgrade | rollback | hold

- **From → to:** version and commit, or "none" for a first install
- **Why:**
- **Approved by:** Christopher (exact message or tracker card), or "Lab, no OK needed"
- **Commands:** the exact lines that were run
- **Took:** start to healthy, in minutes
- **Checks after:** health, leagues load, live screen, backups
- **What broke:** or "nothing"
- **Rollback needed:** no, or yes plus what was restored
- **Next time:** what to change in the process

## Entries

### 2026-12-01 06:35–07:05 · lab · hot patches v162–v164, official statistics switched on (T695)

- **From → to:** v161 0ef37364e → v162 d3f8e32f8 → v163 0a990473e → v164 18b8df902
- **Why:** T695 step 1 (compare Sleeper forecasts with actual points) could not run. v162: the
  `sleeper-accuracy` console command from #506 had never been routed ("explicit -fixture mode is required").
  v163: it can ask the running server (`-status-socket`), which holds the week's live stats. v164: it says why
  a player has no actual points. That showed every week was "provisional": the Lab had never had official
  statistics switched on
- **Config change:** `touch /etc/twr/official-stats` in CT 260, then `rc-service twr-server restart` (07:04 CT).
  The server now pins each league to nflverse's official weeks as they finish
- **Approved by:** Christopher, 12-01 ("keep going"); the Lab is Tom's to change
- **Took:** about 5 minutes per patch; the first official pass was refused by the write pause after the
  restart and succeeded on retry 20 s later
- **Checks after:** `native.mfl-14432-2026: pinned … with official weeks [1 … 12]`. `twr-server sleeper-accuracy
  -status-socket /var/lib/twr/status.sock -league native.mfl-14432-2026 -season 2026 -week 12`: 1,017 players,
  mean miss 4.59 points, bias -1.05 (Sleeper forecasts low)
- **What broke:** nothing
- **Rollback needed:** no
- **Next time:** check that the Season server has `/etc/twr/official-stats` too (its scores would otherwise stay
  provisional, and the Monday report card would compare against provisional numbers). Needs Christopher's
  Saturday OK

### 2026-11-30 21:15 – 2026-12-01 06:00 · lab · hot patches v159–v161 (team name on join, desktop soak fixes)

- **From → to:** v158 6787159e3 → v159 2ad21efa0 → v160 6db5329e8 → v161 0ef37364e (on Claude-OS: Server tab footer says "The server ledger could not be read." under the refusal)
- **Why:** v159 an owner names the team when claiming it through the join link. v160 comes from the
  12-01 desktop soak: a Haiku agent clicked through 95 screens in 14 leagues while the server log was
  read alongside. The log showed 1,622 "server busy" refusals in 22 minutes: Home reads about 10 things
  per league at once, and the server holds 64 requests. The app now keeps at most 12 reads open (changes
  never wait). A change that succeeds now logs an INFO "change recorded" line (command, league, account,
  ms); before this, only failures and slow requests were logged. A busy refusal names the command the
  browser asked for (asked=). v161 Control Room Server and Feedback no longer say "Reading…" in the
  footer after the read was refused, which made them look stuck
- **Approved by:** Christopher, 12-01 ("go ahead, all three")
- **Commands:** `~/fleet/bin/twr-lab-hotpatch.sh session/team-name-claim` each (background, run-watch)
- **Took:** about 5 minutes each
- **Checks after:** v160 on Claude-OS: Home opened with 0 × 503 (100 × 200, 50 × 403 from the lapsed
  commissioner code), against bursts of about 70 × 503 per league opened before. One player note
  (player.note.set) logged `INFO change recorded … command=player.note.set league=native.rehtest-auction
  ms=126`
- **What broke:** nothing new. Still open: the v159 join click-through shows an empty team list; the
  commissioner's high-security code lapses, so Control Room Jobs/Server/Feedback refuse until the
  commissioner signs in again with a fresh code
- **Rollback needed:** no
- **Next time:** read the server log alongside every click-through. Screens retry quietly, so a flood of
  refusals never shows on screen

### 2026-11-30 16:00–17:45 · lab · hot patches v151–v158 (the commissioner's undo during a live auction)

- **From → to:** v150 c50155b62 → v151 03c45f65c → v152 d2baf3148 → v153 2ec913065 → v154 d49da5486 →
  v155 92ff2df17 → v156 35e456d84 → v157 428b112a2 → v158 (board rereads after a tray change)
- **Why:** v151 the tray's preview carries the league's football evidence (preview was refused without
  it). v152 an undo is accepted while the auction runs (refused as "draft is not ready"). v153 undo only
  after a pause, with auction wording in the preview. v154 a pause or undo is not refused as a stale
  league version while the computer's bids move the league. v155 the undo list holds only sales and the
  opening (the pause had become the newest point, so "undo the last sale" undid nothing). v156 an undo
  made while paused stays paused (the clocks restarted); the draft room no longer shows "The league
  ledger requires the desktop app" after a change. v157 the pause an undo keeps is written into the undo
  when it is recorded, not worked out on replay (v156's replay rule broke Auction Test's read)
- **Approved by:** Christopher, 11-30 ("we need to get to the end")
- **Commands:** `~/fleet/bin/twr-lab-hotpatch.sh session/draftboard-stats-1129` each (background, run-watch)
- **Took:** about 5–8 minutes each
- **Checks after:** status OK apart from the football backup line for a few minutes after each restart.
  On Claude-OS (v154): the commissioner paused Auction Test at 581 sold; Undo the last sale and End the
  auction appeared. On v157, freshly signed in: Pause landed ("AUCTION PAUSED" at 626 sold); the undo
  preview said "1 later sale → back to how it stood after Sold: Jenkins, Kris"; after Undo and Resume a
  reload showed 625 sold and bidding again. The board kept showing 626/paused until that reload: v158
- **What broke:** the v154 undo undid nothing and unpaused the auction (both fixed, v155 and v156). v156
  then refused to read Auction Test ("auction step 1336 (nominate): the auction is paused"): its new replay
  rule paused an undo recorded under v154, and the bids made after it no longer fit. Proved on a copy of
  the Lab ledger, fixed in v157. A commissioner whose sign-in code had lapsed got "needs a fresh
  authenticator code" on confirm
- **Rollback needed:** no
- **Next time:** test a commissioner control as the real sequence (pause, then undo, then resume), not each
  step alone: each v15x fix was found by the step after the one tested. A change to how the ledger replays
  must be read against a copy of a real Lab ledger before shipping: what happened is written into the
  record when it happens, never re-decided on replay

### 2026-11-30 14:35–15:40 · lab · hot patches v148–v150 (undo a sale, end an auction)

- **From → to:** v147 f2cce8f0d → v148 8bcd234a9 → v149 f6760640c → v150 c50155b62
- **Why:** v148 the commissioner undoes sales by restoring the auction to an earlier sale (the restore
  restarts the running clock; Undo the last sale in the room). v149 End the auction early (pure closes;
  auction then snake starts its picks); Control Room side panels say when the jobs read was refused.
  v150 a closed startup draft shows in the room instead of failing (409 "no rookie draft left to run" in
  every league whose startup draft had finished); auction sales keep their own label in the restore list
- **Approved by:** Christopher, 11-30 ("we need to get to the end")
- **Commands:** `~/fleet/bin/twr-lab-hotpatch.sh session/draftboard-stats-1129` each (background, run-watch)
- **Took:** about 6–13 minutes each (v149 waited on backups)
- **Checks after:** v148, v149 status 8 of 8 OK. On Claude-OS (v149): Hybrid Test snake ran to the end and
  closed by itself after tomlab's 3.31 pick; the room shows Pause the auction, Undo the last sale and End
  the auction for a freshly signed-in commissioner
- **What broke:** v148 labelled every sale "Restored the draft to an earlier point" in the undo list
  (no restore had happened; ledger checked); fixed v150. The closed-draft read failure predates today
- **Rollback needed:** no
- **Next time:** when a command joins a group (here: live draft entries), grep every user of the group's
  predicate (labels, checkpoints, previews) before shipping

### 2026-11-30 13:35–14:35 · lab · hot patches v144–v147 (commissioner controls, live snake)

- **From → to:** v143 32b1b4aab → v144 ac854c638 → v145 4dc819077 → v146 e74798806 → v147 f2cce8f0d
- **Why:** v144 the War Room draft room gives commissioners their draft controls. v145 the worker comes back
  within seconds while a computer team is on the clock; auction wording on pause/resume. v146 the room
  looks again every 5 s while a pick clock runs: the server made the computer picks in seconds, but an
  owner's room stayed on the old slot until reopened (the live stream does not reach the owner view).
  v147 commissioner changes (draft tray and the other proxy forms) preview and confirm on the hosted server
  instead of saying they need the desktop app
- **Approved by:** Christopher, 11-30 ("keep pushing", "we need to get to the end")
- **Commands:** `~/fleet/bin/twr-lab-hotpatch.sh session/draftboard-stats-1129` each (background, run-watch)
- **Took:** about 5–8 minutes each
- **Checks after:** v144–v146 status all OK (8 of 8). v145: hybrid auction handed over to the snake on
  Claude-OS; tomlab drafted at 1.31 without a fresh code. v147: see below the click-through result
- **What broke:** the "stuck snake at 1.32" (v145) was the screen, not the server: a copy of the league
  showed 1.32 and 2.1 made at 14:03:06 and the owner on the clock at 2.2
- **Rollback needed:** no
- **Next time:** diagnose a "stuck" draft from a copy of the league file before changing the worker

### 2026-11-30 12:15–13:20 · lab · hot patches v141–v143 (auction then snake)

- **From → to:** v140 b20dbbfd2 → v141 25e5e8bdf → v142 fde3b3035 → v143 32b1b4aab
- **Why:** v141 pure auction closes when done; auction then snake (picks for the rounds the auction left).
  v142 commissioner pause/resume of an auction (draft.timer); hybrid prices over every startup spot (v141
  sold every auction player at a team's whole cap, $124,010,000); computer teams settle a player in two
  bids (v141: two computer teams traded single raises on Aidan Hutchinson for over ten minutes). v143 the
  room offers the commissioner "Pause the auction" / "Resume the auction"
- **Approved by:** Christopher, 11-30 ("keep pushing", "keep going")
- **Commands:** `~/fleet/bin/twr-lab-hotpatch.sh session/draftboard-stats-1129` each (background, run-watch)
- **Took:** about 5 minutes each
- **Checks after:** status all OK on each; hybrid handover seen on Claude-OS with v145 (v144–v147 entry)
- **What broke:** v141's hybrid pricing and computer raise-trading (found on the Lab, fixed v142). The new
  upload prune failed under ssh's argument joining on v142; fixed (remote command passed as one string)
- **Rollback needed:** no
- **Next time:** a computer-auction test with 3+ computer teams and a computer holder (now in
  `auction_computer_test.go`)

### 2026-11-30 11:22–12:10 · lab · hot patches v138–v140 (auction build, day run)

- **From → to:** v137 c2752d5e7 → v138 2ec240175 → v139 741d565aa → v140 b20dbbfd2
- **Why:** v138 review fixes to ADR 0009 (a backdated cut or reserve on the commissioner's own team keeps
  the code; commissioner readings keep it by default) and an owner's own lineup read. v139 wakes the
  worker at each auction clock (sales had waited up to a minute for the routine check). v140 closes a
  finished pure auction like a draft after its last pick, and tells a commissioner whose code lapsed to
  sign in with a fresh one instead of the general refusal
- **Approved by:** Christopher, 11-30 ("Yes, patch freely"; "keep pushing")
- **Commands:** `~/fleet/bin/twr-lab-hotpatch.sh session/draftboard-stats-1129` each (background, run-watch)
- **Took:** about 5 minutes each
- **Checks after:** v139 status OK after the usual "Football reference backups" restart line cleared.
  Claude-OS (tomlab, Auction Test): sales land 2–5 seconds after the bid clock reaches 0 (Malik Willis,
  Anthony Richardson, Tremaine Edmunds), the next player is on the block within seconds; 57 minutes after
  sign-in the draft room still works, while Control Room jobs and a rule-change preview are refused
  without a fresh code (server log: privileged authentication). v140: the Control Room jobs list now says
  "Your commissioner access needs a fresh authenticator code. Sign out, then sign in again with a new code."
- **What broke:** the Lab container fell to 1.2 GB free: 43 spent install uploads in `/root/labrel-*`
  (3.5 GB). Removed all but the newest 3 (4.7 GB free after v140); the hot-patch script now keeps the 3
  newest by version number (BusyBox `ls -t` order follows the archive dates, not the upload)
- **Rollback needed:** no
- **Next time:** nothing new

### 2026-11-30 09:29–10:53 · lab · hot patches v134–v137 (auction build, overnight run)

- **From → to:** v133 ac5ea4a17 → v134 3e4a1cfcc → v135 9f16fdfc5 → v136 5faa399cb → v137 c2752d5e7
- **Why:** v134 computer teams nominate and bid, nomination timeout, pool check, names on the block, sales
  column. v135 lets the hosted worker record auction steps (v134's worker was refused by due-work
  admission). v136 paces computer spending by money left and halves depth value (one team had bought three
  top players for $102M). v137 prices players by their place in the whole auction (v136 sold every top
  player near $34.5M) and ADR 0009: a commissioner's fresh authenticator code only for commissioner powers
- **Approved by:** Christopher, overnight run 11-30 ("Yes, patch freely"); ADR 0009 ruling 11-30
- **Commands:** `~/fleet/bin/twr-lab-hotpatch.sh session/draftboard-stats-1129` each (background, run-watch)
- **Took:** about 5 minutes each
- **Checks after:** status OK each time except "Football reference backups" right after a restart, which
  clears on its own within minutes (seen after v134, v135, v137). Claude-OS on Auction Test (tomlab):
  computer teams nominate, bid and buy, sales land with names, prices fall as the auction goes; 13 minutes
  after sign-in the draft room still loads and updates by itself, and a one-tap bid ($13,020,000 for Nick
  Bosa) was accepted and won with no fresh code
- **What broke:** v134: every computer step refused by worker admission (fixed v135). Rebuilding the test
  league once: an authenticator step-up was refused; retrying the step worked
- **Rollback needed:** no
- **Next time:** a worker-level test now runs a computer auction through the real admission; add one for
  every new worker command

### 2026-11-30 09:07 · lab · hot patch

- **From → to:** v132 97e4be80f → v133 ac5ea4a17 (session/draftboard-stats-1129)
- **Why:** auction bid pad (one-tap bids, raise steps, typed amount, Max, plain warnings), asked for by
  Christopher 11-30
- **Approved by:** Christopher, overnight run 11-30 07:15 ("Yes, patch freely")
- **Commands:** `~/fleet/bin/twr-lab-hotpatch.sh session/draftboard-stats-1129` (background, run-watch)
- **Took:** 09:07 → done 09:12 (5 min)
- **Checks after:** status all OK. Claude-OS (tomlab, Auction Test league): the auction block shows in the
  draft room, on theme; it was stuck on an empty seat's nomination (no computer nominator yet), which v134
  fixes. Lab disk 1.8 GB free (down about 0.3 GB a patch)
- **What broke:** nothing on the Lab. Making the test league, the kit's `twr` CLI (built 11-23) did not know
  the new setting needs the commissioner's confirmation; rebuilt it from the branch
- **Rollback needed:** no
- **Next time:** rebuild the kit CLI after any new setting; the watcher needs the patch script's own PID

### 2026-11-30 08:42 · lab · hot patch

- **From → to:** v131 3dedf97ea → v132 97e4be80f (session/draftboard-stats-1129)
- **Why:** first auction build: auction engine, draft.nominate / draft.bid commands, the app records the
  sale when the bid clock runs out (due worker), sold player on the roster at the winning bid, auction
  block in the draft room
- **Approved by:** Christopher, overnight run 11-30 07:15 ("Yes, patch freely")
- **Commands:** `~/fleet/bin/twr-lab-hotpatch.sh session/draftboard-stats-1129` (background, run-watch)
- **Took:** 08:42 → done 08:47 (5 min)
- **Checks after:** status all OK; Claude-OS auction click-through is logged with v133
- **What broke:** nothing
- **Rollback needed:** no
- **Next time:** nothing new

### 2026-11-30 07:32 · lab · hot patch

- **From → to:** v130 12ffb7acd → v131 3dedf97ea (session/draftboard-stats-1129)
- **Why:** fixes found in the v130 click-through: settings Change buttons cut names short and were
  announced as "HQ action"; the change form drew unstyled under the board; a lapsed commissioner
  authenticator gave a vague "check your connection, seat and authenticator" message
- **Approved by:** Christopher, overnight run 11-30 07:15 ("Yes, patch freely")
- **Commands:** `~/fleet/bin/twr-lab-hotpatch.sh session/draftboard-stats-1129` (background, run-watch)
- **Took:** ~07:32 → done 07:37 (5 min)
- **Checks after:** status all OK. Claude-OS (tomlab, tomtest-default): change form opens as a right-hand
  panel, Close works, a change saved and was set back through it; names show in full; buttons announce
  "Change <setting>"; 5 min after sign-in the rules screen says "Your commissioner access needs a fresh
  authenticator code. Sign out, then sign in again with a new code."
- **What broke:** nothing
- **Rollback needed:** no
- **Next time:** check the clock before a lapsed-authenticator test (two changes went through early and
  were set back)

### 2026-11-30 06:46 · lab · hot patch

- **From → to:** v129 049ee2965 → v130 12ffb7acd (session/draftboard-stats-1129)
- **Why:** auction step 1: four Draft settings (startup draft style, auction players, bid clock,
  nomination clock), so the auction can be set up in the real settings screen
- **Approved by:** Christopher ("use claude-os in your testing, make sure things work, and the UI is
  clean and works", after the v130 warning)
- **Commands:** `~/fleet/bin/twr-lab-hotpatch.sh session/draftboard-stats-1129`
- **Took:** 06:46 → done 06:51 (5 min)
- **Checks after:** status all OK by 07:05 (football reference backup PROBLEM right after the
  restart, as with v129, cleared at 12:51 UTC). Claude-OS click-through as the tomlab commissioner on
  tomtest-default: Draft board shows 26 rows, all four new rows; each of the four set, saved and set
  back through the real change form; -3 auction players refused in plain words; every
  commish.rules.set today went to tomtest-default only
- **What broke:** nothing new. Found (older): long "CHANGE …" buttons cut setting names short and
  announced as "HQ action" (fixed on the branch for the next patch); the change form shows unstyled
  under the board; commissioner screens go read-only 5 minutes after the authenticator code, with no
  prompt for a new code
- **Rollback needed:** no
- **Next time:** a commissioner click-through must finish inside the 5-minute authenticator window,
  or sign in again first

### 2026-11-29 20:51 · lab · hot patch

- **From → to:** v128 8b56f93f3 → v129 049ee2965 (session/draftboard-stats-1129)
- **Why:** (1) T1858: leagues created mid-week (rehtest-*) failed every lineup read at the week's first
  kickoff ("roster history before the starting observation"), blocking automatic and owner lineups.
  (2) Handoff 9.1: right after a restart the backup pause now says "a couple of minutes", not "your
  commissioner needs to check backup settings"
- **Approved by:** Christopher ("go")
- **Commands:** `~/fleet/bin/twr-lab-hotpatch.sh session/draftboard-stats-1129`
- **Took:** 20:51 → done 20:56 (5 min)
- **Checks after:** status all OK (sign-in backup 02:56 UTC, history, clock synchronised); no new
  "starting observation" lines. Live proof waits for the next lineup window (Monday night kickoff)
- **What broke:** nothing. Note: Lab disk 2.4 GB free of 8.4 GB
- **Rollback needed:** no

### 2026-11-29 19:55 · lab · hot patch

- **From → to:** v127 ff3eb9006 → v128 8b56f93f3 (session/draftboard-stats-1129)
- **Why:** Christopher: autodraft would only switch off on his own pick, and flickered before lighting.
  The switch was refused as stale whenever the computer had picked since the last read; it states on/off
  outright, so it is no longer held to the league version. Button now flips at once (optimistic)
- **Approved by:** Christopher ("go, ping me when its done")
- **Commands:** `~/fleet/bin/twr-lab-hotpatch.sh session/draftboard-stats-1129`
- **Took:** 19:55 → done 20:01 (6 min)
- **Rollback needed:** no
- **Also found:** v127's new log named the card-area 400: `tradelens.read` (War Room trade/pool screens) is not
  in the hosted workflow catalogue; it and value.read need fitted params the Lab does not hold
- **Next time:** test a new owner change against a draft the computer is moving, not a still one

### 2026-11-29 19:40 · lab · hot patch

- **From → to:** v126 7f1f5a4de → v127 ff3eb9006 (session/draftboard-stats-1129)
- **Why:** Christopher: the autodraft button flips back. draft.autodraft was refused "reread the pinned
  football evidence" (same as picks before v119); now judged by the league pin. Queue failure notice moved
  above the queue (it was below, out of sight). Refused workflows now log the command name (card 400s)
- **Approved by:** Christopher ("go")
- **Commands:** `~/fleet/bin/twr-lab-hotpatch.sh session/draftboard-stats-1129`
- **Took:** 19:40 → done 19:46 (6 min)
- **Rollback needed:** no
- **Next time:** any new owner change through /v1/native/workflow needs the league-pin rule; v126 was
  shipped without a hosted-route test, so the refusal was found by Christopher

### 2026-11-29 18:49 · lab · hot patch

- **From → to:** v125 8c9c1fe41 → v126 7f1f5a4de (session/draftboard-stats-1129)
- **Why:** Christopher: owners need an autodraft on/off switch for their queue. New owner command
  draft.autodraft (ledger record); while on, the due worker picks the first legal queued player at once.
  Also: automatic picks on an expired clock never read the queue despite the footer saying so; now they do
- **Approved by:** Christopher ("go")
- **Commands:** `~/fleet/bin/twr-lab-hotpatch.sh session/draftboard-stats-1129`
- **Took:** 18:49 → done 18:54 (5 min); push with prepush ~20 min before that
- **What broke:** commit refused once by gocyclo on DueAutoPick (split out computerTurnDue)
- **Rollback needed:** no
- **Next time:** the scouting card's 400s are news.feed.read / player.news.read refused as unknown on the
  Lab though the branch catalogues them; check the served registry

### 2026-11-29 ~17:50 · lab · hot patch

- **From → to:** v124 24a34c32a → v125 8c9c1fe41 (session/draftboard-stats-1129)
- **Why:** Christopher: picks landed all at once with no warning. New picks now appear one by one 0.7 s
  apart with a glow and an announcer line (reduced motion: at once). Queued players not in this draft
  read "Not in this draft" instead of a bare id
- **Approved by:** Christopher ("go")
- **Commands:** `~/fleet/bin/twr-lab-hotpatch.sh session/draftboard-stats-1129`
- **Rollback needed:** no

### 2026-11-29 17:36 · lab · hot patch

- **From → to:** v123 58a607a1f → v124 24a34c32a (session/draftboard-stats-1129)
- **Why:** Christopher: hard to tell when it is his pick. Top strip: who is on the clock, next 8 picks
  with his in amber, picks until his; amber pulse and tab title "● YOUR PICK" on his turn
- **Approved by:** Christopher ("go")
- **Commands:** `~/fleet/bin/twr-lab-hotpatch.sh session/draftboard-stats-1129`
- **Took:** 5 min
- **Checks after:** Christopher confirmed v123 live picks come off the board on his screen
- **What broke:** first render clashed with an existing `.slot` class (caught in the render check)
- **Rollback needed:** no
- **Next time:** headless Brave on the Beelink hangs; render-check screenshots on Claude-OS chromium

### 2026-11-29 17:19 · lab · hot patch

- **From → to:** v122 168b115d5 → v123 58a607a1f (session/draftboard-stats-1129)
- **Why:** Christopher saw no picks appear without refreshing. The browser dropped every live update:
  the server sends {protocol, serverEpoch, league, topics}, the client parser required
  {authGeneration, seq, state}. Fixed in nativeApi.fromServerFrame and hostedReads.consume
- **Approved by:** Christopher ("go")
- **Commands:** `~/fleet/bin/twr-lab-hotpatch.sh session/draftboard-stats-1129`
- **Took:** 17:19 → done about 17:24 (5 min)
- **Checks after:** server, tunnel, history, clock OK; the three backup lines caught up after the restart
- **What broke:** nothing seen
- **Rollback needed:** no
- **Next time:** v120 was shipped with a client test that fed the client's own frame shape, so it passed
  against a frame the server never sends; test against a captured server frame

### 2026-11-29 17:03 · lab · hot patch

- **From → to:** v121 0a89c8684 → v122 168b115d5 (session/draftboard-stats-1129)
- **Why:** a pick of an incoming 2026 rookie was refused (the startup board offered players the pick rules
  reject) and the autopicker skipped them; board and autopicker now use the rookie draft admission rules
- **Approved by:** Christopher ("go")
- **Commands:** `~/fleet/bin/twr-lab-hotpatch.sh session/draftboard-stats-1129`
- **Took:** 5 min
- **What broke:** nothing
- **Rollback needed:** no

### 2026-11-29 16:29 · lab · hot patch

- **From → to:** v120 4cfa30414 → v121 0a89c8684 (session/draftboard-stats-1129)
- **Why:** Christopher: a drafted player stays in My queue, darkened with who took him, still removable
- **Approved by:** Christopher ("go, remove owner 1...")
- **Commands:** `~/fleet/bin/twr-lab-hotpatch.sh session/draftboard-stats-1129`
- **Took:** 16:29 → done 16:34 (5 min)
- **What broke:** first commit refused by the 110-char line check (caught pre-commit, fixed)
- **Rollback needed:** no
- **Also (league data, not a patch):** Rehearsal Test stalled at 1.23 on Franchise 1, held by the lab
  commissioner account (13-day clock). `commish.seat.remove` alone was refused ("The last commissioner
  cannot be removed"), and agent tokens cannot send people commands (not in the workflow catalogue).
  As the commissioner session (`labcommish.py change`, new subcommand): `commish.role.grant` commissioner to
  Christopher's account (visibility private), then `commish.seat.remove franchise.01`. Autopicks resumed
  22:37 UTC through 2.29. Change files: `~/fleet/runs/unseat-f01-1129/`
- **Next time:** the practice kit should leave every non-human seat vacant; the commissioner should not hold
  a franchise in a computer-drafted practice league

### 2026-11-29 15:44 · lab · hot patch

- **From → to:** v119 34a835fb0 → v120 4cfa30414 (session/draftboard-stats-1129)
- **Why:** Christopher: picks must come off the board and show in the picks column live for everyone.
  The draft room never listened to the server's change stream; its post-pick reread changed the read
  key, blanking every panel. Also v118's draft.read took 3–8 s (every player's stats rescored per read);
  now held per player and keyed by depth charts, weekly stats file and scoring rules
- **Approved by:** Christopher ("ping me when its ready to resume the draft", after the go question)
- **Commands:** `~/fleet/bin/twr-lab-hotpatch.sh session/draftboard-stats-1129`
- **Took:** 15:44 → done 15:49 (5 min); push with hooks ~10 min before that
- **Checks after:** status OK except football reference backup catching up (known after restarts)
- **What broke:** nothing seen
- **Rollback needed:** no
- **Next time:** confirm automatic picks raise the league topic (watch the room during a computer run)

### 2026-11-29 15:23 · lab · hot patch

- **From → to:** v118 9ec70105f → v119 34a835fb0 (session/draftboard-stats-1129)
- **Why:** every draft-room pick refused (409 "reread the pinned football evidence"): the room sends
  draft.pick through /v1/native/workflow with no football digest. A pick is now judged by the league's
  pin, as the rookie-pick door already was. Broken since before today; first real pick attempt found it
- **Approved by:** Christopher ("patch the fix when it passes, we need to get this draft moving")
- **Commands:** `~/fleet/bin/twr-lab-hotpatch.sh session/draftboard-stats-1129`
- **Took:** found 14:30; push refused twice by prepush's 10 min timeout (serverhttp needs 12.6 min on a
  Beelink loaded by the stream); timeout raised to 20m; patch 15:23 → done 15:29
- **Checks after:** status OK except football reference backup catching up (known after restarts)
- **What broke:** nothing new. Known: v118 made draft.read 3–8 s (stats recomputed on every read)
- **Rollback needed:** no
- **Next time:** "Hold to draft" was never proven making a real pick before the draft; prove the write
  path on the Lab before draft day, not just the reads

### 2026-11-29 14:21 · lab · hot patch

- **From → to:** v117 8b765b13b → v118 9ec70105f (session/draftboard-stats-1129, stacked on v117)
- **Why:** Christopher: draft board needs depth chart spot and last season's NFL stats before the engine
  columns. Built by Neon (High): the hosted server never loaded nflverse weekly stats or depth charts
  (only the old desktop sources console did); now a reference refresh runs at start and every 6 hours.
  Tom: wide screens no longer stretch the name column
- **Approved by:** Christopher ("go")
- **Commands:** `~/fleet/bin/twr-lab-hotpatch.sh session/draftboard-stats-1129`
- **Took:** 14:21 → done 14:26 (5 min)
- **Checks after:** status OK (football reference backup catching up, known after restarts); server log
  20:23:09 UTC "hosted NFL reference: checked season 2026 depth and 2025 stats" (no fetch errors);
  reference.db grew. One wall `nfl.games.read` 503 at 20:23:02 inside the warned restart pause
- **What broke:** nothing
- **Rollback needed:** no
- **Next time:** the Lab container has no sqlite3 and no journalctl; logs are `/var/lib/twr/server.log`
  via `pct exec 260`

### 2026-11-29 13:02 · lab · hot patch

- **From → to:** v115 4c6d5f877 → v116 c1d5de367 (session/draftroom-header-1129)
- **Why:** scouting card opened as the bottom drawer titled with the player id; Christopher wanted the
  centred popup with the drawer's tabs and Hold to draft; flatter, clearer position chips
- **Approved by:** Christopher ("go, hot patch it")
- **Commands:** `~/fleet/bin/twr-lab-hotpatch.sh session/draftroom-header-1129`
- **Took:** 13:02 → done 13:07 (5 min)
- **Checks after:** status OK; after the upgrade only backup-pause 503s and /other 404s.
  Noted: the player card's reads log `value.read` 409 and 400 "league action is not available here"
  on the Lab (seen before this patch with the drawer too); the card shows "Not available" for those
- **What broke:** nothing
- **Rollback needed:** no
- **Next time:** a sed matched three CSS lines instead of one; check `git diff` of shared CSS before commit

### 2026-11-29 12:29 · lab · hot patch

- **From → to:** v114 6cb01e59a → v115 4c6d5f877 (session/draftroom-header-1129)
- **Why:** Christopher on stream: Sort did nothing (server ranked with season 0, ranks empty), position
  chips must follow the league's lineup.positions setting, queue drag felt slow (waited on each save);
  plus option C from the pick+confirm mock (staged-pick bar, scouting card, hold to draft)
- **Approved by:** Christopher ("hot patch everything now")
- **Commands:** `~/fleet/bin/twr-lab-hotpatch.sh session/draftroom-header-1129`
- **Took:** 12:29 → done 12:35 (6 min)
- **Checks after:** status OK; no ERRORs after the upgrade other than backup-pause 503s
- **What broke:** first push refused by check-source-branches (a new `native ?` fork); reordered the
  condition, no behaviour change
- **Rollback needed:** no
- **Next time:** render-check with a sample-data harness before patching (done this time)

### 2026-11-29 12:03 · lab · hot patch

- **From → to:** v113 367af2a5c → v114 6cb01e59a (session/draftroom-header-1129)
- **Why:** queue showed bare ids, no NFL info; board rows could not be dragged into the queue
- **Approved by:** Lab, no OK needed; requested by Christopher on stream
- **Commands:** `~/fleet/bin/twr-lab-hotpatch.sh session/draftroom-header-1129`
- **Took:** 12:03 → done 12:08 (5 min)
- **Checks after:** status OK after backups caught up
- **What broke:** sent without warning Christopher; the restart's ~3 min pause refused the wall's
  NFL games read at 12:05 during live games. **Next time:** warn and wait for his go before every patch.
- **Rollback needed:** no

### 2026-11-29 11:43 · lab · hot patch

- **From → to:** v112 a6d4a396e → v113 367af2a5c (branch session/draftroom-header-1129, stacked on v112)
- **Why:** Christopher's live request (screenshot 11:38): move the Player board chips and Sort into the
  empty panel header; Sort did nothing (Name returned the server order). Also: search box, rank column,
  chips light up when selected (they passed `selected`, the CSS reads `aria-pressed` from `active`).
- **Approved by:** Lab, no OK needed; requested by Christopher on stream
- **Commands:** `~/fleet/bin/twr-lab-hotpatch.sh session/draftroom-header-1129`
- **Took:** 11:43 → installed 11:44, backups current 11:49 (6 min)
- **Checks after:** status OK except football reference backup catching up (known after restarts);
  new strings served in WarRoomNative chunk; only ERRORs after upgrade were 503s at 11:46 during the
  backup pause
- **What broke:** nothing
- **Rollback needed:** no
- **Next time:** hot-patch script ran clean in one try; no core.bare flip this time

### 2026-11-29 11:02 · lab · hot patch

- **From → to:** v111 8760cf245 → v112 a6d4a396e (branch session/draftroom-board-1129)
- **Why:** Christopher's live draft-room requests (screenshot 10:46): collapse clock and board, My
  picks filter, position filter, Season/Dynasty sort, resizable panels
- **Approved by:** Lab, no OK needed; requested by Christopher on stream
- **Commands:** `REF=origin/session/draftroom-board-1129 twr-lab-release-ref.sh 112 <111.targets.json> <run>`
  under the autorelease lock; state updated by hand to v112. Run dir `~/fleet/runs/labrel-v112-hotpatch-1129/`
- **Took:** try 1 failed 11:00 (core.bare); try 2 11:01 → installed 11:02, healthy 11:06
- **Checks after:** status OK (football reference backup catching up), new strings served, no draft.read errors
- **What broke:** core.bare=true flipped on the main clone and killed try 1 (nothing reached the Lab)
- **Rollback needed:** no
- **Next time:** `twr-lab-hotpatch.sh` now wraps the steps and resets core.bare; find the flip's root cause
