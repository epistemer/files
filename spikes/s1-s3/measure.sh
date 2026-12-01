#!/bin/bash
# Binary size and cold build time of each client, each built alone: a temporary
# module holding only that client's files and a main that calls Put.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
out=$(mktemp -d)
build() { # name files... ; main body in $MAIN
  name=$1; shift
  d=$out/$name; mkdir -p "$d"
  for f in "$@"; do cp "$here/$f" "$d/"; done
  printf 'module m/%s\n\ngo 1.27.4\n' "$name" > "$d/go.mod"
  printf 'package main\n\nimport (\n\t"context"\n\t"net/http"\n\t"strings"\n)\n\nfunc main() {\n\t_ = http.DefaultClient\n\t_ = strings.NewReader\n\t_ = context.Background\n\t%s\n}\n' "$MAIN" > "$d/main.go"
  sed -i 's/^package s3spike/package main/' "$d"/*.go
  (cd "$d" && GOFLAGS=-mod=mod go mod tidy >/dev/null 2>&1)
  cache=$(mktemp -d)
  start=$(date +%s.%N)
  (cd "$d" && GOCACHE=$cache go build -trimpath -ldflags="-s -w" -o bin . )
  end=$(date +%s.%N)
  printf '%-10s %10d bytes   cold build %.0f s\n' "$name" "$(stat -c %s "$d/bin")" "$(echo "$end - $start" | bc)"
  rm -rf "$cache"
}
MAIN='c := &Small{Endpoint: "http://x", Bucket: "b", Region: "r", AccessKey: "a", SecretKey: "s", HTTP: http.DefaultClient}; _ = c.Put(context.Background(), "k", "t", "n", strings.NewReader("x"), 1)' build small clients.go small.go
MAIN='c := NewAWS("http://x", "b", "r", "a", "s", http.DefaultClient, true, 5<<20, 1); _ = c.Put(context.Background(), "k", "t", "n", strings.NewReader("x"), 1)' build aws clients.go aws.go
MAIN='c, _ := NewCloud("http://x", "b", "r", "a", "s", http.DefaultClient, true, 1); _ = c.Put(context.Background(), "k", "t", "n", strings.NewReader("x"), 1)' build gocloud clients.go gocloud.go code.go
rm -rf "$out"
