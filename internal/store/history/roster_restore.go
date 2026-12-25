package history

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/commissioner"
	"github.com/secureprospective/TheWarRoom/internal/db"
)

type restoreLinkStamp struct{ loadsMaxID, extCount int64 }

func (s *Store) restoreLinkStampMatches(league string, stamp restoreLinkStamp) bool {
	s.restoreLinksMu.Lock()
	defer s.restoreLinksMu.Unlock()
	held, ok := s.restoreLinksStamp[league]
	return ok && held == stamp
}

func (s *Store) recordRestoreLinkStamp(league string, stamp restoreLinkStamp) {
	s.restoreLinksMu.Lock()
	defer s.restoreLinksMu.Unlock()
	if s.restoreLinksStamp == nil {
		s.restoreLinksStamp = make(map[string]restoreLinkStamp)
	}
	s.restoreLinksStamp[league] = stamp
}

func readRestoreLinkStamp(ctx context.Context, tx *sql.Tx) (restoreLinkStamp, bool, error) {
	var ready bool
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(DISTINCT name)=3 FROM pragma_table_list WHERE type='table' AND schema IN ('main','reference') AND name IN ('player_ownership','loads','player_external_id')`).Scan(&ready); err != nil {
		return restoreLinkStamp{}, false, fmt.Errorf("check restore link schema: %w", err)
	}
	if !ready {
		return restoreLinkStamp{}, false, nil
	}
	var stamp restoreLinkStamp
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE((SELECT MAX(load_id) FROM loads),0), (SELECT COUNT(*) FROM player_external_id)`).Scan(&stamp.loadsMaxID, &stamp.extCount); err != nil {
		return restoreLinkStamp{}, false, fmt.Errorf("read restore link stamp: %w", err)
	}
	return stamp, true, nil
}

func refreshRosterRestoreIdentities(ctx context.Context, tx *sql.Tx, league string) error {
	var revision int64
	var body string
	err := tx.QueryRowContext(ctx, `SELECT revision, payload FROM league_roster_restore WHERE league=?`, league).Scan(&revision, &body)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read league roster restore point: %w", err)
	}
	var point commissioner.RawRosterRestorePoint
	if err := json.Unmarshal([]byte(body), &point); err != nil {
		return fmt.Errorf("decode league roster restore point: %w", err)
	}
	if point.Revision != revision {
		return fmt.Errorf("league roster restore point does not match its saved identity")
	}
	identities, err := db.RosterIdentities(ctx, tx, league)
	if err != nil {
		return fmt.Errorf("read league roster identities: %w", err)
	}
	if (len(point.Identities) == 0 && len(identities) == 0) || reflect.DeepEqual(point.Identities, identities) {
		return nil
	}
	point.Identities = identities
	if err := point.Validate(); err != nil {
		return fmt.Errorf("validate refreshed roster identities: %w", err)
	}
	updated, err := json.Marshal(point)
	if err != nil {
		return fmt.Errorf("encode refreshed roster restore point: %w", err)
	}
	if err := db.SaveLeagueRestorePoint(ctx, tx, league, point.Revision, point.CapturedAt.Format(time.RFC3339Nano), string(updated)); err != nil {
		return fmt.Errorf("persist refreshed roster recovery: %w", err)
	}
	return nil
}

func verifySkippedRosterRestore(ctx context.Context, tx *sql.Tx, raw commissioner.RawCommand, records []commissioner.Record) error {
	point, seeded, err := commissioner.RosterRestorePoint(raw.League, records)
	if err != nil {
		return fmt.Errorf("verify skipped roster restore on %s: %w", raw.Command, err)
	}
	if !seeded {
		return nil
	}
	var body string
	err = tx.QueryRowContext(ctx, `SELECT payload FROM league_roster_restore WHERE league=?`, raw.League).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("roster restore skip on %s (field %q) missed initial restore point", raw.Command, raw.Args.Field)
	}
	if err != nil {
		return fmt.Errorf("verify skipped roster restore read on %s: %w", raw.Command, err)
	}
	candidate, err := json.Marshal(point)
	if err != nil {
		return fmt.Errorf("encode verified roster restore point: %w", err)
	}
	var sameSnapshot bool
	err = tx.QueryRowContext(ctx, `SELECT json_extract(payload,'$.snapshot')=json_extract(?1,'$.snapshot') FROM league_roster_restore WHERE league=?`, string(candidate), raw.League).Scan(&sameSnapshot)
	if err != nil {
		return fmt.Errorf("compare verified roster restore snapshot: %w", err)
	}
	if !sameSnapshot {
		return fmt.Errorf("roster restore skip on %s (field %q) would have changed stored restore snapshot", raw.Command, raw.Args.Field)
	}
	return verifySkippedRosterIdentities(ctx, tx, raw, body)
}

