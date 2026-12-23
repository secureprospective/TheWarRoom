# Frozen MFL reference boundary

MFL import and hosted "My MFL moves" remain supported. The old one-owner desktop
`internal/app/mflref/*`, `internal/mflref/whatif`, `internal/store/mflref/tradeplans`,
and `internal/store/rulebook` packages were removed (D1=A). No command submits a move to MFL.

## Owners and allowlists

- `boundary-mfl.tsv` lists exact reference packages, the composition seam, native
  closure roots and remaining direct import pairs. Each pair has its own reason.
  This is not a claim that mixed application adapters have native-only closure.
- `boundary-mfl-commands.tsv` freezes the 11 qualified local operations, their
  contracts/trades desktop facades, platform compatibility facade, and six migration
  operations. Generic platform readings are included to freeze that facade as a
  whole. Existing metadata such as `unset` and `both` is compatibility inventory,
  not permission to publish a remote command. Sending invitations is not exercised
  or authorized by this fence.
- Reference envelope/check/predicate and lineup policy stays under
  `internal/mflref/{envelope,lineup,bid}`; hosted move SQL stays under
  `internal/store/mflref/moves`; read-only mirror helpers stay under `internal/mflmirror/**`.
  The former `internal/app/mflref/*`, `internal/mflref/whatif`,
  `internal/store/mflref/tradeplans`, and `internal/store/rulebook` packages were removed.

`make boundary` rejects new reference packages, unreviewed commands, new direct
imports and native production paths reaching reference packages transitively.
The existing synthetic command, package and forbidden-import tests prove rejection.
Tests can use reference fixtures; production native roots cannot launder a reference
import through composition or legacy debt. The import graph excludes test files.

## Persistence and compatibility

Only code ownership changed. Table names, JSON keys, IDs, migration versions and
ordering are unchanged. State still owns the shared whatif database migration DDL.
No store imports another store. Literal old session/plan JSON survives close/reopen;
old stored lineup/trade intent names remain normalized on reading without rewriting
append-only rows. No public command alias was added or removed.

## Making an MFL fix

1. Fix the reference owner, preserve import and local-plan behavior, add a targeted
   regression test (including old-data reopen for persistence changes).
2. Run targeted race tests and `make boundary`. A new command/package/import pair
   needs explicit ownership review and a reason before updating its exact allowlist;
   do not add wildcard seams. Never refresh a composition fingerprint to hide policy.
3. Regenerate bindings if needed, verify freshness and frontend build, then commit
   with hooks. Keep MFL transport read-only and never invoke live writes.

## Honest remaining scope

`docs/architecture/boundary-mfl.tsv` currently lists **23** `fence` packages, **16** direct
`debt` pairs, **10** `native` roots, and **3** `seam` entries (after PR-F removed the 12 dead
desktop MFL reference packages; `internal/ingestion/researchfeeds` remains because
`cmd/twr-server/nfl_reference.go` uses it). Shared NFL sources stay shared. Shared bid
arithmetic stays in `internal/engine/bid` because transaction pricing uses its minimum-salary
function; native policy remains in `nativecheck`, not reference plan checks.
