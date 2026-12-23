// Package envelope keeps plans separate from MFL truth: an envelope is a planned move whose state
// changes only through the transition table, and "Ready" means the app checked it, never that MFL
// accepted it. The core performs no I/O. internal/store/mflref/moves owns the append-only SQLite
// envelope and audit tables.
package envelope

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/domain"
	"github.com/secureprospective/TheWarRoom/internal/leaguefeed"
	"github.com/secureprospective/TheWarRoom/internal/playerid"
	"github.com/secureprospective/TheWarRoom/internal/snapshot"
)

const RemovePlanNote = "Removed by you before it was handed off."

type State string

const (
	Draft         State = "draft"
	Blocked       State = "blocked"
	Ready         State = "ready"
	HandedOff     State = "handed_off"
	NotYetDone    State = "not_yet_done"
	Landed        State = "landed"
	NotVerified   State = "not_verified"
	Failed        State = "failed"
	Stale         State = "stale"
	DOTReview     State = "dot_review"
	BidPending    State = "bid_pending"
	WaiverPending State = "waiver_pending"
	// AwardedOffApp is a bid that went to someone else, or whose window closed: the end of the
	// plan, not a failure.
	AwardedOffApp State = "awarded_off_app"
	// Withdrawn is a plan the owner dropped, before completing its off-app action
	// and not posting: the end of the plan, kept in History.
	Withdrawn State = "withdrawn"
)

type Event string

const (
	ChecksPass    Event = "checks_pass"
	ChecksBlock   Event = "checks_block"
	HandOff       Event = "hand_off"
	NoChange      Event = "no_change"
	Match         Event = "match"
	Partial       Event = "partial"
	Contradiction Event = "contradiction"
	Invalidate    Event = "invalidate"
	Rebase        Event = "rebase"
	AwaitDOT      Event = "await_dot"
	AwaitBid      Event = "await_bid"
	AwaitWaiver   Event = "await_waiver"

	AwardedElsewhere Event = "awarded_elsewhere"
	Withdraw         Event = "withdraw"
)

type Gravity string

const (
	G0 Gravity = "G0"
	G1 Gravity = "G1"
	G2 Gravity = "G2"
	G3 Gravity = "G3"
)

type UndoClass string

const (
	Instant      UndoClass = "instant"
	Reversible   UndoClass = "reversible"
	Irreversible UndoClass = "irreversible"
)

// TargetKind says whether the MFL page for an intent is known. Unmapped targets never leave
// draft or blocked (spec §6: "MFL target not verified"). A manual target has no page to open:
// the owner finishes it by hand elsewhere (a ProBoards post), so it carries no URL.
type TargetKind string

const (
	Mapped   TargetKind = "mapped"
	Unmapped TargetKind = "unmapped"
	Manual   TargetKind = "manual"
)

type Target struct {
	Kind TargetKind `json:"kind"`
	URL  string     `json:"url,omitempty"`
}

// ts_type: PlayerID marshals as its string form; without it Wails emits an undefined TS type.
type Subject struct {
	Players []playerid.PlayerID `json:"players" ts_type:"string[]"`
	Picks   []string            `json:"picks"`
}

// ExpectedLineup is a lineup.set plan: the week's drafted starters, and MFL's saved starters
// when it was drafted (a landing must differ from that baseline to prove a new submission).
type ExpectedLineup struct {
	Week     int                 `json:"week"`
	Starters []playerid.PlayerID `json:"starters" ts_type:"string[]"`
	Baseline []playerid.PlayerID `json:"baseline" ts_type:"string[]"`
}

// ExpectedChange is what the landing predicate looks for: a roster status change (roster.ir)
// or a lineup (lineup.set), or both sides of a trade (trade.accept).
type ExpectedChange struct {
	Trade        *ExpectedTrade      `json:"trade,omitempty"`
	Lineup       *ExpectedLineup     `json:"lineup,omitempty"`
	Player       playerid.PlayerID   `json:"player,omitempty,omitzero" ts_type:"string"`
	RosterStatus domain.RosterStatus `json:"rosterStatus,omitempty"`
}

