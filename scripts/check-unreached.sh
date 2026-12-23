#!/usr/bin/env bash
# check-unreached.sh — ratchet on unreached Go functions and orphan packages.
# Lists every orphan package (not imported by any main under default or named build tags)
# and every unreached function reported by deadcode (without line/col numbers so unrelated
# edits never break CI). Fails if any entry is added beyond docs/architecture/unreached-baseline.txt.
# `--write` creates the baseline or tightens it downward; it refuses to add new entries.
set -euo pipefail
export LC_ALL=C
cd "$(dirname "$0")/.."

base=docs/architecture/unreached-baseline.txt
write=0
if [[ ${1:-} == --write ]]; then
  write=1
elif [[ $# -gt 0 ]]; then
  echo "usage: $0 [--write]" >&2
  exit 2
fi

mod=$(go list -m)
mapfile -t mains < <(go list -f '{{if eq .Name "main"}}{{.ImportPath}}{{end}}' ./...)
if (( ${#mains[@]} == 0 )); then
  echo "check-unreached: no main packages found" >&2
  exit 1
fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

# 1. Orphan packages across default and named build tags.
go list ./... | LC_ALL=C sort -u > "$tmp/all_pkgs"
{
  go list -deps "${mains[@]}"
  for tag in leaguebench practice labpprof valueboard; do
    go list -tags "$tag" -deps "${mains[@]}" 2>/dev/null || true
  done
} | grep "^${mod}" | LC_ALL=C sort -u > "$tmp/reached_pkgs"

comm -23 "$tmp/all_pkgs" "$tmp/reached_pkgs" | awk '{ printf "orphan\t%s\n", $0 }' > "$tmp/now"

# 2. Unreached functions inside reached packages via deadcode.
if command -v deadcode >/dev/null 2>&1; then
  deadcode -test=false "${mains[@]}" > "$tmp/deadcode"
else
  GOFLAGS="" go run golang.org/x/tools/cmd/deadcode@v0.54.0 -test=false "${mains[@]}" > "$tmp/deadcode"
fi
awk -F': unreachable func: ' 'NF == 2 { split($1, a, ":"); printf "func\t%s\t%s\n", a[1], $2 }' "$tmp/deadcode" >> "$tmp/now"
LC_ALL=C sort -u "$tmp/now" -o "$tmp/now"

if (( write )) && [[ ! -f $base ]]; then
  {
    echo "# unreached-baseline.txt — orphan packages and unreached Go functions (ratchet: only goes down)."
    echo "# Written by scripts/check-unreached.sh --write. Do not add entries to silence a failure."
    cat "$tmp/now"
  } > "$base"
  echo "check-unreached: wrote $base ($(wc -l < "$tmp/now") entries)"
  exit 0
fi

if [[ ! -f $base ]]; then
  echo "check-unreached: missing baseline $base; run $0 --write" >&2
  exit 1
fi

grep -vE '^(#|$)' "$base" | LC_ALL=C sort -u > "$tmp/base"
comm -13 "$tmp/base" "$tmp/now" > "$tmp/added"
comm -23 "$tmp/base" "$tmp/now" > "$tmp/removed"

if [[ -s $tmp/added ]]; then
  echo "check-unreached: new unreached code beyond $base:" >&2
  cat "$tmp/added" >&2
  if (( write )); then
    echo "check-unreached: refusing to raise baseline" >&2
  fi
  exit 1
fi

if (( write )); then
  {
    echo "# unreached-baseline.txt — orphan packages and unreached Go functions (ratchet: only goes down)."
    echo "# Written by scripts/check-unreached.sh --write. Do not add entries to silence a failure."
    cat "$tmp/now"
  } > "$base"
  echo "check-unreached: tightened $base ($(wc -l < "$tmp/now") entries)"
  exit 0
fi

if [[ -s $tmp/removed ]]; then
  n_rm=$(wc -l < "$tmp/removed")
  echo "check-unreached: $n_rm baseline entries are now gone; lock them in with: $0 --write"
fi

n_orphan=$(grep -c '^orphan	' "$tmp/now" || true)
n_func=$(grep -c '^func	' "$tmp/now" || true)
echo "check-unreached: at or under baseline ($n_func unreached funcs, $n_orphan orphan pkgs)"
