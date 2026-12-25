package history

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/commissioner/market"
	"github.com/secureprospective/TheWarRoom/internal/deepclone"

	"github.com/secureprospective/TheWarRoom/internal/commissioner"
	"github.com/secureprospective/TheWarRoom/internal/governance"
	"github.com/secureprospective/TheWarRoom/internal/nativecheck"
)

var errNonCommissionerEvent = errors.New("league ledger has an unreadable entry")

func commissionerRecords(events []LeagueEvent) ([]commissioner.Record, error) {
	records := make([]commissioner.Record, 0, len(events))
	for _, e := range events {
		if e.Payload.Commissioner == nil {
			return nil, errNonCommissionerEvent
		}
		r := *e.Payload.Commissioner
		if err := r.Validate(); err != nil {
			return nil, fmt.Errorf("read league ledger: %w", err)
		}
		if r.Receipt.Entry != e.ID || r.Receipt.Revision != e.Revision || r.Principal != e.Actor ||
			r.Command.League != e.League || r.Command.Visibility != e.Scope ||
			!r.Receipt.RecordedAt.Equal(e.RecordedAt) {
			return nil, fmt.Errorf("league ledger receipt does not match its entry")
		}
		records = append(records, r)
	}
	return records, nil
}

type commissionerCacheError struct{ err error }

func (e commissionerCacheError) Error() string { return e.err.Error() }
func (e commissionerCacheError) Unwrap() error { return e.err }

type recordMeta struct {
	effectiveAt   time.Time
	inputHash     string
	correlationID string
	supersedes    string
	kind          string
	version       int
	moneyCents    *int64
	details       map[string]string
}

func commissionerRecordMeta(events []LeagueEvent) []recordMeta {
	meta := make([]recordMeta, len(events))
	for i, e := range events {
		meta[i] = recordMeta{
			effectiveAt:   e.EffectiveAt,
			inputHash:     e.InputHash,
			correlationID: e.CorrelationID,
			supersedes:    e.Supersedes,
			kind:          e.Kind,
			version:       e.Payload.Version,
			moneyCents:    deepclone.Of(e.Payload.MoneyCents),
			details:       deepclone.Of(e.Payload.Details),
		}
	}
	return meta
}

// Decoded records are cached read-only; each caller gets a deep copy it may change freely.
type recordRevision struct {
	revision             int64
	lastID               string
	used                 uint64
	records              []commissioner.Record
	meta                 []recordMeta
	lineups              *commissioner.LineupLedger
	hasScopedCorrelation bool
	customCorrelation    bool
}

// nextRecordUse returns a monotonic access counter for s.records; caller holds recordsMu.
func (s *Store) nextRecordUse() uint64 {
	var maxUsed uint64
	for _, hit := range s.records {
		if hit.used > maxUsed {
			maxUsed = hit.used
		}
	}
	return maxUsed + 1
}

// transactionRecords returns records the caller owns outright (write and preview paths change them).
func (s *Store) transactionRecords(ctx context.Context, tx *sql.Tx, league string) ([]commissioner.Record, error) {
	records, err := s.cachedTransactionRecords(ctx, tx, league)
	if err != nil {
		return nil, err
	}
	return s.resolveRecords(ctx, league, deepclone.Of(records))
}

// sharedTransactionRecords is the read path: every reading of one revision shares the cached snapshot.
// The caller owns only the outer slice; nested args, seeds and maps are read-only by contract
// (TestSharedRecordsStayUnchangedByReadings guards it). Copying the ledger per reading dominated CPU.
func (s *Store) sharedTransactionRecords(ctx context.Context, tx *sql.Tx, league string) ([]commissioner.Record, error) {
	records, err := s.cachedTransactionRecords(ctx, tx, league)
	if err != nil {
		return nil, err
	}
	return s.resolveRecords(ctx, league, slices.Clone(records))
}

func (s *Store) resolveRecords(ctx context.Context, league string, records []commissioner.Record) ([]commissioner.Record, error) {
	ctx, err := s.linkedIdentities(ctx, league)
	if err != nil {
		return nil, err
	}
	resolved, err := commissioner.ResolvePrincipals(ctx, league, records)
	if err != nil {
		return nil, fmt.Errorf("resolve league identities: %w", err)
	}
	return resolved, nil
}

// identitiesRead marks a context whose league was found to have no linked identities.
type identitiesRead struct{}

// linkedIdentities reads verified aliases from the account store, which shares the read pool. Read paths
// call it before opening their transaction so no pooled connection is held while waiting for another.
func (s *Store) linkedIdentities(ctx context.Context, league string) (context.Context, error) {
	if s.aliases == nil || commissioner.HasPrincipals(ctx) || !strings.HasPrefix(league, "native.") ||
		ctx.Value(identitiesRead{}) == league {
		return ctx, nil
	}
	aliases, err := s.aliases(ctx, league)
	if err != nil {
		return nil, fmt.Errorf("read linked identities: %w", err)
	}
	if len(aliases) == 0 {
		return context.WithValue(ctx, identitiesRead{}, league), nil
	}
	principals, err := governance.NewPrincipals(league, aliases)
	if err != nil {
		return nil, fmt.Errorf("read linked identities: %w", err)
	}
	return commissioner.WithPrincipals(ctx, principals), nil
}

func (s *Store) cachedTransactionRecords(ctx context.Context, tx *sql.Tx, league string) ([]commissioner.Record, error) {
	entry, err := s.cachedTransactionEntry(ctx, tx, league)
	if err != nil {
		return nil, err
	}
	return entry.records, nil
}

