package main

import (
	"io"
	"strings"
	"testing"
)

// #506 added sleeper-accuracy but never routed it, so on the Lab (12-01) it fell through to
// "explicit -fixture mode is required". It must reach its own flag check.
func TestSleeperAccuracyIsASubcommand(t *testing.T) {
	handled, err := subcommand(t.Context(), "sleeper-accuracy", nil, io.Discard)
	if !handled {
		t.Fatal("sleeper-accuracy is not routed")
	}
	if err == nil || !strings.Contains(err.Error(), "sleeper-accuracy needs -db or -status-socket") {
		t.Fatalf("want its own flag error, got %v", err)
	}
}
