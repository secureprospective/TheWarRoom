# Hot patch and upgrade log

Every Lab hot patch, every Season server install, upgrade or rollback, and every release hold gets
one entry here (CLAUDE.md, Environments, rules 7 and 8). Routine automatic Lab releases are recorded
in their own release folders and are not repeated here. Newest entry first. Times are Central.

The point is to learn the hot-patch and upgrade cadence on the Lab before it is used anywhere else.
So record what went wrong and what to change, not only what was done.

## Entry template

### YYYY-MM-DD HH:MM · lab | season · hot patch | install | upgrade | rollback | hold

- **From → to:** version and commit, or "none" for a first install
- **Why:**
- **Approved by:** Christopher (exact message or tracker card), or "Lab, no OK needed"
- **Commands:** the exact lines that were run
- **Took:** start to healthy, in minutes
- **Checks after:** health, leagues load, live screen, backups
- **What broke:** or "nothing"
- **Rollback needed:** no, or yes plus what was restored
- **Next time:** what to change in the process

## Entries

(Lab hot patches v112–v128 of 2026-11-29 are logged on branch `session/draftboard-stats-1129`.)

### 2026-11-29 20:19 · season · install

- **From → to:** none → v128 (8b56f93f3, bundle `twr-server-LAB-ONLY-r11-8b56f93f.tar.gz`,
  sha256 1626547614e7e68e9f32c89899321a64cc3f87674020f0e951354ed5e98cec95), the build on the Lab
- **Why:** practice first install of the Season server (handoff 11-29 §7)
- **Approved by:** Christopher ran it himself, 11-29 evening
- **Commands:** `sh deploy/season/season-install.sh --target root@192.168.1.162 --version v128 --bundle
  ~/fleet/runs/labrel-v128-hotpatch-11291955/release-v128/twr-server-LAB-ONLY-r11-8b56f93f.tar.gz
  --sha256 1626547614e7… --allow-lab-artifact --christopher-ok`
- **Took:** about 1 minute; health 404 over verified TLS (local-only, expected)
- **Checks after:** service `twr` started at boot level; `/opt/twr/current` → v128; keys 0600 twr,
  `/var/lib/twr` 0700 twr; live stats flowing (week 12); 49 GB disk and 3 GB memory free
- **What broke:** server logged "server clock is untrusted: host clock is not NTP synchronized" every
  second, so no timed work would run. Busybox ntpd keeps time but never marks the clock synchronized.
- **Rollback needed:** no
- **Next time:** installer now installs chrony and replaces ntpd (this branch, with test)

### 2026-11-29 20:27 · season · hot patch (time service)

- **From → to:** busybox ntpd → chrony; server unchanged (v128)
- **Why:** the clock-untrusted refusal above
- **Approved by:** Christopher, "go" (11-29 evening)
- **Commands:** `apk add chrony; rc-service ntpd stop; rc-update del ntpd default;
  rc-update add chronyd default; rc-service chronyd start`
- **Took:** under 1 minute; message stopped within about 1 minute of chrony starting
- **Checks after:** `chronyc tracking` Leap status Normal; no "untrusted" lines after 02:27:19 UTC
- **What broke:** nothing
- **Rollback needed:** no
- **Next time:** done by the installer from now on

### 2026-11-29 20:35 · season · rollback (uninstall test)

- **From → to:** v128 → none
- **Why:** practice the undo path (handoff 11-29 §7)
- **Approved by:** Christopher, "do the next steps"; purge: "A - do the commands yourself"
- **Commands:** `sh deploy/season/season-uninstall.sh --target root@192.168.1.162 --christopher-ok`, then
  `… --purge-data --christopher-ok`
- **Took:** under 1 minute each; undo verification OK both times
- **Checks after:** first run left `/var/lib/twr` and user `twr` (by design); purge removed both
- **What broke:** the plain uninstall cannot be followed by a reinstall: first install refuses an existing
  data folder or `twr` user. Practice data only, so it was purged.
- **Rollback needed:** no
- **Next time:** add a reinstall-onto-kept-data path (tracker card)

### 2026-11-29 20:41 · season · install (reinstall)

- **From → to:** none → v128 (same bundle and sha256 as 20:19), installer at 13fd59dff (chrony)
- **Why:** prove the fixed installer on a clean laptop
- **Approved by:** Christopher, "A - do the commands yourself"
- **Commands:** the 20:19 install command, unchanged
- **Took:** about 2 minutes; all 7 steps passed; health 404 over verified TLS (expected)
- **Checks after:** `chronyd` and `twr` started at boot level, ntpd gone; Leap status Normal; zero
  "untrusted" lines; only ERROR is the health probe's expected 404; live stats flowing (week 12)
- **What broke:** nothing
- **Rollback needed:** no
- **Next time:** nothing for the install itself
