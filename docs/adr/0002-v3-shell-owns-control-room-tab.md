# Desktop v3 shell owns Control Room tab state

Status: Retired 2026-11-22 (a screen-wiring detail, not a lasting decision; the code and its tests carry it)
Date: 2026-11-20

In the v3 shell (`V3Shell.tsx`), the outer frame owns the active Control Room tab (`crTab`) and passes `tab` and `setTab` down into `ControlRoomV3`, which syncs its `useHostedControlRoom` hook (`frontend/src/app/commissioner/useHostedControlRoom.ts`, re-exported by `HostedControlRoom.tsx`) to follow the shell while propagating room-initiated jumps back up to `setTab`. The v3 frame renders tab controls in two shell-owned regions—`.ws-tabs` and `.rail .leaf`—and `ControlRoomV3` no longer imports `HostedControlRoomBody`.

## Considered Options

- **Let `useHostedControlRoom` own tab state internally (as legacy `HostedControlRoom.tsx` did)**: Rejected because `HostedControlRoom` drew its own `.ws-tabs` inside the work area and had no left-rail leaf buttons; in v3, the rail and workspace header live in the shell above `<Suspense>` and must read and switch `crTab` directly.
- **Make `ControlRoomV3` purely controlled and remove `c.tab` from `useHostedControlRoom`**: Rejected because internal room actions (`openTool`, situation routing) switch tabs when opening a tool tray, and existing `HostedControlRoom` tests and fallback bodies rely on `useHostedControlRoom`'s `c.tab` and `c.navigateTo`.

## Consequences

- Tab state stays synchronized between the outer shell navigation and internal Control Room tool jumps during incremental v3 migration.
- Unported tabs originally fell back to `HostedControlRoomBody` without rewriting `useHostedControlRoom`; `ControlRoomV3` no longer imports `HostedControlRoomBody`.
