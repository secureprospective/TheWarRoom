package mflmirror

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/db"
)

// fakeMFL is a recorded-shape Source that counts calls by export; no live MFL is ever called.
type fakeMFL struct{ calls map[string]int }

func (f *fakeMFL) total() int {
	return f.calls["freeAgents"] + f.calls["players"] + f.calls["leagueData"]
}

func (f *fakeMFL) FetchFreeAgents(context.Context, string, int) ([]string, error) {
	f.calls["freeAgents"]++
	return []string{"0531", "13593"}, nil
}

func (f *fakeMFL) FetchPlayers(context.Context, string, int) ([]byte, error) {
	f.calls["players"]++
	return []byte(`[{"ID":"0531","Name":"Doe, John","Position":"WR","Team":"BUF"},{"ID":"13593","Name":"Roe, Rich","Position":"RB","Team":"FA"}]`), nil
}

func (f *fakeMFL) FetchLeagueData(context.Context, string, int) (LeagueData, error) {
	f.calls["leagueData"]++
	return LeagueData{Franchises: []Franchise{{ID: "0001", Name: "Alpha"}, {ID: "0002", Name: "Beta"}}}, nil
}

func (f *fakeMFL) Directory([]byte) (Directory, error) { return nil, nil }

func newTestStore(t *testing.T, clock *time.Time) *Store {
	t.Helper()
	pools, err := db.OpenScratch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pools.Close() })
	return NewStore(pools, func() time.Time { return *clock })
}

func TestMirrorRefreshThrottle(t *testing.T) {
	now := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
	store := newTestStore(t, &now)
	fake := &fakeMFL{calls: map[string]int{}}
	var f Source = fake
	ctx := context.Background()

	first, err := store.Refresh(ctx, f, "14432")
	if err != nil || !first.Fetched || len(first.Held.FreeAgents) != 2 || len(first.Held.PlayersJSON) == 0 {
		t.Fatalf("first refresh = %+v, %v", first, err)
	}
	calls := fake.total()
	if calls == 0 {
		t.Fatal("first refresh made no calls")
	}
	now = now.Add(4 * time.Minute)
	second, err := store.Refresh(ctx, f, "14432")
	if err != nil {
		t.Fatal(err)
	}
	if second.Fetched || fake.total() != calls {
		t.Fatalf("second refresh inside the window called MFL: fetched=%v calls %d -> %d", second.Fetched, calls, fake.total())
	}
	if second.Age != 4*time.Minute || len(second.Held.FreeAgents) != 2 {
		t.Fatalf("held copy age = %v, agents = %v", second.Age, second.Held.FreeAgents)
	}
	now = now.Add(2 * time.Minute)
	third, err := store.Refresh(ctx, f, "14432")
	if err != nil || !third.Fetched {
		t.Fatalf("refresh after the window = %+v, %v", third, err)
	}
}

func TestMirrorPlayersHeldForADay(t *testing.T) {
	now := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
	store := newTestStore(t, &now)
	fake := &fakeMFL{calls: map[string]int{}}
	ctx := context.Background()
	if _, err := store.Refresh(ctx, fake, "14432"); err != nil {
		t.Fatal(err)
	}
	now = now.Add(10 * time.Minute)
	if _, err := store.Refresh(ctx, fake, "14432"); err != nil {
		t.Fatal(err)
	}
	if fake.calls["players"] != 1 || fake.calls["freeAgents"] != 2 {
		t.Fatalf("exports = %v; players once, free agents twice expected", fake.calls)
	}
}

