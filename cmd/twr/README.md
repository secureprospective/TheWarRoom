# twr

`twr` lets a person or an AI helper work a War Room league from a terminal. It
never signs in, never makes tokens, and never confirms a change on its own.

1. In The War Room, the retired Wails desktop **AI helpers** UI was removed, and
   the hosted PWA does not have a helper-minting screen. Instead, an authenticated
   commissioner human session (with a fresh authenticator code when TOTP is
   enabled) issues or revokes a helper token directly via
   `POST /v1/auth/agent-token` and `POST /v1/auth/agent-token/revoke`, choosing
   what it may do ("look and suggest" or "also record") and which franchise it
   acts for. The response supplies a connection line starting `twr1.` once. Only
   a human session can make or disconnect a helper.
2. On the helper's computer:

   ```
   twr connect --address https://league.example --league native.example
   ```

   Paste the connection line when asked. `twr` checks it against the league, then
   saves the secret in the computer's keychain (service `TheWarRoom.Agent`). Only
   the address, league and the helper's public ID go in `twr.json` in the user
   settings folder.

| Command | What it does |
|---|---|
| `twr ledger` | prints the league's recorded changes |
| `twr preview CHANGE.json` | shows what a change would do; records nothing |
| `twr execute CHANGE.json [--confirmation CODE]` | records a change; G2/G3 need the commissioner's code |
| `twr read COMMAND.read [SCOPE.json\|-]` | prints one read-only league answer as JSON (for example `twr read standings.read`); refuses any command whose name does not end in `.read` |
| `twr workflow COMMAND [--mode read|execute] [--json OBJECT | --file PATH|-]` | runs any league workflow command; defaults to read mode |
| `twr disconnect` | forgets the saved connection on this computer |
| `twr mcp` | serves `league_ledger`, `league_read`, `preview_change` and `execute_change` to an AI helper over MCP (stdio) |

`CHANGE.json` is one league change (`command`, `args`, `reason`, …); `-` reads it
from stdin. When `expected` is missing, `twr` reads the current revision first.

## Any command

Use `twr workflow` when a command has fields beyond the common read scope or change shape.
The server validates the command and authorization; the saved league always overrides `league`.
Arguments come from `--json` or a file (`-` reads stdin), and the reply's data is printed as JSON.

```
twr workflow draft.read --json '{"franchise":"franchise.01","season":2026}'
twr workflow draft.queue.set --mode execute --json '{"players":[]}'
```

The MCP tool `league_workflow` exposes the same command, mode and argument object.

Bigger changes (G2/G3): `twr preview` adds a `confirmRequest` line starting
`twrc1.`. The retired desktop **AI helpers → Confirm a helper's change** screen
was removed, and the hosted PWA does **not** have a `twrc1.` confirm screen.
Instead, an authenticated commissioner human session (with recent privileged
auth when TOTP is enabled) posts the exact command and `tokenId` directly to
`POST /v1/native/confirm` and hands back a five-minute code bound to that exact
change: `twr execute CHANGE.json --confirmation CODE` (sent in
`X-TWR-Human-Confirmation`). If the league changed in between, the code no
longer matches; preview again. Every call goes through `/v1/native/dispatch`,
the same hosted dispatch endpoint, so token scope, expiry and revocation are
checked by the server each time. A revoked token stops both the CLI and a
running `twr mcp` on the next call.

Tests: `go test -race ./cmd/twr` runs both against a throwaway HTTPS league.

## Moving a league

`league-export save` creates an encrypted local copy; `league-export check` verifies it
without importing or activating anything. This console operation needs the existing
league database and a private export key, not the saved HTTPS connection token. See
[`internal/leaguetransfer/README.md`](../../internal/leaguetransfer/README.md) for the
commands, key custody, pinned-evidence requirements and authority warnings.

## Authorization regression matrix

`release_matrix_test.go` sends every catalog mutation fixture through the real CLI
and SDK MCP tools to a disposable TLS hosted server. Both helper modes, two
leagues, undelegable commands and revoked retries must leave both histories
unchanged. The fixture inventory is checked against `NativeCommands` in
`internal/app/commissioner`; release evidence is in
`docs/build-handoffs/Release_Blocker_Matrix_2026-10.md`.

## Named league verbs

`twr --help` lists registry-generated mutation names, such as
`twr commish.rules.set CHANGE.json`. These use the same JSON file as `twr preview`
(the command name can be omitted). The default is preview; recording needs
`--mode execute` and, where required, `--confirmation CODE`. A file naming a different
action is refused. The existing `preview`, `execute`, `ledger` and helper/MCP verbs
remain available. These names do not grant access: the server still checks the token,
current permissions and human confirmation. Read-only workflows, held seed and the
special draft-pick door are not published as generic mutation verbs.