func verifySkippedRosterIdentities(ctx context.Context, tx *sql.Tx, raw commissioner.RawCommand, body string) error {
	var installed bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='player_ownership')`).Scan(&installed); err != nil {
		return fmt.Errorf("check player identity schema for restore verification: %w", err)
	}
	if !installed {
		return nil
	}
	var stored commissioner.RawRosterRestorePoint
	if err := json.Unmarshal([]byte(body), &stored); err != nil {
		return fmt.Errorf("decode stored roster restore point: %w", err)
	}
	identities, err := db.RosterIdentities(ctx, tx, raw.League)
	if err != nil {
		return fmt.Errorf("read roster identities for restore verification: %w", err)
	}
	if (len(stored.Identities) != 0 || len(identities) != 0) && !reflect.DeepEqual(stored.Identities, identities) {
		return fmt.Errorf("roster restore skip on %s (field %q) would have changed stored restore identities", raw.Command, raw.Args.Field)
	}
	return nil
}

func addRosterRestorePoints(ctx context.Context, tx *sql.Tx) error {
	if err := db.CreateLeagueRecovery(ctx, tx); err != nil {
		return fmt.Errorf("prepare league roster recovery: %w", err)
	}
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT league FROM league_event WHERE stream=? ORDER BY league`, commissioner.Stream)
	if err != nil {
		return fmt.Errorf("find leagues for roster recovery: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var leagues []string
	for rows.Next() {
		var league string
		if err := rows.Scan(&league); err != nil {
			return fmt.Errorf("read recovery league: %w", err)
		}
		leagues = append(leagues, league)
	}
	err = errors.Join(rows.Err(), rows.Close())
	if err != nil {
		return fmt.Errorf("read recovery leagues: %w", err)
	}
	store := &Store{}
	for _, league := range leagues {
		if err := store.captureRosterRestorePoint(ctx, tx, league); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) captureRosterRestorePoint(ctx context.Context, tx *sql.Tx, league string) error {
	records, err := s.eventsInTransaction(ctx, tx, league)
	if err != nil {
		return err
	}
	return saveRosterRestorePoint(ctx, tx, league, records)
}

func saveRosterRestorePoint(ctx context.Context, tx *sql.Tx, league string, records []commissioner.Record) error {
	point, seeded, err := commissioner.RosterRestorePoint(league, records)
	if err != nil {
		return fmt.Errorf("capture roster restore point: %w", err)
	}
	if !seeded {
		return nil
	}
	if err := saveRosterIdentity(ctx, tx, &point); err != nil {
		return err
	}
	body, err := json.Marshal(point)
	if err != nil {
		return fmt.Errorf("encode roster restore point: %w", err)
	}
	var unchanged bool
	err = tx.QueryRowContext(ctx, `SELECT json_extract(payload,'$.snapshot')=json_extract(?1,'$.snapshot') AND json_extract(payload,'$.identities') IS json_extract(?1,'$.identities')
 FROM league_roster_restore WHERE league=?`, string(body), league).Scan(&unchanged)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("compare league roster restore point: %w", err)
	}
	if unchanged {
		return nil
	}
	if err := db.SaveLeagueRestorePoint(ctx, tx, league, point.Revision, point.CapturedAt.Format(time.RFC3339Nano), string(body)); err != nil {
		return fmt.Errorf("persist roster recovery: %w", err)
	}
	return nil
}

// RosterRestorePoint reads validated private recovery data. Transport callers must
// authorize league access before exposing it, just as for transfer documents.
func (s *Store) RosterRestorePoint(ctx context.Context, league string) (commissioner.RawRosterRestorePoint, error) {
	var point commissioner.RawRosterRestorePoint
	var body string
	var revision int64
	if err := s.pools.Read().QueryRowContext(ctx, `SELECT revision,payload FROM league_roster_restore WHERE league=?`, league).Scan(&revision, &body); err != nil {
		return point, fmt.Errorf("read league roster restore point: %w", err)
	}
	if err := json.Unmarshal([]byte(body), &point); err != nil {
		return point, fmt.Errorf("decode league roster restore point: %w", err)
	}
	if err := point.Validate(); err != nil {
		return point, fmt.Errorf("validate stored roster restore point: %w", err)
	}
	if point.League != league || point.Revision != revision {
		return point, fmt.Errorf("league roster restore point does not match its saved identity")
	}
	return point, nil
}

func saveRosterIdentity(ctx context.Context, tx *sql.Tx, point *commissioner.RawRosterRestorePoint) error {
	var installed bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='player_ownership')`).Scan(&installed); err != nil {
		return fmt.Errorf("check player identity schema: %w", err)
	}
	if !installed {
		return nil
	}
	mfl := make([]string, 0, len(point.Snapshot.Players))
	for _, player := range point.Snapshot.Players {
		mfl = append(mfl, player.ID)
	}
	ids, err := db.ResolveMFLPlayers(ctx, tx, mfl)
	if err != nil {
		return fmt.Errorf("save league ownership: %w", err)
	}
	owners := make([]db.RosterOwner, 0, len(point.Snapshot.Players))
	for _, player := range point.Snapshot.Players {
		owners = append(owners, db.RosterOwner{Player: ids[player.ID], Side: point.Snapshot.SideOf(player.Franchise),
			Franchise: player.Franchise})
	}
	if err := db.ReplaceRosterOwnership(ctx, tx, point.League, owners); err != nil {
		return fmt.Errorf("save league ownership: %w", err)
	}
	identities, err := db.RosterIdentities(ctx, tx, point.League)
	if err != nil {
		return fmt.Errorf("capture league identities: %w", err)
	}
	point.Identities = identities
	if err := point.Validate(); err != nil {
		return fmt.Errorf("validate captured identities: %w", err)
	}
	return nil
}
