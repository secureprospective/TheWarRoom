package serverhttp_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/commissioner"
	"github.com/secureprospective/TheWarRoom/internal/governance"
	"github.com/secureprospective/TheWarRoom/internal/serverhttp"
)

func openV2(t *testing.T, f *hostedFixture, bearer string) <-chan string {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, f.server.URL+serverhttp.InvalidationPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+bearer)
	req.Header.Set("X-TWR-League", "native.hosted")
	req.Header.Set("X-TWR-Invalidation", "2")
	response, err := f.server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = response.Body.Close() })
	if response.StatusCode != 200 {
		t.Fatalf("v2 status: %d", response.StatusCode)
	}
	return streamEvents(response)
}

func nextV2(t *testing.T, events <-chan string) serverhttp.Invalidation {
	t.Helper()
	select {
	case frame := <-events:
		var message serverhttp.Invalidation
		data := strings.TrimSuffix(strings.TrimPrefix(frame, "event: invalidate\ndata: "), "\n\n")
		if err := json.Unmarshal([]byte(data), &message); err != nil {
			t.Fatalf("frame %q: %v", frame, err)
		}
		if message.Protocol != 2 || message.ServerEpoch == "" || message.League != "native.hosted" {
			t.Fatalf("v2: %+v", message)
		}
		return message
	case <-time.After(3 * time.Second):
		t.Fatal("missing v2 event")
	}
	return serverhttp.Invalidation{}
}

func TestSSEV2PublicPublicationAndPrivateVisibility(t *testing.T) {
	f := newHostedFixture(t)
	bearer := streamOwner(t, f)
	events := openV2(t, f, bearer)
	initial := nextV2(t, events)
	if len(initial.Topics) != 1 || initial.Topics[0].Kind != "league" {
		t.Fatalf("initial topics: %+v", initial)
	}
	appendPrivateRole(t, f)
	expectQuiet(t, events)
	f.publisher.PublishScores("native.hosted", 2026, 10)
	score := nextV2(t, events)
	if len(score.Topics) != 1 || score.Topics[0].Kind != "scores" || score.Topics[0].Week != 10 || score.Topics[0].Version != "1" {
		t.Fatalf("score topics: %+v", score)
	}
	appendStreamNote(t, f, "league")
	league := nextV2(t, events)
	if len(league.Topics) != 1 || league.Topics[0].Kind != "league" {
		t.Fatalf("view change moved public topics: %+v", league)
	}
}

func TestSSEV2LineupChangeBroadAuthorizedScope(t *testing.T) {
	f := newHostedFixture(t, true)
	bearer := f.login(t, "commissioner", "private-password")
	events := openV2(t, f, bearer)
	_ = nextV2(t, events)
	head, err := f.history.Events(t.Context(), "native.hosted", commissioner.Stream, 0)
	if err != nil {
		t.Fatal(err)
	}
	command := commissioner.RawCommand{League: "native.hosted", Command: commissioner.LineupSet,
		Args:     commissioner.RawArgs{Lineup: &commissioner.RawLineupChange{Season: 2026, Franchise: "franchise.01", Week: 1, Starters: []string{"0099"}}},
		Expected: int64(len(head)), Request: "lineup.v2", Effective: "now", Visibility: "private"}
	if _, err := f.history.ExecuteCommissioner(t.Context(), command, f.principal, nil); err != nil {
		t.Fatal(err)
	}
	message := nextV2(t, events)
	if len(message.Topics) != 1 || message.Topics[0].Kind != "league" {
		t.Fatalf("lineup broad hint: %+v", message)
	}
}

func TestHostedPublisherFeedsV2Subscriber(t *testing.T) {
	f := newHostedFixture(t)
	events := openV2(t, f, streamOwner(t, f))
	initial := nextV2(t, events)
	f.publisher.PublishScores("native.hosted", 2026, 11)
	got := nextV2(t, events)
	if got.ServerEpoch != initial.ServerEpoch || len(got.Topics) != 1 || got.Topics[0].Kind != "scores" || got.Topics[0].Week != 11 || got.Topics[0].Version != "1" {
		t.Fatalf("handler did not share publisher: %+v", got)
	}
}

