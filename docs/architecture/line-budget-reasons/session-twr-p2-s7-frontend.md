# Stage 7 line-budget reason (`session/twr-p2-s7-frontend`)

Overall branch diff removes **4,308 net lines** across 184 files (`+2,916 / -7,224`).

Only two non-code areas grew slightly for `S2-7` (correcting stale desktop helper-confirm docs per Christopher's ruling):

- `docs` (`57,067 → 57,077`, **+10**): `docs/backend/Desktop_Native_Access.md` (`50 lines changed`: +30 / -20) adds a historical reference note and documents the live `/v1/auth/agent-token`, `/v1/auth/agent-token/revoke`, and `/v1/native/confirm` endpoints with no PWA `twrc1.` confirm screen. `docs/ui/v3/V3-STUB-PLAN.md` (`118 lines changed`) is net `0`.
- `other` (`22,384 → 22,388`, **+4**): `cmd/twr/README.md` (`31 lines changed`: +19 / -12) replaces the retired Wails desktop **AI helpers** walkthrough with the live human-session endpoint flow.
