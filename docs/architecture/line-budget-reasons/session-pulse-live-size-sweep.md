The live size sweep (frontend/scripts/live-size-sweep.mjs, ~520 lines plus its test) is the Dec 6
rehearsal's track 10a tool: it screenshots the live wall, phone Live tab and scorebug at every Chrome DevTools
phone and tablet size and reports overflow, overlap and off-centre text automatically. It drives Chromium over
CDP directly, like csp-browser-check.mjs, so it adds no dependency. The other buckets moved with main.