func TestMirrorTeamChoiceIsKeyedBySeatAndHeldList(t *testing.T) {
	now := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
	store := newTestStore(t, &now)
	ctx := context.Background()
	if err := store.SetTeam(ctx, "franchise.01", "14432", "0001"); err == nil {
		t.Fatal("team accepted before any list was held")
	}
	if _, err := store.Refresh(ctx, &fakeMFL{calls: map[string]int{}}, "14432"); err != nil {
		t.Fatal(err)
	}
	if err := store.SetTeam(ctx, "franchise.01", "14432", "9999"); err == nil {
		t.Fatal("team outside the held list accepted")
	}
	if err := store.SetTeam(ctx, "", "14432", "0001"); err == nil {
		t.Fatal("team saved without a seat")
	}
	if err := store.SetTeam(ctx, "franchise.01", "14432", "0002"); err != nil {
		t.Fatal(err)
	}
	if team, ok, err := store.Team(ctx, "franchise.01", "14432"); err != nil || !ok || team != "0002" {
		t.Fatalf("own team = %q %v %v", team, ok, err)
	}
	if _, ok, _ := store.Team(ctx, "franchise.02", "14432"); ok {
		t.Fatal("another seat read this seat's choice")
	}
	if _, ok, _ := store.Team(ctx, "franchise.01", "55555"); ok {
		t.Fatal("a choice made for one MFL league applies to another")
	}
}

// Once the mirror tables exist, a read never queues for the single writer (a busy writer
// must not stall an owner's MFL screen).
func TestMirrorReadSkipsWriterOnceTablesExist(t *testing.T) {
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	store := newTestStore(t, &now)
	ctx := context.Background()
	if _, _, err := store.Read(ctx, "14432"); err != nil {
		t.Fatal(err)
	}
	busy, err := store.Pools().Write().BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = busy.Rollback() })
	short, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	if _, _, err := store.Read(short, "14432"); err != nil {
		t.Fatalf("read waited on the busy writer: %v", err)
	}
	if _, _, err := store.Team(short, "franchise.01", "14432"); err != nil {
		t.Fatalf("team read waited on the busy writer: %v", err)
	}
}

type scriptedMFL struct {
	freeAgents []string
	league     LeagueData
}

func (s *scriptedMFL) FetchFreeAgents(context.Context, string, int) ([]string, error) {
	return s.freeAgents, nil
}

func (s *scriptedMFL) FetchPlayers(context.Context, string, int) ([]byte, error) {
	return []byte(`[{"ID":"0531","Name":"Doe, John","Position":"WR","Team":"BUF"}]`), nil
}

func (s *scriptedMFL) FetchLeagueData(context.Context, string, int) (LeagueData, error) {
	return s.league, nil
}

func (s *scriptedMFL) Directory([]byte) (Directory, error) { return nil, nil }

func TestHoldRefreshAtomicity(t *testing.T) {
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	store := newTestStore(t, &now)
	ctx := context.Background()

	firstSrc := &scriptedMFL{
		freeAgents: []string{"0531"},
		league:     LeagueData{Franchises: []Franchise{{ID: "0001", Name: "Original"}}},
	}
	if _, err := store.Refresh(ctx, firstSrc, "14432"); err != nil {
		t.Fatalf("initial refresh failed: %v", err)
	}

	var origLeague, origFranchises, origHold string
	if err := store.Pools().Read().QueryRowContext(ctx, `SELECT body FROM mfl_mirror_league WHERE mfl_league='14432'`).Scan(&origLeague); err != nil {
		t.Fatal(err)
	}
	if err := store.Pools().Read().QueryRowContext(ctx, `SELECT body FROM mfl_mirror_franchises WHERE mfl_league='14432'`).Scan(&origFranchises); err != nil {
		t.Fatal(err)
	}
	if err := store.Pools().Read().QueryRowContext(ctx, `SELECT free_agents FROM mfl_mirror_hold WHERE mfl_league='14432'`).Scan(&origHold); err != nil {
		t.Fatal(err)
	}

	if _, err := store.Pools().Write().ExecContext(ctx, `CREATE TRIGGER fail_hold_update BEFORE UPDATE ON mfl_mirror_hold BEGIN SELECT RAISE(ABORT, 'injected hold failure'); END;`); err != nil {
		t.Fatal(err)
	}

	now = now.Add(Window + time.Minute)
	secondSrc := &scriptedMFL{
		freeAgents: []string{"9999"},
		league:     LeagueData{Franchises: []Franchise{{ID: "0001", Name: "Mutated"}}},
	}
	if _, err := store.Refresh(ctx, secondSrc, "14432"); err == nil {
		t.Fatal("expected second refresh to fail on injected trigger error")
	}

	var gotLeague, gotFranchises, gotHold string
	if err := store.Pools().Read().QueryRowContext(ctx, `SELECT body FROM mfl_mirror_league WHERE mfl_league='14432'`).Scan(&gotLeague); err != nil {
		t.Fatal(err)
	}
	if err := store.Pools().Read().QueryRowContext(ctx, `SELECT body FROM mfl_mirror_franchises WHERE mfl_league='14432'`).Scan(&gotFranchises); err != nil {
		t.Fatal(err)
	}
	if err := store.Pools().Read().QueryRowContext(ctx, `SELECT free_agents FROM mfl_mirror_hold WHERE mfl_league='14432'`).Scan(&gotHold); err != nil {
		t.Fatal(err)
	}
	if gotLeague != origLeague {
		t.Errorf("mfl_mirror_league mutated on failed refresh:\n got=%s\nwant=%s", gotLeague, origLeague)
	}
	if gotFranchises != origFranchises {
		t.Errorf("mfl_mirror_franchises mutated on failed refresh:\n got=%s\nwant=%s", gotFranchises, origFranchises)
	}
	if gotHold != origHold {
		t.Errorf("mfl_mirror_hold mutated on failed refresh:\n got=%s\nwant=%s", gotHold, origHold)
	}
}