type Spec struct {
	Intent      string         `json:"intent"`
	LeagueID    string         `json:"leagueId"`
	FranchiseID string         `json:"franchiseId"`
	Subject     Subject        `json:"subject"`
	Expected    ExpectedChange `json:"expected"`
	Gravity     Gravity        `json:"gravity"`
	Undo        UndoClass      `json:"undo"`
	Target      Target         `json:"target"`
	Deadline    *time.Time     `json:"deadline,omitempty"`
}

type AuditEntry struct {
	At    time.Time `json:"at"`
	From  State     `json:"from"`
	Event Event     `json:"event"`
	To    State     `json:"to"`
	Note  string    `json:"note"`
}

type AssetLabel struct {
	Token string `json:"token"`
	Name  string `json:"name"`
}

type Receipt struct {
	TradeAssets   []AssetLabel `json:"tradeAssets,omitempty"`
	CorrelationID string       `json:"correlationId"`
	Spec          Spec         `json:"spec"`
	State         State        `json:"state"`
	Audit         []AuditEntry `json:"audit"`
}

// Envelope has no exported fields; construction and restoration validate every transition.
type Envelope struct {
	id      string
	spec    Spec
	state   State
	created time.Time
	audit   []AuditEntry
}

type ErrIllegalTransition struct {
	From  State
	Event Event
}

func (e ErrIllegalTransition) Error() string {
	return fmt.Sprintf("envelope: illegal %s from %s", e.Event, e.From)
}

// ErrStaleObservation rejects evidence that is not newer than the hand-off; it changes nothing.
var ErrStaleObservation = errors.New("envelope: observation is not newer than the hand-off")

func New(at time.Time, spec Spec, generate func() string) (Envelope, error) {
	if err := validateSpec(spec); err != nil {
		return Envelope{}, err
	}
	if at.IsZero() || generate == nil {
		return Envelope{}, fmt.Errorf("envelope: timestamp and ID generator required")
	}
	id := generate()
	if strings.TrimSpace(id) == "" {
		return Envelope{}, fmt.Errorf("envelope: empty correlation ID")
	}
	return Envelope{id: id, spec: cloneSpec(spec), state: Draft, created: at.UTC(), audit: []AuditEntry{}}, nil
}

func validateSpec(s Spec) error {
	if s.Intent == "" || s.LeagueID == "" || s.FranchiseID == "" {
		return fmt.Errorf("envelope: intent and scope required")
	}
	if err := validateExpected(s); err != nil {
		return err
	}
	if !slices.Contains([]Gravity{G0, G1, G2, G3}, s.Gravity) ||
		!slices.Contains([]UndoClass{Instant, Reversible, Irreversible}, s.Undo) {
		return fmt.Errorf("envelope: invalid gravity or undo class")
	}
	for _, p := range s.Subject.Players {
		if p.String() == "" {
			return fmt.Errorf("envelope: empty subject player")
		}
	}
	return validateTarget(s.Target)
}

func validateTarget(target Target) error {
	if (target.Kind == Unmapped || target.Kind == Manual) && target.URL == "" {
		return nil
	}
	u, err := url.Parse(target.URL)
	if err != nil {
		return fmt.Errorf("envelope: target URL: %w", err)
	}
	if target.Kind != Mapped || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return fmt.Errorf("envelope: mapped HTTPS target or unmapped target required")
	}
	return nil
}

func cloneSpec(s Spec) Spec {
	s.Subject.Players = append([]playerid.PlayerID{}, s.Subject.Players...)
	s.Subject.Picks = append([]string{}, s.Subject.Picks...)
	if s.Expected.Trade != nil {
		t := *s.Expected.Trade
		t.OfferingGives = append([]string{}, t.OfferingGives...)
		t.AcceptingGives = append([]string{}, t.AcceptingGives...)
		s.Expected.Trade = &t
	}
	if s.Expected.Lineup != nil {
		l := *s.Expected.Lineup
		// Never nil: the receipt contract is a JSON array, even for an unknown baseline.
		l.Starters = append([]playerid.PlayerID{}, l.Starters...)
		l.Baseline = append([]playerid.PlayerID{}, l.Baseline...)
		s.Expected.Lineup = &l
	}
	if s.Deadline != nil {
		d := s.Deadline.UTC()
		s.Deadline = &d
	}
	return s
}