func TestInvalidationIsolationMultiOwnerPrivateNeverWakesOthers(t *testing.T) {
	f := newHostedFixture(t, true)
	commishBearer := f.login(t, "commissioner", "private-password")
	ownerDev1 := f.login(t, "owner", "private-password")
	ownerDev2 := f.login(t, "owner", "private-password")
	partnerBearer := f.login(t, "partner", "private-password")

	commishStream := openV2(t, f, commishBearer)
	ownerStream1 := openV2(t, f, ownerDev1)
	ownerStream2 := openV2(t, f, ownerDev2)
	partnerStream := openV2(t, f, partnerBearer)

	// Step 1: drain initial v2 topic frames for all 4 streams.
	for _, s := range []<-chan string{commishStream, ownerStream1, ownerStream2, partnerStream} {
		init := nextV2(t, s)
		if len(init.Topics) != 1 || init.Topics[0].Kind != "league" {
			t.Fatalf("initial topics: %+v", init)
		}
	}

	// Step 2: private commissioner entry wakes commissioner only.
	head, err := f.history.Events(t.Context(), "native.hosted", commissioner.Stream, 0)
	if err != nil {
		t.Fatal(err)
	}
	privateRole := commissioner.RawCommand{
		League:     "native.hosted",
		Command:    "commish.role.grant",
		Args:       commissioner.RawArgs{People: &commissioner.RawPeople{Principal: "private.deputy", Role: governance.CoCommissioner}},
		Expected:   int64(len(head)),
		Reason:     "Assign private deputy",
		Request:    "private.role.isolation",
		Effective:  "now",
		Visibility: "private",
	}
	if _, err := f.history.ExecuteCommissioner(t.Context(), privateRole, f.principal, nil); err != nil {
		t.Fatal(err)
	}
	privNote := nextV2(t, commishStream)
	if len(privNote.Topics) != 1 || privNote.Topics[0].Kind != "league" {
		t.Fatalf("commissioner private role topics: %+v", privNote)
	}
	for _, s := range []<-chan string{ownerStream1, ownerStream2, partnerStream} {
		expectQuiet(t, s)
	}

	// Step 3: private lineup entry for franchise.01 wakes commissioner only.
	head, err = f.history.Events(t.Context(), "native.hosted", commissioner.Stream, 0)
	if err != nil {
		t.Fatal(err)
	}
	lineup := commissioner.RawCommand{
		League:  "native.hosted",
		Command: commissioner.LineupSet,
		Args: commissioner.RawArgs{Lineup: &commissioner.RawLineupChange{
			Season: 2026, Franchise: "franchise.01", Week: 1, Starters: []string{"0099"},
		}},
		Expected:   int64(len(head)),
		Request:    "lineup.isolation.v2",
		Effective:  "now",
		Visibility: "private",
	}
	if _, err := f.history.ExecuteCommissioner(t.Context(), lineup, f.principal, nil); err != nil {
		t.Fatal(err)
	}
	privLineup := nextV2(t, commishStream)
	if len(privLineup.Topics) != 1 || privLineup.Topics[0].Kind != "league" {
		t.Fatalf("commissioner private lineup topics: %+v", privLineup)
	}
	for _, s := range []<-chan string{ownerStream1, ownerStream2, partnerStream} {
		expectQuiet(t, s)
	}

	// Step 4: public league note wakes all 4 streams with no private data leaked.
	appendStreamNote(t, f, "league")
	for _, s := range []<-chan string{commishStream, ownerStream1, ownerStream2, partnerStream} {
		msg := nextV2(t, s)
		if len(msg.Topics) != 1 || msg.Topics[0].Kind != "league" {
			t.Fatalf("public league note topics: %+v", msg)
		}
	}

	// Step 5: public scores publish wakes all 4 streams with exact week-7 topic frame.
	f.publisher.PublishScores("native.hosted", 2026, 7)
	for _, s := range []<-chan string{commishStream, ownerStream1, ownerStream2, partnerStream} {
		score := nextV2(t, s)
		if len(score.Topics) != 1 || score.Topics[0].Kind != "scores" || score.Topics[0].Week != 7 || score.Topics[0].Version != "1" {
			t.Fatalf("public score topics: %+v", score)
		}
	}
}