func (s *Store) cachedTransactionEntry(ctx context.Context, tx *sql.Tx, league string) (recordRevision, error) {
	var revision int64
	var lastID string
	err := tx.QueryRowContext(ctx, `SELECT revision, id FROM league_event WHERE league=? AND stream=? ORDER BY revision DESC LIMIT 1`, league, commissioner.Stream).Scan(&revision, &lastID)
	if errors.Is(err, sql.ErrNoRows) {
		return recordRevision{}, nil
	}
	if err != nil {
		return recordRevision{}, fmt.Errorf("read league revision: %w", err)
	}
	base, cached, hit := s.lookupRecordRevision(league, revision, lastID)
	if hit {
		return cached, nil
	}
	if base.revision > 0 && (len(base.meta) != len(base.records) || (base.lastID != "" && !prefixMatchesInTx(ctx, tx, league, base.revision, base.lastID))) {
		base = recordRevision{}
	}
	if s.recordReadHook != nil {
		s.recordReadHook()
	}
	records, meta, hasScoped, custom, err := loadTransactionRecords(ctx, tx, league, base)
	if err != nil {
		return recordRevision{}, err
	}
	var lineups *commissioner.LineupLedger
	if len(records) <= maxCachedRecords {
		records = commissioner.WithReplayCache(records)
		lineups = commissioner.NewLineupLedger(records)
	}
	return s.commitRecordRevision(league, recordRevision{
		revision:             revision,
		lastID:               lastID,
		records:              records,
		meta:                 meta,
		lineups:              lineups,
		hasScopedCorrelation: hasScoped,
		customCorrelation:    custom,
	}), nil
}

func (s *Store) lookupRecordRevision(league string, revision int64, lastID string) (recordRevision, recordRevision, bool) {
	s.recordsMu.Lock()
	defer s.recordsMu.Unlock()
	hit, ok := s.records[league]
	if !ok {
		return recordRevision{}, recordRevision{}, false
	}
	if hit.revision == revision && (hit.lastID == "" || hit.lastID == lastID) {
		hit.used = s.nextRecordUse()
		s.records[league] = hit
		return recordRevision{}, hit, true
	}
	if hit.revision < revision {
		return hit, recordRevision{}, false
	}
	return recordRevision{}, recordRevision{}, false
}

func prefixMatchesInTx(ctx context.Context, tx *sql.Tx, league string, revision int64, lastID string) bool {
	var stored string
	err := tx.QueryRowContext(ctx, `SELECT id FROM league_event WHERE league=? AND stream=? AND revision=?`, league, commissioner.Stream, revision).Scan(&stored)
	return err == nil && stored == lastID
}

func loadTransactionRecords(ctx context.Context, tx *sql.Tx, league string, base recordRevision) ([]commissioner.Record, []recordMeta, bool, bool, error) {
	rows, err := tx.QueryContext(ctx, eventsQuery, league, commissioner.Stream, base.revision)
	if err != nil {
		return nil, nil, false, false, fmt.Errorf("read league ledger: %w", err)
	}
	events, err := scanEvents(rows)
	if err != nil {
		return nil, nil, false, false, err
	}
	tail, err := commissionerRecords(events)
	if err != nil {
		return nil, nil, false, false, commissionerCacheError{err: err}
	}
	hasScoped, custom := base.hasScopedCorrelation, base.customCorrelation
	for i, e := range events {
		if strings.HasPrefix(e.CorrelationID, "recipient.") {
			hasScoped = true
		}
		if e.CorrelationID != tail[i].Command.Request && e.CorrelationID != recipientRequestKey(tail[i].Principal, tail[i].Command.Request) {
			custom = true
		}
	}
	records := append(slices.Clone(base.records), tail...)
	meta := append(slices.Clone(base.meta), commissionerRecordMeta(events)...)
	if base.revision == 0 || slices.ContainsFunc(tail, func(r commissioner.Record) bool { return r.Command.Command == commissioner.SeasonRollover }) {
		records, err = loadClosedBooks(ctx, tx, league, records)
		if err != nil {
			return nil, nil, false, false, commissionerCacheError{err: err}
		}
	}
	return records, meta, hasScoped, custom, nil
}

// ExecuteCommissioner performs authorization, retry lookup and append in one
// immediate SQLite transaction, including across independently opened stores.
func (s *Store) ExecuteCommissioner(ctx context.Context, raw commissioner.RawCommand,
	principal string, auth commissioner.Authorizer) (commissioner.Receipt, error) {
	return s.executeCommissioner(ctx, raw, principal, auth, nil, time.UTC, false)
}

// ExecuteCommissionerWithFacts keeps held football facts inside the same atomic native append path: the
// app's waiver decision is made under the ledger transaction, after every shared check.
// Native creation also records its start before the transaction becomes visible.
func (s *Store) ExecuteCommissionerWithFacts(ctx context.Context, raw commissioner.RawCommand,
	principal string, auth commissioner.Authorizer, facts nativecheck.Facts, zone *time.Location) (commissioner.Receipt, error) {
	return s.executeCommissioner(ctx, raw, principal, auth, facts, zone, true)
}

func (s *Store) executeCommissioner(ctx context.Context, raw commissioner.RawCommand,
	principal string, auth commissioner.Authorizer, facts nativecheck.Facts, zone *time.Location,
	startNative bool) (commissioner.Receipt, error) {
	return identityFirst(ctx, s, func() (commissioner.Receipt, error) {
		return s.executeCommissionerOnce(ctx, raw, principal, auth, facts, zone, startNative)
	})
}

