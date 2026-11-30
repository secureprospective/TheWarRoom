# Auction draft and hybrid auction/snake draft

Status: DRAFT for Christopher's approval (2026-11-29). Rulings: `docs/reset/REHEARSAL-SEASON-1122.md` ruling 12.

## What the owner sees

**Before the draft.** The commissioner picks the draft style in the league's settings: snake (today),
auction, or auction-then-snake. For auction-then-snake they also set how many players each team buys
at auction before the snake starts. Every setting stands alone and can be changed back.

**In the draft room (auction).**
1. The top bar shows whose turn it is to **nominate** and a nomination clock. On your turn you pick any
   available player from the board or your queue and put an opening bid on him.
2. That player goes **on the block**: big card in the middle with his name, the current high bid, who
   holds it, and a bid clock (default 30 seconds).
3. Anyone can bid. A bid must beat the high bid by at least the league's minimum raise. **Every bid resets
   the clock.** Quick buttons: +minimum, +5, +10, and a box for any amount.
4. When the clock runs out, the high bidder wins him. The pick reveal you already know shows
   "SOLD: Player to Team for $X", and he drops off the board onto that roster.
5. Your money is your **salary-cap room**. Next to your name you always see cap room, open roster spots,
   and the most you can bid right now (cap room minus the minimum salary for every spot you still must
   fill). A bid above that is refused with that sentence, before it is sent.
6. The winning bid is the player's salary. Contract length is the league's startup contract length
   (today one year); a longer-contract choice can come later.
7. Teams that are automatic, or owners with autodraft on, are bid for by the computer: it bids up to what
   it thinks the player is worth to that team (dynasty value scaled to cap room), never above the most
   it may bid, and nominates the best player left when it is its turn. An owner whose nomination clock
   runs out gets the computer's nomination.
8. Your queue still works: with autodraft on, the computer nominates from the top of your queue.

**Hybrid (auction first, then snake).** When every team has bought its auction quota (or cannot afford
another player), the room switches to the snake draft you used today for the rest of the roster, at the
lowest minimum salary. The bar says "Auction done. Snake rounds begin."

**The commissioner** can pause and resume, undo the last sale (like undo of a pick today), and end the
auction early (the rest goes to the snake, or for a pure auction, the computer fills at minimum salary).

## Existing code map: one draft app, types plug in (Christopher 11-29: no new app per draft type)

| Layer | Exists today | How auction / hybrid plugs in |
|---|---|---|
| Commissioner settings | `internal/leaguerules/draft.go` `DraftRules` (22 `draft.*` fields: pace `draft.mode` slow/live, clock, on-expire, startup rounds/order/pattern/years/salary/rookies, computer ranking). Settings screen `frontend/src/app/commissioner/HostedRules.tsx` + `RuleInput.tsx` draws every `draft.*` row from the server reading on its "Draft" board; edits go through the one rule-change command `rules.set` | Add fields to `DraftRules` + the catalogue only: `draft.startupMethod` (snake-order picks / auction / auction then picks), `draft.auctionPlayers`, `draft.bidClock`, `draft.nominationClock`. They appear on the Draft board with no new screen. Unset = today's picks, so no league changes |
| Draft engine (pure, no I/O) | `internal/engine/rookiedraft`: `setup.go` (rules → Setup), `startup.go` (`ResolveStartup`, first round, picks), `order.go`, `selection.go`, `acts.go`, `replay.go` | Auction phase is a new pure file beside these (nominate / bid / sale / replay), fed the same Setup. Hybrid = auction phase, then the existing pick phase starts with rosters already partly filled |
| Bid arithmetic and cap checks | `internal/engine/bid/points.go` (exact bid maths); `internal/commissioner/market/bid_cap.go`, `native_contract_cap.go`, `rosterAllowsContract` (cap + roster room) | Max bid and "can afford" reuse these; no second cap calculator |
| Draft commands and records | `internal/commissioner/draft_*.go` (wire, commands, pick, apply, autopick, autodraft, close, restore/undo, room reading, sides for twin pools) | `draft.nominate`, `draft.bid` join `draft_wire.go`/`draft_commands.go` like `draft.pick`; sale on clock expiry follows `draft_autopick.go`'s timed path; undo reuses draft restore |
| Clock and computer turns | `internal/store/history/draft_autopick.go` (due worker, queue first, then ranking), `leagueservice/due_worker.go` | Same worker records the sale when the bid clock runs out and makes computer nominations/bids |
| Draft room reading | `commissioner/draft_reading.go` / `draft_room.go` → `frontend/src/app/draftroom/draft.ts` parser | Reading gains the block (player, high bid, holder, clock), each team's cap room, spots and max bid, and the phase |
| Draft room UI | `frontend/src/app/v3/WarDraftV3.tsx` (board, queue, picks column, DraftStrip top bar, autodraft chip, reveal via `pickReveal.ts`), `draftroom/DraftClock.tsx`, `YourPick.tsx` | Same room. Changes by type only: the centre "your pick" area becomes the auction block + bid buttons; the strip shows nominator and bid clock; picks column shows "SOLD … $X"; team list shows cap room and max bid. Snake leagues see no change |