func TestMirrorPlayersSharedInReferenceAndTTLRefreshes(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	refPools, err := db.Open(ctx, filepath.Join(dir, "reference.db"), 2)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = refPools.Close() })
	if _, err := refPools.Write().ExecContext(ctx, playersSchema); err != nil {
		t.Fatal(err)
	}
	leagueA, err := db.OpenWithReference(ctx, filepath.Join(dir, "leagueA.db"), 16, refPools)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = leagueA.Close() })
	leagueB, err := db.OpenWithReference(ctx, filepath.Join(dir, "leagueB.db"), 16, refPools)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = leagueB.Close() })

	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	storeA := NewStore(leagueA, clock)
	storeB := NewStore(leagueB, clock)
	fake := &fakeMFL{calls: map[string]int{}}

	if _, err := storeA.Refresh(ctx, fake, "14432"); err != nil {
		t.Fatal(err)
	}
	var inLeagueA int
	if err := leagueA.Read().QueryRowContext(ctx, `SELECT count(*) FROM main.sqlite_master WHERE type='table' AND name='mfl_mirror_players'`).Scan(&inLeagueA); err != nil || inLeagueA != 0 {
		t.Fatalf("leagueA unexpectedly owns mfl_mirror_players: count=%d err=%v", inLeagueA, err)
	}
	if _, err := storeB.Refresh(ctx, fake, "55555"); err != nil {
		t.Fatal(err)
	}
	if fake.calls["players"] != 1 {
		t.Fatalf("expected leagueB to reuse reference mfl_mirror_players, got players calls=%d", fake.calls["players"])
	}
	now = now.Add(PlayersTTL + time.Minute)
	if _, err := storeB.Refresh(ctx, fake, "55555"); err != nil {
		t.Fatal(err)
	}
	if fake.calls["players"] != 2 {
		t.Fatalf("expected clock past PlayersTTL to refresh players, got calls=%d", fake.calls["players"])
	}
}

func TestMirrorPlayersRefusesUnmigratedReferenceDB(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	refPools, err := db.Open(ctx, filepath.Join(dir, "reference.db"), 2)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = refPools.Close() })
	league, err := db.OpenWithReference(ctx, filepath.Join(dir, "league.db"), 16, refPools)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = league.Close() })

	store := NewStore(league, nil)
	if _, err := store.Refresh(ctx, &fakeMFL{calls: map[string]int{}}, "14432"); err == nil {
		t.Fatal("expected unmigrated reference.db to refuse mirror refresh")
	}
	var inLeague int
	if err := league.Read().QueryRowContext(ctx, `SELECT count(*) FROM main.sqlite_master WHERE type='table' AND name='mfl_mirror_players'`).Scan(&inLeague); err != nil || inLeague != 0 {
		t.Fatalf("refused refresh created mfl_mirror_players in league.db: count=%d err=%v", inLeague, err)
	}
}

