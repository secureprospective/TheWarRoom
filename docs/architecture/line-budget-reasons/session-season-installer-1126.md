Season first-install adds POSIX sh bare-metal installer and undo scripts
(`deploy/season/season-install.sh`, `season-uninstall.sh`), offline unittest
coverage (`test_season_install.py`), rehearsal runbook (`REHEARSAL.md`), and
updated operator documentation (`README.md`) matching `season-swap.sh`. Growth
is in `other` (`deploy/season/`) only; no Go or frontend product scope added.

2026-11-29: Christopher ruled manual installs/patches/undos run any day on his go; the Saturday window is the automatic update's alone. Removed the clock guard from install/uninstall (net fewer lines) and moved the season-data.sh health probe to HTTPS.
