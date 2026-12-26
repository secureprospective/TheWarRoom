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
    go list -tags "$tag" -deps "${mains[@]}"
  done
} | grep "^${mod}" | LC_ALL=C sort -u > "$tmp/reached_pkgs"

comm -23 "$tmp/all_pkgs" "$tmp/reached_pkgs" > "$tmp/orphan_pkgs"
awk '{ printf "orphan\t%s\n", $0 }' "$tmp/orphan_pkgs" > "$tmp/now"

# 1b. Declared functions inside orphan packages so unreached code cannot grow unseen inside them.
if [[ -s $tmp/orphan_pkgs ]]; then
  cat > "$tmp/orphan_funcs.go" <<'EOF'
package main

import (
	"bufio"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
)

func baseIdent(expr ast.Expr) string {
	switch t := expr.(type) {
	case *ast.Ident:
		return t.Name
	case *ast.IndexExpr:
		return baseIdent(t.X)
	case *ast.IndexListExpr:
		return baseIdent(t.X)
	default:
		return fmt.Sprintf("%T", expr)
	}
}

func funcName(decl *ast.FuncDecl) string {
	if decl.Recv == nil || len(decl.Recv.List) == 0 {
		return decl.Name.Name
	}
	recv := decl.Recv.List[0].Type
	if star, ok := recv.(*ast.StarExpr); ok {
		return fmt.Sprintf("(*%s).%s", baseIdent(star.X), decl.Name.Name)
	}
	return fmt.Sprintf("(%s).%s", baseIdent(recv), decl.Name.Name)
}

func main() {
	root, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fset := token.NewFileSet()
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		parts := strings.SplitN(sc.Text(), "\t", 2)
		if len(parts) != 2 || strings.TrimSpace(parts[1]) == "" {
			continue
		}
		dir := parts[0]
		for _, name := range strings.Fields(parts[1]) {
			full := filepath.Join(dir, name)
			rel, err := filepath.Rel(root, full)
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			f, err := parser.ParseFile(fset, full, nil, 0)
			if err != nil {
				fmt.Fprintf(os.Stderr, "parse %s: %v\n", rel, err)
				os.Exit(1)
			}
			rel = filepath.ToSlash(rel)
			for _, d := range f.Decls {
				if fn, ok := d.(*ast.FuncDecl); ok {
					fmt.Printf("func\t%s\t%s\n", rel, funcName(fn))
				}
			}
		}
	}
	if err := sc.Err(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
EOF
  mapfile -t orphan_list < "$tmp/orphan_pkgs"
  go list -f '{{.Dir}}	{{join .GoFiles " "}} {{join .IgnoredGoFiles " "}}' "${orphan_list[@]}" | GOFLAGS="" go run "$tmp/orphan_funcs.go" >> "$tmp/now"
fi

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
