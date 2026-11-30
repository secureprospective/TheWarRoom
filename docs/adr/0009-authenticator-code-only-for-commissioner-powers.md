# A fresh authenticator code is asked only for commissioner powers

Status: Accepted (Christopher, 2026-11-30); build in progress
Date: 2026-11-30

**In plain words:** A commissioner who has set up an authenticator app types a fresh code only when they use
a commissioner power (change a rule, undo, seat someone). Looking at the league and acting as an owner of
their own team (draft room, bids, lineups) needs only their sign-in, like every other owner.

## Context

Commissioners and co-commissioners with a confirmed authenticator carry a recent-auth proof that lasts 5
minutes (`accounts.RecentAuthLifetime`). Until now every league request they made, reads included, checked
that proof (`accountAdmission.Admit` → `TOTPService.CheckPrivileged`, `internal/serverhttp/hosted.go`).
Found on the Lab 11-30 during the auction build: 5 minutes after sign-in the commissioner's own draft room
stopped loading ("Your commissioner access needs a fresh authenticator code. Sign out, then sign in again
with a new code."). On draft day that locks the commissioner out of their own team mid-auction.

## Decision

The proof gates commissioner powers, not membership. A request needs it only when the same person would be
refused without their commissioner or co-commissioner role:

- **Reads:** no proof for reads that return the same thing to every member. Reads that show a commissioner
  more than an owner (for example `commish.ledger.read`) keep the proof. The list is kept in code beside the
  admission rule, with a test.
- **Owner actions:** no proof for actions the person may take as the seated owner (or caretaker) of the
  franchise acted on: draft picks, auction nominations and bids, autodraft, queue, lineup, and the other
  own-franchise commands.
- **Everything else** a commissioner does keeps the 5-minute proof.

## Considered options

- **Ask for the code in place** (a code box instead of sign-out): keeps a code every 5 minutes mid-draft.
- **Longer proof window** (hours): weaker protection for the powers that need it.
- **Leave it**: owners who are commissioners lose their own team's screens every 5 minutes.

## Consequences

- A stolen commissioner session without the authenticator can see what any owner sees and act for that
  person's own team, as a stolen owner session can today; it still cannot use commissioner powers.
- The admission rule must decide "commissioner power or not" from the same authorization the command uses,
  never from the role string a check returns (a commissioner's checks report "commissioner" for owner
  actions too).

## Built 2026-11-30 (and what is left)

- `commissionerPower` in `internal/serverhttp/hosted.go` decides when the proof is needed; the reads that
  keep it are listed in `commissionerReading` (from a code inventory of every hosted read); the own-team
  commands come from `commissioner.OwnerActionFranchise`. Test:
  `internal/serverhttp/commissioner_power_internal_test.go`.
- Review 11-30 (second model, told to assume it wrong) found a hole, fixed the same day: a backdated cut or
  reserve on the commissioner's own team is upgraded to commissioner authority later in the write, so any
  change dated other than "now" keeps the proof. Also from the review: commish.* readings keep the proof by
  default unless listed as the same for everyone, and setting your own team's direction is an owner action.
- **Left:** the live-update stream (`/v1/native/invalidations`) is still opened through the commissioner
  ledger reading, so a commissioner's stream stops when the code lapses. Until it gets an owner-view path,
  the draft room re-reads itself every 5 seconds during an open auction (`AUCTION_LOOK_MS`), so bids still
  show. The stream itself sends no league data, only "something changed".