func (e Envelope) Receipt() Receipt {
	return Receipt{CorrelationID: e.id, Spec: cloneSpec(e.spec), State: e.state,
		Audit: append([]AuditEntry{}, e.audit...)}
}

func (e Envelope) State() State { return e.state }

type step struct {
	From  State
	Event Event
}

// transitions returns the whole state machine. After hand-off, observation drives the envelope: a
// matching change lands it, a partial one is Not verified, a contradiction fails it. A trade,
// bid or waiver claim that MFL has accepted but not yet resolved waits in its named stage. A bid
// that went to someone else ends in AwardedOffApp. A bid plan not yet posted ends in Withdrawn.
func transitions() map[step]State {
	t := map[step]State{
		{Draft, ChecksPass}: Ready, {Draft, ChecksBlock}: Blocked,
		{Blocked, ChecksPass}: Ready, {Blocked, ChecksBlock}: Blocked,
		{Ready, HandOff}: HandedOff, {Ready, Invalidate}: Stale, {Blocked, Invalidate}: Stale,
		{Stale, Rebase}: Draft, {Failed, Rebase}: Draft,
		{Landed, Invalidate}: Landed,
	}
	pending := map[Event]State{AwaitDOT: DOTReview, AwaitBid: BidPending, AwaitWaiver: WaiverPending}
	for _, s := range []State{HandedOff, NotYetDone, NotVerified} {
		t[step{s, NoChange}] = NotYetDone
		for event, stage := range pending {
			t[step{s, event}] = stage
		}
	}
	for _, s := range []State{HandedOff, NotYetDone, NotVerified, DOTReview, BidPending, WaiverPending} {
		t[step{s, Match}], t[step{s, Partial}] = Landed, NotVerified
		t[step{s, Contradiction}], t[step{s, Invalidate}] = Failed, Stale
	}
	for _, stage := range pending {
		t[step{stage, NoChange}] = stage
	}
	for _, s := range []State{HandedOff, NotYetDone, NotVerified, BidPending} {
		t[step{s, AwardedElsewhere}] = AwardedOffApp
	}
	for _, s := range []State{Draft, Blocked, Ready, HandedOff, NotYetDone, NotVerified, BidPending, Stale} {
		t[step{s, Withdraw}] = Withdrawn
	}
	return t
}

func (e Envelope) move(at time.Time, event Event, note string) (Envelope, error) {
	illegal := ErrIllegalTransition{From: e.state, Event: event}
	if e.id == "" || at.IsZero() || at.Before(e.created) ||
		(len(e.audit) > 0 && at.Before(e.audit[len(e.audit)-1].At)) {
		return Envelope{}, illegal
	}
	to, ok := transitions()[step{e.state, event}]
	if !ok || (e.spec.Target.Kind == Unmapped && to != Draft && to != Blocked) {
		return Envelope{}, illegal
	}
	next := e
	next.audit = append(append([]AuditEntry{}, e.audit...),
		AuditEntry{At: at.UTC(), From: e.state, Event: event, To: to, Note: note})
	next.state = to
	return next, nil
}

func (e Envelope) HandOff(at time.Time) (Envelope, error) {
	return e.handOff(at, "MFL opened; acceptance not verified")
}

// HandOffManual records a hand-off the owner completes by hand: the note says where. Only a
// manual target may use it.
func (e Envelope) HandOffManual(at time.Time, note string) (Envelope, error) {
	if e.spec.Target.Kind != Manual {
		return Envelope{}, ErrIllegalTransition{From: e.state, Event: HandOff}
	}
	return e.handOff(at, note)
}

func (e Envelope) handOff(at time.Time, note string) (Envelope, error) {
	if e.spec.Deadline != nil && at.After(*e.spec.Deadline) {
		return Envelope{}, ErrIllegalTransition{From: e.state, Event: HandOff}
	}
	return e.move(at, HandOff, note)
}

func (e Envelope) Invalidate(at time.Time, note string) (Envelope, error) {
	return e.move(at, Invalidate, note)
}

// WithdrawBid ends the local plan; it cannot take a post down from ProBoards.
func (e Envelope) WithdrawBid(at time.Time, note string) (Envelope, error) {
	if e.spec.Intent != BidIntent {
		return Envelope{}, ErrIllegalTransition{From: e.state, Event: Withdraw}
	}
	return e.move(at, Withdraw, note)
}

