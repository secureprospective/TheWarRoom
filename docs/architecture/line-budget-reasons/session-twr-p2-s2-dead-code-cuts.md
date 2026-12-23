Stage 2 (`2d`) adds the under-1m unreached function and orphan package ratchet:
- `scripts/check-unreached.sh` (+95 lines in `other`)
- `docs/architecture/unreached-baseline.txt` (+419 lines in `docs`: 399 unreached funcs + 18 orphan pkgs + 2 header lines)
- This reason file (+6 lines in `docs`)

Commit `67e78303` ran `--write` before staging those two new files. Across Stage 2 overall, `go-prod` dropped by ~10,944 lines and `go-test` by ~6,059 lines (net ~-16.7k lines).
