# Line Budget Reason — `session/twr-p2-s8-closeout`

Stage 8 closeout resolves every carry-forward row from Stages 3, 5, 6, and 7 (`S3-7`, `S3-8`, `S5-2`–`S5-7`, `S6-8`–`S6-11`, `S7-1`–`S7-4`, `guards_test` + `ci-shard`, `ReplaceDraftQueue` `tx.PrepareContext`, `MinimumSalary` cross-references, and stale architecture map fixes). Exact deltas vs `origin/main` (`f645caeb`):

- **`go-prod` (`+108`):**
  - `internal/flight/flight.go` (`+104`, new shared in-flight coalescing package replacing duplicated logic in `internal/store/history/reading_flight.go` `-84` and `internal/serverhttp/invalidations.go` net `+3`).
  - `cmd/twr-server` (`+55`): `hosted.go` (`+30`, `startHostedBackgroundWith` testability split for `S6-10`), `league_files.go` (`+25`, bounded `fenceTargets` re-check in `fence` for `S6-8`).
  - `internal/commissioner` (`+17`): `replay_cache.go` (`+17`, `sync.OnceValues`/`sync.OnceValue` over cloned slices so panics never poison cache for `S5-6`), `draft_pick.go` (`0`, shared `validateDraftPickInput`), `draft_room.go` (`0`, comment placement).
  - `internal/ingestion` (`+5`): `extcsv.go` (`+7`, `checkHeader` parameter on `ScanCSV`), `crosswalk/fetcher.go` (`-2`).
  - `internal/engine/bid/points.go` (`+1`) and `internal/nativecheck/bids.go` (`+1`): cross-referencing `MinimumSalary` doc comments.
  - `internal/store/personal/store.go` (`+5`, `tx.PrepareContext` in `ReplaceDraftQueue`, `-73.14%` on 200 players), `internal/serverstatus/source.go` (`0`, N-of-M wording), `internal/store/accounts/store.go` (`0`, `FenceScope` comment), `cmd/twr/main.go` (`0`, `POST /v1/native/confirm` wording).
- **`go-test` (`+423`):** regression and race tests for `S7-2` (`cmd/twr/main_test.go +18`), `guards_test.go` (`+5`), `S3-8` (`+3` net across moved test), `S5-3` (`internal/flight/flight_test.go +141`, `history` test helpers `-8`), `S5-2`/`S5-4`/`S5-5` (`invalidation_poll_test.go +110`), `S5-6` (`replay_cache_test.go +20`), `S5-7` (`crosswalk/guards_test.go +9`), `S6-8` (`league_files_test.go +71`), `S6-9` (`accounts/store_test.go +36`), `S6-10` (`routine_checks_test.go +17`), `S6-11` (`serverstatus/source_test.go +1`).
- **`frontend-tests` (`+34`):** `LeagueTab.test.tsx` (`+62`, `S7-3`), `ControlRoomV3.test.tsx` (`+18`, `S7-1`), `useRead.test.tsx` (`-46`, `S7-4`). (`frontend-src` shrank `-9` net and stays below budget.)
- **`docs` (`+4`):** stale architecture map refreshes (`frontend-reads.md`, `hq-wire.md`, `placement.tsv` `+1`, `storage-recovery-identity.md` `+3`, `SYSTEM_MAP.md` `0`).