func (e Envelope) ID() string { return e.id }

func (e Envelope) Created() time.Time { return e.created }

// Restore rebuilds a stored envelope by replaying its audit through the transition table; a
// history the table cannot produce is an error naming the entry, never repaired.
func Restore(id string, created time.Time, spec Spec, audit []AuditEntry) (Envelope, error) {
	// Old move-log rows are append-only. Normalize only while reading, never at a command door.
	switch spec.Intent {
	case "lineup.set":
		spec.Intent = "mfl.lineup.set"
	case "trade.accept":
		spec.Intent = "mfl.trade.accept"
	}
	e, err := New(created, spec, func() string { return id })
	if err != nil {
		return Envelope{}, fmt.Errorf("envelope: restore construction: %w", err)
	}
	for i, entry := range audit {
		if entry.From != e.state {
			return Envelope{}, fmt.Errorf("envelope: restore entry %d: from %s, want %s", i, entry.From, e.state)
		}
		next, err := e.move(entry.At, entry.Event, entry.Note)
		if err != nil {
			return Envelope{}, fmt.Errorf("envelope: restore entry %d: %w", i, err)
		}
		if next.state != entry.To {
			return Envelope{}, fmt.Errorf("envelope: restore entry %d: to %s, want %s", i, entry.To, next.state)
		}
		e = next
	}
	return e, nil
}

// WithdrawLineup ends only the local lineup plan, never a lineup already saved on MFL.
func (e Envelope) WithdrawLineup(at time.Time) (Envelope, error) {
	if e.spec.Intent != "mfl.lineup.set" {
		return Envelope{}, ErrIllegalTransition{From: e.state, Event: Withdraw}
	}
	return e.move(at, Withdraw, RemovePlanNote)
}

// ValidateMoveURL accepts only an HTTPS address on an MFL host, with no user info: the one kind of page a plan
// may ask the owner's browser to open.
func ValidateMoveURL(target string) error {
	u, err := url.Parse(target)
	if err != nil {
		return fmt.Errorf("move URL: %w", err)
	}
	host := strings.ToLower(u.Hostname())
	if u.Scheme != "https" || u.User != nil ||
		(host != "myfantasyleague.com" && !strings.HasSuffix(host, ".myfantasyleague.com")) {
		return fmt.Errorf("move URL: HTTPS MFL host without user info required")
	}
	return nil
}

const (
	CutIntent    = "roster.drop"
	BuyoutIntent = "roster.buyout"
)

func IsRelease(intent string) bool { return intent == CutIntent || intent == BuyoutIntent }

func IsContract(intent string) bool {
	return slices.Contains([]string{"rfa.tender", "fa.resign", "contract.tag", "contract.extend", "contract.restructure"}, intent)
}

func IsTrade(intent string) bool {
	return slices.Contains([]string{"mfl.trade.accept", "trade.propose", "trade.reject", "trade.revoke"}, intent)
}

type ExpectedTrade struct {
	TradeID        string   `json:"tradeId"`
	Offering       string   `json:"offering"`
	Accepting      string   `json:"accepting"`
	OfferingGives  []string `json:"offeringGives"`
	AcceptingGives []string `json:"acceptingGives"`
}

func tradeSubject(t ExpectedTrade) (Subject, error) {
	out := Subject{Players: []playerid.PlayerID{}, Picks: []string{}}
	for _, token := range append(slices.Clone(t.OfferingGives), t.AcceptingGives...) {
		assets, err := leaguefeed.ParseAssets(token)
		if err != nil {
			return Subject{}, fmt.Errorf("trade subject: %w", err)
		}
		if len(assets) != 1 || assets[0].BlindBidCents != nil {
			return Subject{}, fmt.Errorf("trade subject: player or pick required")
		}
		if assets[0].Player != nil {
			out.Players = append(out.Players, *assets[0].Player)
		} else {
			out.Picks = append(out.Picks, leaguefeed.AssetToken(assets[0]))
		}
	}
	return out, nil
}