## What is reused

- Draft room, board, queue, pick reveal, top bar, autodraft switch, one-by-one reveal (v124 to v128).
- Cap and roster-room checks from free-agent bidding (`internal/commissioner/market`: bid cap, contract
  room), the minimum raise setting (`bids.minimumIncrement`), the dynasty ranking used by computer picks.
- The snake draft as-is for the second phase.

## What is new

- Draft settings: style (snake | auction | auction-then-snake), auction players per team, bid clock,
  nomination clock. Defaults leave existing leagues as snake: nothing changes for them.
- Commands: `draft.nominate`, `draft.bid` (owners, deputies as member actions); a sale is recorded by the
  due worker when the bid clock expires, exactly like a timed computer pick. Undo reuses draft undo.
- The computer bidder (a plain rule, not AI): max bid = value share of the remaining pool times the team's
  spendable room, capped by the most it may bid.
  As built (11-30, `rookiedraft/auction_computer.go`): a player's fair price is his share of the money the
  league still has to spend at auction, by his place in the league's computer ranking among the players
  left (weights 1/(30+rank)), rounded to the minimum raise, never below the minimum salary. The curve runs
  over every startup spot still to fill, bought or picked, so in auction then picks the picks' players take
  their share (Lab v141 without this: one auction player each, every one sold at the whole cap). Each computer
  team's limit is that price scaled by its money left against the average team still buying (so a team
  that spent big values the next player less), halved when its starting lineup already fills his position
  (depth), and capped by the most it may bid. First Lab run without these two (v135) let one team buy
  three top players for $102M of its $125M. Bidding is proxy style: the computer team that
  will pay most bids one raise past the next computer team (or the high bid), so 31 computer teams do not
  trade raises one at a time. The computer nominates at the minimum salary: the top of the team's queue,
  else the best player left. The ranking is the same one computer picks use (`draft.autopickRanking`). Tested for: never over cap, never leaves a team unable
  to fill its roster at minimum salary.
- Live updates: the room already refreshes on draft changes; bids are draft changes.

## Done looks like

1. A 32-team practice league on the Lab runs a full auction-then-snake draft with Christopher's team
   live and 31 computer teams, and every roster ends legal and under the cap.
2. A pure auction league does the same.
3. Every bid rule has a test that fails without it (minimum raise, clock reset, max bid, cap, roster
   room, nomination turn, timeout nomination, sale on expiry, undo of a sale).
4. Christopher drives it in the draft room on stream and it reads clearly.

## Open questions for later (not blocking the first build)

- Longer contracts bought at auction (salary x years like free agency).
- Slow (multi-day) auction as a setting: the free-agent bid engine already runs that way.