func TestMirrorReadsLegacyLeaguePlayersWithoutMFLCall(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	leaguePath := filepath.Join(dir, "league.db")
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	season := Season(now)
	legacyPlayers := `{"players":{"player":[{"id":"0001","name":"Legacy Player","position":"QB","team":"BUF"}]}}`
	stamp := now.Add(-10 * time.Minute).UTC().Format(time.RFC3339Nano)

	// Seed an old-layout league.db holding its own mfl_mirror_players row.
	legacy, err := db.Open(ctx, leaguePath, 16)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.Write().ExecContext(ctx, leagueSchema+playersSchema); err != nil {
		_ = legacy.Close()
		t.Fatal(err)
	}
	if _, err := legacy.Write().ExecContext(ctx, `INSERT INTO mfl_mirror_hold(mfl_league,season,last_fetched_at,free_agents) VALUES('14432',?,?,'["0001"]')`, season, stamp); err != nil {
		_ = legacy.Close()
		t.Fatal(err)
	}
	if _, err := legacy.Write().ExecContext(ctx, `INSERT INTO mfl_mirror_league(mfl_league,body) VALUES('14432','{"rosters":[],"adjustments":[],"byes":{}}')`); err != nil {
		_ = legacy.Close()
		t.Fatal(err)
	}
	if _, err := legacy.Write().ExecContext(ctx, `INSERT INTO mfl_mirror_franchises(mfl_league,body) VALUES('14432','[]')`); err != nil {
		_ = legacy.Close()
		t.Fatal(err)
	}
	if _, err := legacy.Write().ExecContext(ctx, `INSERT INTO mfl_mirror_players(season,fetched_at,body) VALUES(?,?,?)`, season, stamp, legacyPlayers); err != nil {
		_ = legacy.Close()
		t.Fatal(err)
	}
	if err := legacy.Close(); err != nil {
		t.Fatal(err)
	}

	// Attach a freshly migrated reference.db whose mfl_mirror_players table is empty.
	refPools, err := db.Open(ctx, filepath.Join(dir, "reference.db"), 3)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = refPools.Close() })
	if _, err := refPools.Write().ExecContext(ctx, playersSchema); err != nil {
		t.Fatal(err)
	}
	upgraded, err := db.OpenWithReference(ctx, leaguePath, 16, refPools)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = upgraded.Close() })

	clock := func() time.Time { return now }
	store := NewStore(upgraded, clock)
	held, ok, err := store.Read(ctx, "14432")
	if err != nil || !ok {
		t.Fatalf("Read legacy upgraded league failed: ok=%v err=%v", ok, err)
	}
	if string(held.PlayersJSON) != legacyPlayers {
		t.Fatalf("legacy PlayersJSON lost on upgrade: got=%q want=%q", string(held.PlayersJSON), legacyPlayers)
	}
	fake := &fakeMFL{calls: map[string]int{}}
	res, err := store.Refresh(ctx, fake, "14432")
	if err != nil {
		t.Fatalf("Refresh after upgrade failed: %v", err)
	}
	if fake.calls["players"] != 0 {
		t.Fatalf("Refresh re-fetched MFL players despite fresh legacy row: calls=%d", fake.calls["players"])
	}
	if string(res.Held.PlayersJSON) != legacyPlayers {
		t.Fatalf("Refresh lost legacy PlayersJSON: got=%q", string(res.Held.PlayersJSON))
	}
	var refBody string
	if err := refPools.Read().QueryRowContext(ctx, `SELECT body FROM mfl_mirror_players WHERE season=?`, season).Scan(&refBody); err != nil || refBody != legacyPlayers {
		t.Fatalf("reference.db was not backfilled from legacy players row: body=%q err=%v", refBody, err)
	}
}
