# Line-budget reasons — `session/twr-p2-s3-bench-safety-net`

Stage 3 adds the measuring rig, safety-net tests, and unreached-function ratchet coverage for orphan packages (`3a`–`3f`, `S2-3`, `S2-4`). No production Go or frontend source code is added (`go-prod` stays at `141,255` and `frontend-src` stays at `68,207`).

- `other`: AST walker in `scripts/check-unreached.sh` (`S2-3`) so growth inside the 18 orphan packages fails CI.
- `docs`: expanded `docs/architecture/unreached-baseline.txt` locking every declared function inside orphan packages (`S2-3`), plus this reason file.
- `go-test`: `S2-4` live guards, `3a` repaired `leaguebench` suite, `3b` live-path benchmarks, `3c` E2E test harness, `3d` multi-owner SSE isolation test, `3e` `playerid` unit tests, and `3f` distinct-week `results.read` profiling harness.
- `frontend-tests`: `3c` full-path real React-to-server E2E test (`frontend/src/app/shell/fullPath.test.tsx`).
