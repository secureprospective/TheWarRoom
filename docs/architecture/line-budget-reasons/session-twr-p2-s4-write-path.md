# Line budget reason — `session/twr-p2-s4-write-path`

Stage 4 of the TheWarRoom review, speed, and debloat plan adds:
- Stage 3 Opus review rig/safety fixes (`S3-5`, `S3-6`, `S3-1`, `S3-4`): restored census `thick3` fixture (`legacyVolumes` + `TestBigLeagueVolumeModel`), real-size 7,500-event commit and startup benchmarks, drift-free `ResultsColdAfterWrite`, 1/2/4-team rule-reason boundary tests, and owner-authored private-lineup SSE isolation coverage.
- Write-path tests and proofs for `4a`–`4h` (`4e` dropped after interleaved A/B showed no measurable gain; roster restore invariant allowlist + rollback + `TWR_VERIFY_RESTORE_SKIP` check, `-race` cache concurrency tests for `4b`/`4c`/`4f`, `Record.Plain()` reflection tests, read-only shared-record checks for `4d`, `retriedReceipt` scan behavioral tests, `PreviewTrialAs` error test for `4g`, and `WorkflowPath` refusal-reason / existence-oracle tests plus S4-1/S4-2 close-time waiver seat tests for `4h`).

Production Go lines (`go-prod`) are kept net-neutral or smaller where possible.