func (s *Store) executeCommissionerOnce(ctx context.Context, raw commissioner.RawCommand,
	principal string, auth commissioner.Authorizer, facts nativecheck.Facts, zone *time.Location,
	startNative bool) (commissioner.Receipt, error) {
	raw, canonical, err := preparedCommand(raw, principal, true)
	if err != nil {
		return commissioner.Receipt{}, err
	}
	gathered, err := s.appendFactsFor(ctx, raw)
	if err != nil {
		return commissioner.Receipt{}, err
	}
	gathered.players = facts
	s.wmu.Lock()
	defer s.wmu.Unlock()
	tx, err := s.pools.BeginWrite(ctx)
	if err != nil {
		return commissioner.Receipt{}, fmt.Errorf("begin league change: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	records, err := s.transactionRecords(ctx, tx, raw.League)
	if err != nil {
		return commissioner.Receipt{}, err
	}
	if err := commissioner.AdmitCredential(ctx, commissioner.Access{Principal: principal, League: raw.League,
		Operation: raw.Command, Mode: "execute", Raw: raw, Records: records}); err != nil {
		return commissioner.Receipt{}, fmt.Errorf("admit league change: %w", err)
	}
	now := s.now().UTC()
	role, retry, err := s.checkCommissionerCommand(ctx, tx, raw, principal, auth, records, gathered, now)
	if err != nil {
		return commissioner.Receipt{}, err
	}
	if retry != nil {
		return viewReceipt(ctx, *retry, records), nil
	}
	before, plan, err := s.prepareCommissionerTrial(ctx, &raw, principal, records, now, facts, zone, gathered)
	if err != nil {
		return commissioner.Receipt{}, err
	}

	if raw.Command == commissioner.SeasonRollover && raw.Args.Rollover.DryRun {
		return commissioner.Receipt{League: raw.League, Revision: raw.Expected, RecordedAt: before.At,
			Message: "Preview only; nothing was recorded.", Plan: plan}, nil
	}
	if before != nil {
		now = before.At
	}
	req := appendRequest{raw: raw, principal: principal, role: role,
		canonical: canonical, at: now, before: before, plan: plan, records: records}
	receipt, stamp, hasStamp, err := s.appendCommissionerWithStamp(ctx, tx, req)
	if err != nil {
		return commissioner.Receipt{}, err
	}
	return s.finishCommissioner(ctx, tx, req, receipt, stamp, hasStamp, auth, startNative)
}

func (s *Store) finishCommissioner(ctx context.Context, tx *sql.Tx, req appendRequest,
	receipt commissioner.Receipt, stamp restoreLinkStamp, hasStamp bool,
	auth commissioner.Authorizer, startNative bool) (commissioner.Receipt, error) {
	if err := s.closeRolloverBooks(ctx, tx, req.raw); err != nil {
		return commissioner.Receipt{}, err
	}
	records := req.records
	records = append(records, commissioner.Record{Command: req.raw, Principal: req.principal, Receipt: receipt})
	if err := s.appendNativeStart(ctx, tx, records, req.principal, auth, req.at,
		startNative && req.raw.Command == commissioner.Create); err != nil {
		return commissioner.Receipt{}, fmt.Errorf("create and start native league: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return commissioner.Receipt{}, fmt.Errorf("record league change: %w", err)
	}
	if hasStamp {
		s.recordRestoreLinkStamp(req.raw.League, stamp)
	}
	return s.committedReceipt(ctx, receipt, records), nil
}

func (s *Store) committedReceipt(ctx context.Context, receipt commissioner.Receipt, records []commissioner.Record) commissioner.Receipt {
	s.signalCommissionerCommit(receipt.League)
	return viewReceipt(ctx, receipt, records)
}

// checkCommissionerCommand is every check a league change must pass, shared by execute and the dry-run
// preview so the two can never disagree. A retried request returns its stored receipt.
func (s *Store) checkCommissionerCommand(ctx context.Context, tx *sql.Tx, raw commissioner.RawCommand, principal string,
	auth commissioner.Authorizer, records []commissioner.Record,
	facts appendFacts, now time.Time) (string, *commissioner.Receipt, error) {
	role, err := timedCommandRole(raw, principal, auth, records, now)
	if err != nil {
		return "", nil, fmt.Errorf("authorize league change: %w", commissioner.Denied(err))
	}
	prior, retried, err := s.checkRetriedReceipt(ctx, tx, raw, principal, records)
	if err != nil {
		return "", nil, err
	}
	if retried {
		return role, &prior, nil
	}
	if err := commissioner.CheckRosterTime(raw, now, role); err != nil {
		return role, nil, fmt.Errorf("check roster time: %w", err)
	}
	if err := s.checkAppend(ctx, raw, principal, records, facts, now); err != nil {
		return role, nil, err
	}
	return role, nil, nil
}

func (s *Store) canUseRetryIndex(ctx context.Context, league string, recordCount int) bool {
	if commissioner.HasPrincipals(ctx) {
		return false
	}
	s.recordsMu.Lock()
	hit, ok := s.records[league]
	s.recordsMu.Unlock()
	if !ok || len(hit.records) != recordCount || hit.customCorrelation {
		return false
	}
	if !commissioner.HasRecipient(ctx) && hit.hasScopedCorrelation {
		return false
	}
	return true
}

func (s *Store) checkRetriedReceipt(ctx context.Context, tx *sql.Tx, raw commissioner.RawCommand, principal string,
	records []commissioner.Record) (commissioner.Receipt, bool, error) {
	return retriedReceiptWithMode(ctx, tx, raw, principal, records, s.canUseRetryIndex(ctx, raw.League, len(records)))
}

// retriedReceipt returns the stored receipt when this request was already recorded, and refuses a
// request key reused for a different change.
func retriedReceipt(ctx context.Context, tx *sql.Tx, raw commissioner.RawCommand, principal string,
	records []commissioner.Record) (commissioner.Receipt, bool, error) {
	return retriedReceiptWithMode(ctx, tx, raw, principal, records, true)
}

func retriedReceiptWithMode(ctx context.Context, tx *sql.Tx, raw commissioner.RawCommand, principal string,
	records []commissioner.Record, useIndex bool) (commissioner.Receipt, bool, error) {
	if tx == nil || !useIndex || commissioner.HasPrincipals(ctx) {
		return retriedReceiptScan(ctx, raw, principal, records)
	}
	resolved := commissioner.PrincipalFor(records, principal)
	scoped := recipientRequestKey(resolved, raw.Request)
	keys := []string{raw.Request, scoped}
	if commissioner.HasRecipient(ctx) {
		keys = []string{scoped, raw.Request}
	}
	var minRev int64
	for _, key := range keys {
		revision, ok, err := lookupRetryRevision(ctx, tx, raw, principal, records, key)
		if err != nil {
			return commissioner.Receipt{}, false, err
		}
		if ok && (minRev == 0 || revision < minRev) {
			minRev = revision
		}
	}
	if minRev > 0 {
		return matchRetriedRecord(raw, principal, records[minRev-1], records)
	}
	return commissioner.Receipt{}, false, nil
}

func lookupRetryRevision(ctx context.Context, tx *sql.Tx, raw commissioner.RawCommand, principal string,
	records []commissioner.Record, key string) (int64, bool, error) {
	var revision int64
	// Literal stream='commissioner' lets SQLite select the commissioner_request partial index at prepare time.
	err := tx.QueryRowContext(ctx, `SELECT revision FROM league_event WHERE league=? AND stream='commissioner' AND correlation_id=?`, raw.League, key).Scan(&revision)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("lookup league retry: %w", err)
	}
	if revision < 1 || revision > int64(len(records)) {
		return 0, false, nil
	}
	r := records[revision-1]
	if r.Receipt.Revision != revision || r.Command.Request != raw.Request ||
		(commissioner.HasRecipient(ctx) && !commissioner.SamePrincipal(records, principal, r.Principal)) {
		return 0, false, nil
	}
	return revision, true, nil
}

func retriedReceiptScan(ctx context.Context, raw commissioner.RawCommand, principal string,
	records []commissioner.Record) (commissioner.Receipt, bool, error) {
	for _, r := range records {
		if r.Command.Request != raw.Request ||
			(commissioner.HasRecipient(ctx) && !commissioner.SamePrincipal(records, principal, r.Principal)) {
			continue
		}
		return matchRetriedRecord(raw, principal, r, records)
	}
	return commissioner.Receipt{}, false, nil
}

func matchRetriedRecord(raw commissioner.RawCommand, principal string, prior commissioner.Record,
	records []commissioner.Record) (commissioner.Receipt, bool, error) {
	matches, err := commissioner.MatchesRetry(raw, principal, prior, records)
	if err != nil {
		return commissioner.Receipt{}, false, fmt.Errorf("match league retry: %w", err)
	}
	if !matches {
		return commissioner.Receipt{}, false, fmt.Errorf("league change refused: %w",
			commissioner.Refused(errors.New("this request was already used for a different change")))
	}
	return prior.Receipt, true, nil
}

// checkAppend runs every check a league change must pass before it is recorded, in order.
func (s *Store) checkAppend(ctx context.Context, raw commissioner.RawCommand, principal string, records []commissioner.Record,
	facts appendFacts, now time.Time) error {
	if err := checkCommissionerAppend(ctx, raw, principal, records, now); err != nil {
		return fmt.Errorf("check league version: %w", commissioner.Refused(err))
	}
	checks := []struct {
		what  string
		check func() error
	}{
		{"asset correction", func() error { return commissioner.CheckCorrectionAppend(raw, records, now) }},
		{"native correction", func() error { return commissioner.CheckOverrideAppend(raw, records, now) }},
		{"starting snapshot", func() error { return commissioner.CheckNativeAppend(raw, records) }},
		{"move from MFL", func() error { return commissioner.CheckCutoverAppend(raw, records) }},
		{"league change", func() error { return commissioner.CheckGovernanceAppend(raw, principal, records, now) }},
		{"league calendar", func() error { return commissioner.CheckCalendarAppend(raw, records, now) }},
		{"rookie draft", func() error {
			if principal == commissioner.DraftAutoPickPrincipal && raw.Command == commissioner.DraftPick {
				return commissioner.CheckAutoDraftPickAppend(raw, records, now, facts.players, facts.draft)
			}
			if principal == commissioner.DraftAutoPickPrincipal &&
				(raw.Command == commissioner.DraftNominate || raw.Command == commissioner.DraftBid) {
				return commissioner.CheckAutoAuctionAppend(raw, records, now, facts.players)
			}
			if err := commissioner.CheckAuctionPoolAppend(raw, records, now, facts.players); err != nil {
				return fmt.Errorf("auction pool: %w", err)
			}
			return commissioner.CheckDraftAppend(raw, records, now, facts.draft)
		}},
		{"league schedule", func() error { return commissioner.CheckScheduleAppend(raw, records) }},
		{"season rollover", func() error { return commissioner.CheckRolloverAppend(raw, records) }},
		{"league rules", func() error { return commissioner.CheckRulesAppend(raw, records, now) }},
		{"lineup", func() error {
			if principal == commissioner.LineupClockPrincipal {
				return commissioner.CheckAutomaticLineupAppend(raw, records, now, facts.lineup)
			}
			return commissioner.CheckLineupAppend(raw, records, now, facts.lineup)
		}},
		{"playoffs", func() error { return commissioner.CheckPlayoffAppend(raw, records, now, facts.lineup) }},
		{"statistic", func() error {
			if principal == commissioner.StatFeedPrincipal {
				return commissioner.CheckFeedStatAppend(raw, records, facts.stat)
			}
			return commissioner.CheckStatAppend(raw, records, facts.stat, now)
		}},
	}
	for _, c := range checks {
		if err := c.check(); err != nil {
			return fmt.Errorf("check %s: %w", c.what, err)
		}
	}
	return nil
}

// preparedCommand fills what Go owns on the command, validates it and fixes its retry identity. A dry run
// passes requireReason false and reports the missing reason itself.
func preparedCommand(raw commissioner.RawCommand, principal string,
	requireReason bool) (commissioner.RawCommand, string, error) {
	if raw.Args.HasMarketDecision() {
		return raw, "", fmt.Errorf("waiver and bid decisions are made by the app")
	}
	raw, err := raw.Prepared()
	if err != nil {
		return raw, "", fmt.Errorf("validate league change: %w", commissioner.Refused(err))
	}
	validate := raw.ValidatePreview
	if requireReason {
		validate = raw.Validate
	}
	if err := validate(); err != nil {
		return raw, "", fmt.Errorf("validate league change: %w", commissioner.Refused(err))
	}
	if strings.TrimSpace(principal) == "" {
		return raw, "", fmt.Errorf("your local identity is unavailable")
	}
	canonical, err := raw.Canonical(principal)
	if err != nil {
		return raw, "", fmt.Errorf("canonical league change: %w", err)
	}
	return raw, canonical, nil
}

// Backdating lets a commissioner perform an owner's roster move, not acquire
// unrelated powers such as overriding a trade reserved to the commissioner alone.
func timedCommandRole(raw commissioner.RawCommand, principal string, auth commissioner.Authorizer,
	records []commissioner.Record, now time.Time) (string, error) {
	role, originalErr := commandRole(raw, principal, auth, records)
	if raw.Command != commissioner.RosterCut && raw.Command != commissioner.RosterReserve && raw.Command != commissioner.TradeAccept &&
		raw.Command != commissioner.TradeOverride {
		return role, originalErr
	}
	at, err := raw.EffectiveTime(now)
	if err != nil {
		return "", fmt.Errorf("date roster authority: %w", err)
	}
	if !at.Before(now) {
		return role, originalErr
	}
	if raw.Command == commissioner.TradeOverride && role != "commissioner" {
		return "", fmt.Errorf("league change refused: %w", commissioner.Refused(errors.New("only a commissioner may backdate a trade override")))
	}
	permission := raw
	permission.Command, permission.Args = commissioner.CorrectRoster, commissioner.RawArgs{}
	commish, err := commandRole(permission, principal, auth, records)
	if err == nil {
		return commish, nil
	}
	if originalErr != nil {
		return "", fmt.Errorf("league change refused: %w", commissioner.Refused(errors.New("only a commissioner may backdate a roster change")))
	}
	// A retry of an owner's explicit receipt-time command is not a new backdated move.
	return role, nil
}

func commandRole(raw commissioner.RawCommand, principal string, auth commissioner.Authorizer,
	records []commissioner.Record) (string, error) {
	if clock, ok := auth.(clockReserveAuthorizer); ok {
		role, err := clock.Allow(raw.League, principal, raw.Command)
		if err != nil {
			return "", fmt.Errorf("authorize reserve clock: %w", err)
		}
		return role, nil
	}
	if clock, ok := auth.(clockLineupAuthorizer); ok {
		role, err := clock.allowRecords(raw, principal, records)
		if err != nil {
			return "", fmt.Errorf("authorize lineup clock: %w", err)
		}
		return role, nil
	}
	if principal == commissioner.StatFeedPrincipal && raw.Command == commissioner.StatApprove && auth != nil {
		role, err := auth.Allow(raw.League, principal, raw.Command)
		if err != nil {
			return "", fmt.Errorf("authorize stat feed: %w", err)
		}
		return role, nil
	}
	switch auth.(type) {
	case clockBidAuthorizer, clockWaiverAuthorizer, olineClockAuthorizer, clockDraftAuthorizer:
		// Automated writes use a stricter actor-and-command authorizer, not a human office permission.
		return authorizeCommandWithAuthorizer(raw, principal, auth)
	case autoPickDraftAuthorizer:
		return authorizeAutoPickDraft(raw, principal, auth, records)
	}
	if usesRecordAuthorization(raw.Command, auth) {
		return authorizeRecordCommand(raw, principal, auth, records)
	}
	return authorizeCommandWithAuthorizer(raw, principal, auth)
}

func usesRecordAuthorization(command string, auth commissioner.Authorizer) bool {
	_, known := commissioner.DeputyCommandRuleFor(command)
	return known || commissioner.TradeCommand(command) || auth == nil ||
		commissioner.OwnerWaiverAction(command) != "" || commissioner.OwnerBidAction(command) != ""
}

func authorizeRecordCommand(raw commissioner.RawCommand, principal string, auth commissioner.Authorizer,
	records []commissioner.Record) (string, error) {
	role, err := commissioner.AuthorizeRecords(raw, principal, records)
	if err != nil {
		return "", fmt.Errorf("league change refused: %w", commissioner.Refused(err))
	}
	if auth == nil {
		return role, nil
	}
	switch auth.(type) {
	case commissioner.GovernanceAuthorizer, *commissioner.GovernanceAuthorizer:
		return role, nil
	default:
		if _, err := auth.Allow(raw.League, principal, raw.Command); err != nil {
			return "", fmt.Errorf("league change refused: %w", commissioner.Refused(err))
		}
		return role, nil
	}
}

func authorizeCommandWithAuthorizer(raw commissioner.RawCommand, principal string,
	auth commissioner.Authorizer) (string, error) {
	role, err := auth.Allow(raw.League, principal, raw.Command)
	if err != nil {
		return "", fmt.Errorf("league change refused: %w", commissioner.Refused(err))
	}
	if role == "" {
		return "", fmt.Errorf("league change refused: %w",
			commissioner.Refused(errors.New("you do not have permission to make this league change")))
	}
	return role, nil
}

// appendRequest is one league change ready to be recorded, with the instant it is recorded at, the ledger
// it is appended to and, for a season rollover, its before-state and plan.
type appendRequest struct {
	deferRosterRestore         bool
	raw                        commissioner.RawCommand
	principal, role, canonical string
	at                         time.Time
	before                     *commissioner.RolloverBefore
	plan                       *commissioner.RolloverPlan
	records                    []commissioner.Record
}

func (s *Store) appendCommissioner(ctx context.Context, tx *sql.Tx, req appendRequest) (commissioner.Receipt, error) {
	receipt, _, _, err := s.appendCommissionerWithStamp(ctx, tx, req)
	return receipt, err
}

func (s *Store) appendCommissionerWithStamp(ctx context.Context, tx *sql.Tx, req appendRequest) (commissioner.Receipt, restoreLinkStamp, bool, error) {
	if err := commissioner.AdmitCredential(ctx, commissioner.Access{Principal: req.principal, League: req.raw.League,
		Operation: req.raw.Command, Mode: "execute", Raw: req.raw, Records: req.records}); err != nil {
		return commissioner.Receipt{}, restoreLinkStamp{}, false, fmt.Errorf("admit league change: %w", err)
	}
	return s.appendAdmittedCommissionerWithStamp(ctx, tx, req)
}

// appendAdmittedCommissioner writes an admitted command or its internally derived native start.
func (s *Store) appendAdmittedCommissioner(ctx context.Context, tx *sql.Tx, req appendRequest) (commissioner.Receipt, error) {
	receipt, _, _, err := s.appendAdmittedCommissionerWithStamp(ctx, tx, req)
	return receipt, err
}

func (s *Store) appendAdmittedCommissionerWithStamp(ctx context.Context, tx *sql.Tx, req appendRequest) (commissioner.Receipt, restoreLinkStamp, bool, error) {
	raw, principal, now := req.raw, req.principal, req.at
	hash := sha256.Sum256([]byte(req.canonical))
	request := viewRequestKey(ctx, commissioner.PrincipalFor(req.records, principal), raw.Request)
	identity := sha256.Sum256([]byte(raw.League + "\x00" + request))
	receipt := commissioner.Receipt{Entry: "act." + hex.EncodeToString(identity[:]), League: raw.League,
		Revision: int64(len(req.records)) + 1, RecordedAt: now, Plan: req.plan, Message: "Recorded in the league ledger."}
	definition, err := raw.EffectiveDefinition()
	if err != nil {
		return commissioner.Receipt{}, restoreLinkStamp{}, false, fmt.Errorf("define league change: %w", err)
	}
	raw.Gravity = definition.Gravity
	record := commissioner.Record{CommandVersion: commissioner.DurableCommandVersion,
		Command: raw, Principal: principal, Role: req.role, TokenAuditID: commissioner.TokenAuditID(ctx),
		Gravity: definition.Gravity, Canonical: req.canonical, Receipt: receipt, Before: req.before}
	if raw.Command == commissioner.ScheduleGenerate {
		record.GeneratedSchedule, err = commissioner.FreezeSchedule(raw, req.records)
		if err != nil {
			return commissioner.Receipt{}, restoreLinkStamp{}, false, fmt.Errorf("freeze league schedule: %w", err)
		}
	}
	effective, err := raw.EffectiveTime(now)
	if err != nil {
		return commissioner.Receipt{}, restoreLinkStamp{}, false, fmt.Errorf("date league change: %w", err)
	}
	event := LeagueEvent{ID: receipt.Entry, League: raw.League, Stream: commissioner.Stream,
		EffectiveAt: effective, RecordedAt: now, Actor: principal, Scope: raw.Visibility, Kind: raw.Command,
		Payload: EventPayload{Version: eventPayloadVersion, Commissioner: &record}, InputHash: hex.EncodeToString(hash[:]),
		CorrelationID: request, Supersedes: raw.Args.Entry}
	if _, err := s.insertEvent(ctx, tx, event, int64(len(req.records))); err != nil {
		return commissioner.Receipt{}, restoreLinkStamp{}, false, err
	}
	var stamp restoreLinkStamp
	var hasStamp bool
	if !req.deferRosterRestore {
		if commissioner.RosterRestoreInvariant(raw) {
			stamp, hasStamp, err = readRestoreLinkStamp(ctx, tx)
			if err != nil {
				return commissioner.Receipt{}, restoreLinkStamp{}, false, err
			}
			if hasStamp && !s.restoreLinkStampMatches(raw.League, stamp) {
				if err := refreshRosterRestoreIdentities(ctx, tx, raw.League); err != nil {
					return commissioner.Receipt{}, restoreLinkStamp{}, false, err
				}
			}
		} else {
			if err := saveRosterRestorePoint(ctx, tx, raw.League, append(slices.Clone(req.records), record)); err != nil {
				return commissioner.Receipt{}, restoreLinkStamp{}, false, err
			}
			stamp, hasStamp, err = readRestoreLinkStamp(ctx, tx)
			if err != nil {
				return commissioner.Receipt{}, restoreLinkStamp{}, false, err
			}
		}
	}
	return receipt, stamp, hasStamp, nil
}

func (s *Store) CommissionerLedger(ctx context.Context, league, principal string,
	auth commissioner.Authorizer) (commissioner.Ledger, error) {
	return s.CommissionerLedgerFiltered(ctx, league, principal, auth, commissioner.RawLedgerFilter{})
}

func (s *Store) CommissionerLedgerFiltered(ctx context.Context, league, principal string,
	auth commissioner.Authorizer, filter commissioner.RawLedgerFilter) (commissioner.Ledger, error) {
	if err := filter.Validate(); err != nil {
		return commissioner.Ledger{}, fmt.Errorf("validate ledger filters: %w", err)
	}
	records, err := s.nativeRecords(ctx, league)
	if err != nil {
		return commissioner.Ledger{}, err
	}
	if auth == nil {
		state, err := commissioner.GovernanceState(records)
		if err != nil {
			return commissioner.Ledger{}, fmt.Errorf("read league permissions: %w", err)
		}
		auth = commissioner.GovernanceAuthorizer{State: state}
	}
	reading, err := commissioner.FilteredReading(league, principal, records, auth, filter)
	if err != nil {
		return commissioner.Ledger{}, fmt.Errorf("read league ledger: %w", err)
	}
	reading.Revision = commissioner.ViewRevision(ctx, records, reading.Revision)
	return reading, nil
}

func (s *Store) CommissionerPeople(ctx context.Context, league, principal string) (commissioner.People, error) {
	records, err := s.SharedCommissionerRecords(ctx, league)
	if err != nil {
		return commissioner.People{}, err
	}
	people, err := commissioner.PeopleReading(league, principal, records)
	if err != nil {
		return commissioner.People{}, fmt.Errorf("read league people: %w", err)
	}
	people.Revision = commissioner.ViewRevision(ctx, records, people.Revision)
	return people, nil
}

type nativeLeagueRevision struct {
	revision int64
	names    []commissioner.NativeLeague
	loaded   bool
}

func (s *Store) NativeLeagues(ctx context.Context) ([]commissioner.NativeLeague, error) {
	tx, err := s.pools.Read().BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("read app leagues: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	var revision int64
	if err := tx.QueryRowContext(ctx, `SELECT (SELECT COALESCE(MAX(rowid),0) FROM league_event)+(SELECT COALESCE(MAX(sequence),0) FROM transfer_transition)`).Scan(&revision); err != nil {
		return nil, fmt.Errorf("read app league revision: %w", err)
	}
	s.leaguesMu.Lock()
	if s.leagues.loaded && s.leagues.revision == revision {
		names := slices.Clone(s.leagues.names)
		s.leaguesMu.Unlock()
		return names, nil
	}
	s.leaguesMu.Unlock()
	if s.leagueScanHook != nil {
		s.leagueScanHook()
	}
	rows, err := tx.QueryContext(ctx, `SELECT league,json_extract(payload,'$.commissioner.command.args.name') FROM league_event WHERE stream=? AND kind=? AND NOT EXISTS(SELECT 1 FROM transfer_current WHERE league=league_event.league AND state!='active') AND (NOT EXISTS(SELECT 1 FROM league_import WHERE league=league_event.league) OR EXISTS(SELECT 1 FROM transfer_current WHERE league=league_event.league AND state='active')) ORDER BY league`, commissioner.Stream, commissioner.Create)
	if err != nil {
		return nil, fmt.Errorf("read app leagues: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []commissioner.NativeLeague{}
	for rows.Next() {
		var league commissioner.NativeLeague
		if err := rows.Scan(&league.ID, &league.Name); err != nil {
			return nil, fmt.Errorf("read app league: %w", err)
		}
		out = append(out, league)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read app leagues: %w", err)
	}
	s.leaguesMu.Lock()
	if !s.leagues.loaded || revision > s.leagues.revision {
		s.leagues = nativeLeagueRevision{revision: revision, names: out, loaded: true}
	}
	s.leaguesMu.Unlock()
	return slices.Clone(out), nil
}

func (s *Store) CommissionerRules(ctx context.Context, league string) (commissioner.Rules, error) {
	records, err := s.SharedCommissionerRecords(ctx, league)
	if err != nil {
		return commissioner.Rules{}, err
	}
	reading, err := commissioner.RulesReading(league, records, s.now())
	if err != nil {
		return commissioner.Rules{}, fmt.Errorf("read league rules: %w", err)
	}
	reading.Revision = commissioner.ViewRevision(ctx, records, reading.Revision)
	return reading, nil
}

// CommissionerJobs reads the league's jobs as of the store's clock.
func (s *Store) CommissionerJobs(ctx context.Context, league string) (commissioner.Jobs, error) {
	records, err := s.SharedCommissionerRecords(ctx, league)
	if err != nil {
		return commissioner.Jobs{}, err
	}
	reading, err := commissioner.JobsReading(league, records, s.now())
	if err != nil {
		return commissioner.Jobs{}, fmt.Errorf("read league jobs: %w", err)
	}
	reading.Revision = commissioner.ViewRevision(ctx, records, reading.Revision)
	return reading, nil
}

// CommissionerNotes reads the posted notices and league notes from the ledger.
func (s *Store) CommissionerNotes(ctx context.Context, league string) (commissioner.LeagueNotes, error) {
	records, err := s.SharedCommissionerRecords(ctx, league)
	if err != nil {
		return commissioner.LeagueNotes{}, err
	}
	reading, err := commissioner.NotesReading(league, records)
	if err != nil {
		return commissioner.LeagueNotes{}, fmt.Errorf("read league notices: %w", err)
	}
	reading.Revision = commissioner.ViewRevision(ctx, records, reading.Revision)
	return reading, nil
}

// CommissionerDigests writes the digest sentences for the changes this principal may read about.
func (s *Store) CommissionerDigests(ctx context.Context, league, principal string,
	auth commissioner.Authorizer) (commissioner.Digests, error) {
	records, err := s.SharedCommissionerRecords(ctx, league)
	if err != nil {
		return commissioner.Digests{}, err
	}
	if auth == nil {
		state, err := commissioner.GovernanceState(records)
		if err != nil {
			return commissioner.Digests{}, fmt.Errorf("read league permissions: %w", err)
		}
		auth = commissioner.GovernanceAuthorizer{State: state}
	}
	reading, err := commissioner.DigestsReading(league, principal, records, auth)
	if err != nil {
		return commissioner.Digests{}, fmt.Errorf("read league digests: %w", err)
	}
	return reading, nil
}

// HeldCommissionerRecords is the league ledger as validated records from the revision-keyed cache, which
// carries the replay and people-state memos; readers that poll every second should use it.
func (s *Store) HeldCommissionerRecords(ctx context.Context, league string) ([]commissioner.Record, error) {
	return s.leagueRecords(ctx, league)
}

// SharedCommissionerRecords returns a shallow slice copy of the cached snapshot; its nested args, seeds
// and maps remain shared and read-only by contract. Use HeldCommissionerRecords when an owned deep copy is
// needed. Identity-resolved requests receive a private view. Pollers and readings use this method to avoid
// allocating a full ledger copy for each request.
func (s *Store) SharedCommissionerRecords(ctx context.Context, league string) ([]commissioner.Record, error) {
	ctx, err := s.linkedIdentities(ctx, league)
	if err != nil {
		return nil, err
	}
	tx, err := s.pools.Read().BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("read league records: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	return s.sharedTransactionRecords(ctx, tx, league)
}

func (s *Store) leagueRecords(ctx context.Context, league string) ([]commissioner.Record, error) {
	ctx, err := s.linkedIdentities(ctx, league)
	if err != nil {
		return nil, err
	}
	tx, err := s.pools.Read().BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("read league records: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	return s.transactionRecords(ctx, tx, league)
}

func prepareMarketAppend(raw *commissioner.RawCommand, principal string, records []commissioner.Record, now time.Time,
	facts nativecheck.Facts, zone *time.Location, env market.BidEnvironment) error {
	decisionAt, err := raw.EffectiveTime(now)
	if err != nil {
		return fmt.Errorf("date roster decision: %w", err)
	}
	if commissioner.RosterTimed(raw.Command) {
		now = decisionAt
	}
	if principal == commissioner.ReserveClockPrincipal {
		if err := market.PrepareDueReserve(raw, records, now, facts); err != nil {
			return fmt.Errorf("check automatic reserve return: %w", commissioner.Refused(err))
		}
		return nil
	}
	if principal == commissioner.OLineClockPrincipal {
		if err := checkPendingOLineAppend(*raw, records, now); err != nil {
			return err
		}
	}
	if err := commissioner.PrepareOLineClose(raw, records, now); err != nil {
		return fmt.Errorf("close O-Line auction: %w", commissioner.Refused(err))
	}
	if err := market.PrepareContractDecisionAppend(raw, records, now, facts, zone); err != nil {
		return fmt.Errorf("check contract decision: %w", commissioner.Refused(err))
	}
	if err := market.PrepareWaiverAppend(raw, principal, records, now, facts, zone); err != nil {
		return fmt.Errorf("check waiver action: %w", commissioner.Refused(err))
	}
	// The bid clock's scan is repeated here, under the append lock, against the current ledger.
	if principal == bidClockPrincipal {
		if err := market.CheckDueBid(*raw, records, now, facts); err != nil {
			return fmt.Errorf("check automatic bid award: %w", commissioner.Refused(err))
		}
	}
	if err := market.PrepareBidAppend(raw, records, now, facts, zone, env); err != nil {
		return fmt.Errorf("check bid action: %w", commissioner.Refused(err))
	}
	if err := market.PrepareTradeAppend(raw, principal, records, now, facts, zone); err != nil {
		return fmt.Errorf("check trade action: %w", commissioner.Refused(err))
	}
	return nil
}

// prepareCommissionerTrial prepares a private command copy with exactly the append decisions, without writing.
func (s *Store) prepareCommissionerTrial(ctx context.Context, raw *commissioner.RawCommand, principal string,
	records []commissioner.Record, now time.Time, facts nativecheck.Facts, zone *time.Location,
	gathered appendFacts) (*commissioner.RolloverBefore, *commissioner.RolloverPlan, error) {
	if err := prepareMarketAppend(raw, principal, records, now, facts, zone, gathered.bid); err != nil {
		return nil, nil, err
	}
	if err := commissioner.PrepareDraftAppend(raw, records, now, facts, gathered.draft); err != nil {
		return nil, nil, fmt.Errorf("check draft change: %w", commissioner.Refused(err))
	}
	return s.prepareRollover(ctx, *raw, records, now)
}

const (
	maxCachedLeagues = 16
	maxCachedRecords = 100_000
)

// commitRecordRevision stores entry under recordsMu unless another reader already cached a newer
// revision or an equal revision with the same tip ID.
func (s *Store) commitRecordRevision(league string, entry recordRevision) recordRevision {
	s.recordsMu.Lock()
	defer s.recordsMu.Unlock()
	if cur, ok := s.records[league]; ok {
		if cur.revision > entry.revision {
			return entry
		}
		if cur.revision == entry.revision && (cur.lastID == "" || cur.lastID == entry.lastID) {
			cur.used = s.nextRecordUse()
			s.records[league] = cur
			return cur
		}
	}
	s.storeRecordRevision(league, entry)
	return entry
}

// storeRecordRevision inserts entry into s.records with LRU eviction; caller holds recordsMu.
func (s *Store) storeRecordRevision(league string, entry recordRevision) {
	delete(s.records, league)
	if len(entry.records) > maxCachedRecords {
		return
	}
	retained := len(entry.records)
	for _, hit := range s.records {
		retained += len(hit.records)
	}
	for retained > maxCachedRecords || len(s.records) >= maxCachedLeagues {
		if len(s.records) == 0 {
			break
		}
		var oldestLeague string
		var oldestUsed uint64
		first := true
		for k, hit := range s.records {
			if first || hit.used < oldestUsed {
				oldestLeague, oldestUsed, first = k, hit.used, false
			}
		}
		retained -= len(s.records[oldestLeague].records)
		delete(s.records, oldestLeague)
	}
	if s.records == nil {
		s.records = map[string]recordRevision{}
	}
	entry.used = s.nextRecordUse()
	s.records[league] = entry
}