func validateTradeExpected(s Spec) error {
	t := s.Expected.Trade
	if t == nil || !validTradeIntentScope(s.Intent, *t, s.FranchiseID) ||
		s.Expected.Lineup != nil || !s.Expected.Player.IsZero() || s.Expected.RosterStatus != "" {
		return fmt.Errorf("envelope: trade requires both sides and accepting franchise, without other changes")
	}
	subject, err := tradeSubject(*t)
	if err != nil {
		return fmt.Errorf("envelope: %w", err)
	}
	if !samePlayers(subject.Players, s.Subject.Players) || !sameTokens(subject.Picks, s.Subject.Picks) ||
		len(subject.Players) != len(s.Subject.Players) || len(subject.Picks) != len(s.Subject.Picks) {
		return fmt.Errorf("envelope: trade subjects must equal both full asset sets")
	}
	return nil
}

func validTradeIntentScope(intent string, t ExpectedTrade, mine string) bool {
	if intent == "mfl.trade.accept" || intent == "trade.reject" {
		return validTradeScope(t, mine)
	}
	return t.TradeID != "" && t.Offering == mine && t.Accepting != "" && t.Accepting != mine &&
		len(t.OfferingGives) > 0 && len(t.AcceptingGives) > 0
}

func validTradeScope(t ExpectedTrade, franchiseID string) bool {
	return t.TradeID != "" && t.Offering != "" && t.Accepting != "" &&
		t.Offering != t.Accepting && franchiseID == t.Accepting &&
		len(t.OfferingGives) > 0 && len(t.AcceptingGives) > 0
}

func canonicalTokens(tokens []string) ([]string, error) {
	out := make([]string, 0, len(tokens))
	for _, token := range tokens {
		assets, err := leaguefeed.ParseAssets(token)
		if err != nil {
			return nil, fmt.Errorf("canonical trade token: %w", err)
		}
		if len(assets) != 1 {
			return nil, fmt.Errorf("canonical trade token: one asset required")
		}
		out = append(out, leaguefeed.AssetToken(assets[0]))
	}
	return out, nil
}

func sameTokens(a, b []string) bool {
	left, err := canonicalTokens(a)
	if err != nil {
		return false
	}
	right, err := canonicalTokens(b)
	if err != nil {
		return false
	}
	slices.Sort(left)
	slices.Sort(right)
	return slices.Equal(slices.Compact(left), slices.Compact(right))
}

func reasonNote(reasons []string) string {
	parts := make([]string, 0, len(reasons))
	for _, reason := range reasons {
		if text := strings.TrimRight(reason, ".; "); text != "" {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, ". ")
}

type CheckResult struct {
	Blocked bool
	Note    string
}

type Check interface {
	Evaluate(Spec, snapshot.Snapshot) CheckResult
}

func (e Envelope) Check(at time.Time, snap snapshot.Snapshot, check Check) (Envelope, error) {
	if check == nil {
		return Envelope{}, fmt.Errorf("envelope: check required")
	}
	result := check.Evaluate(cloneSpec(e.spec), snap)
	if e.spec.Deadline != nil && at.After(*e.spec.Deadline) {
		result = CheckResult{Blocked: true, Note: "supplied deadline passed"}
	}
	if e.spec.Target.Kind == Unmapped {
		result = CheckResult{Blocked: true, Note: strings.TrimPrefix(result.Note+"; MFL target not verified", "; ")}
	}
	event := ChecksPass
	if result.Blocked {
		event = ChecksBlock
	}
	return e.move(at, event, result.Note)
}

type Source string

const (
	Rosters       Source = "rosters"
	Contracts     Source = "contracts"
	Transactions  Source = "transactions"
	Lineups       Source = "lineups"
	PendingTrades Source = "pendingTrades"
)

type Observation struct {
	HandedOffAt   time.Time
	LeagueID      string
	Rosters       snapshot.Sourced[[]snapshot.Roster]
	Transactions  snapshot.Sourced[[]leaguefeed.Transaction]
	Lineups       snapshot.Sourced[leaguefeed.Lineups]
	PendingTrades snapshot.Sourced[[]leaguefeed.PendingTrade]
	TradeProposed bool
}

type Verdict struct {
	Event Event
	Note  string
}

type Predicate interface {
	Evaluate(Spec, Observation) Verdict
	Sources() []Source
}
