package serverhttp_test

import (
	"bufio"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/accounts"
	"github.com/secureprospective/TheWarRoom/internal/commissioner"
	"github.com/secureprospective/TheWarRoom/internal/serverhttp"
)

// BenchmarkLiveInvalidationFanOut32x2 measures end-to-end live-update fan-out latency and
// allocations across 32 seated owners with 2 device SSE streams each (64 concurrent streams).
//
// Call path: cmd/twr-server (hostedServices -> Hosted.Handler) ->
// serverhttp.Hosted.invalidationHandler -> streamRecipientInvalidations ->
// invalidationPoll.changed -> leagueservice.Service.TargetCommissionerLedger.
func BenchmarkLiveInvalidationFanOut32x2(b *testing.B) {
	const (
		ownerCount   = 32
		devicesPer   = 2
		totalStreams = ownerCount * devicesPer
	)
	f := newHostedFixture(b, true)
	ctx := b.Context()

	// Reuse the bootstrapped commissioner's password hash so setup inserts 29 accounts and
	// 64 sessions directly into the store without 64 argon2 hashes.
	baseCred, err := f.accounts.Credential(ctx, "commissioner")
	if err != nil {
		b.Fatal(err)
	}
	creds := make([]accounts.Credential, 0, ownerCount)
	for _, name := range []string{"commissioner", "owner", "partner"} {
		cred, err := f.accounts.Credential(ctx, name)
		if err != nil {
			b.Fatal(err)
		}
		creds = append(creds, cred)
	}
	headEvents, err := f.history.Events(ctx, "native.hosted", commissioner.Stream, 0)
	if err != nil {
		b.Fatal(err)
	}
	expected := int64(len(headEvents))
	for i := 4; i <= ownerCount; i++ {
		franchise := fmt.Sprintf("franchise.%02d", i)
		cred := accounts.Credential{
			Account: accounts.Account{
				ID:       fmt.Sprintf("00000000-0000-4000-8000-%012d", i),
				Username: fmt.Sprintf("bench%02d", i),
			},
			PasswordHash: baseCred.PasswordHash,
		}
		if err := f.accounts.Insert(ctx, cred, false); err != nil {
			b.Fatal(err)
		}
		principal, err := cred.Principal()
		if err != nil {
			b.Fatal(err)
		}
		cmd := commissioner.RawCommand{
			League:     "native.hosted",
			Command:    "commish.seat.replace",
			Args:       commissioner.RawArgs{People: &commissioner.RawPeople{Franchise: franchise, Principal: string(principal)}},
			Expected:   expected,
			Request:    fmt.Sprintf("bench.seat.%02d", i),
			Reason:     "Seat benchmark owner",
			Effective:  "now",
			Visibility: "league",
		}
		if _, err := f.history.ExecuteCommissioner(ctx, cmd, f.principal, nil); err != nil {
			b.Fatal(err)
		}
		expected++
		creds = append(creds, cred)
	}

	client := f.server.Client()
	b.Cleanup(client.CloseIdleConnections)

	streams := make([]<-chan string, 0, totalStreams)
	for idx, cred := range creds {
		for dev := 1; dev <= devicesPer; dev++ {
			var secret [32]byte
			if _, err := rand.Read(secret[:]); err != nil {
				b.Fatal(err)
			}
			bearer := base64.RawURLEncoding.EncodeToString(secret[:])
			sum := sha256.Sum256([]byte(bearer))
			digest := hex.EncodeToString(sum[:])
			if _, err := f.accounts.CreateSession(ctx, cred, digest, fmt.Sprintf("bench-%02d-d%d", idx+1, dev)); err != nil {
				b.Fatal(err)
			}
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.server.URL+serverhttp.InvalidationPath, nil)
			if err != nil {
				b.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer "+bearer)
			req.Header.Set("X-TWR-League", "native.hosted")
			req.Header.Set("X-TWR-Invalidation", "2")
			resp, err := client.Do(req)
			if err != nil {
				b.Fatal(err)
			}
			if resp.StatusCode != http.StatusOK {
				_ = resp.Body.Close()
				b.Fatalf("stream %d dev %d status=%d", idx+1, dev, resp.StatusCode)
			}
			b.Cleanup(func() { _ = resp.Body.Close() })
			ch := make(chan string, 16)
			go func(r *http.Response, out chan<- string) {
				defer close(out)
				scanner := bufio.NewScanner(r.Body)
				frame := ""
				for scanner.Scan() {
					line := scanner.Text()
					frame += line + "\n"
					if line == "" {
						out <- frame
						frame = ""
					}
				}
			}(resp, ch)
			streams = append(streams, ch)
		}
	}

	// Drain all 64 initial frames before starting the benchmark timer.
	for i, ch := range streams {
		select {
		case frame, ok := <-ch:
			if !ok || !strings.Contains(frame, "event: invalidate") {
				b.Fatalf("stream %d bad initial frame: ok=%v frame=%q", i, ok, frame)
			}
		case <-time.After(5 * time.Second):
			b.Fatalf("stream %d timed out waiting for initial frame", i)
		}
	}

	iter := 0
	b.ReportAllocs()
	for b.Loop() {
		iter++
		cmd := commissioner.RawCommand{
			League:     "native.hosted",
			Command:    commissioner.NotePost,
			Args:       commissioner.RawArgs{Note: &commissioner.RawNote{Text: fmt.Sprintf("bench note %d", iter)}},
			Expected:   expected,
			Request:    fmt.Sprintf("bench.note.%d", iter),
			Reason:     "Measure 32x2 SSE fan-out",
			Effective:  "now",
			Visibility: "league",
		}
		if _, err := f.history.ExecuteCommissioner(ctx, cmd, f.principal, nil); err != nil {
			b.Fatal(err)
		}
		expected++
		for i, ch := range streams {
			deadline := time.After(60 * time.Second)
		waitFrame:
			for {
				select {
				case frame, ok := <-ch:
					if !ok {
						b.Fatalf("iter %d stream %d closed", iter, i)
					}
					if frame == ": keepalive\n\n" {
						continue
					}
					if !strings.Contains(frame, "event: invalidate") {
						b.Fatalf("iter %d stream %d bad frame: %q", iter, i, frame)
					}
					break waitFrame
				case <-deadline:
					b.Fatalf("iter %d stream %d timed out waiting for invalidation", iter, i)
				}
			}
		}
	}
}
