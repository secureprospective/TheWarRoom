package commissioner

import (
	"errors"
	"fmt"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/domain"
	"github.com/secureprospective/TheWarRoom/internal/engine/rookiedraft"
	"github.com/secureprospective/TheWarRoom/internal/governance"
	"github.com/secureprospective/TheWarRoom/internal/playerid"
)

// The live startup auction (docs/specs/auction-draft.md). Owners nominate and bid as league records; the
// app records each sale when its bid clock runs out, and the sale signs the player at the winning bid.
const (
	DraftNominate = "draft.nominate"
	DraftBid      = "draft.bid"
	DraftSale     = "draft.sale"
)

func auctionCommand(command string) bool {
	return command == DraftNominate || command == DraftBid || command == DraftSale
}

func (a RawDraftAct) keptAuction(command string) (RawDraftAct, error) {
	if blank(a.Franchise) || blank(a.Player) || a.Amount <= 0 {
		return a, fmt.Errorf("choose your franchise, a player and an amount")
	}
	kept := RawDraftAct{Franchise: a.Franchise, Player: a.Player, Amount: a.Amount}
	if command == DraftSale {
		kept.Years = a.Years
	}
	return kept, nil
}

// AuctionReading is the auction as it stands, with its setup, for the room and the worker.
type AuctionReading struct {
	Setup   rookiedraft.AuctionSetup
	Auction rookiedraft.Auction
	// Recorded is how many sales are already league records.
	Recorded int
	Season   int
	Side     string
}

// readAuctionWithBasis replays the startup auction using an already-computed startup basis.
// Setup rules are always read as they stood when the draft opened so later rule changes cannot alter
// the auction's quotas, clocks, or cap checks.
func readAuctionWithBasis(records []Record, basis draftBasis, at time.Time) (AuctionReading, bool, error) {
	open, opened := startupOpened(records, basis.key)
	if !opened {
		return AuctionReading{}, false, nil
	}
	rules, err := RulesNow(records, open.Receipt.RecordedAt)
	if err != nil {
		return AuctionReading{}, false, err
	}
	if !rookiedraft.Auctioned(rules.Draft) {
		return AuctionReading{}, false, nil
	}
	basis.rules = rules
	order, charges, sb, err := auctionBasis(records, basis, open.Receipt.RecordedAt)
	if err != nil {
		return AuctionReading{}, true, err
	}
	setup, err := rookiedraft.NewAuctionSetup(rules, order, sb, charges)
	if err != nil {
		return AuctionReading{}, true, fmt.Errorf("set up the startup auction: %w", err)
	}
	acts, recorded := auctionActs(records, basis.key, at)
	auction, err := rookiedraft.ReplayAuction(setup, open.Receipt.RecordedAt, at, acts)
	if err != nil {
		return AuctionReading{}, true, fmt.Errorf("replay the startup auction: %w", err)
	}
	return AuctionReading{Setup: setup, Auction: auction, Recorded: recorded, Season: basis.key.Season, Side: basis.key.Side},
		true, nil
}

// ReadAuction replays the startup auction at an instant. ok is false when the startup draft has not
// opened or opened without an auction.
func ReadAuction(records []Record, key DraftKey, at time.Time) (AuctionReading, bool, error) {
	open, opened := startupOpened(records, key)
	if !opened {
		return AuctionReading{}, false, nil
	}
	rules, err := RulesNow(records, open.Receipt.RecordedAt)
	if err != nil {
		return AuctionReading{}, false, err
	}
	if !rookiedraft.Auctioned(rules.Draft) {
		return AuctionReading{}, false, nil
	}
	basis, ready, err := startupBasis(records, key, open.Receipt.RecordedAt)
	if err != nil {
		return AuctionReading{}, true, err
	}
	if !ready {
		return AuctionReading{}, true, errors.New(basis.words)
	}
	return readAuctionWithBasis(records, basis, at)
}

// auctionBasis is the nomination order (the startup draft's first round) and each team's players and cap
// charges when the draft opened.
func auctionBasis(records []Record, basis draftBasis, at time.Time) ([]string, map[string][]domain.Money,
	rookiedraft.SelectionBasis, error) {
	if len(basis.order) == 0 {
		return nil, nil, rookiedraft.SelectionBasis{}, errors.New("the startup draft has no order yet")
	}
	order := make([]string, 0, len(basis.order[0].Picks))
	for _, p := range basis.order[0].Picks {
		order = append(order, p.Owner)
	}
	out := rookiedraft.SelectionBasis{Local: time.UTC}
	charges := map[string][]domain.Money{}
	assets, err := NativeAssetsReading(records[0].Command.League, RecordsThrough(records, at))
	if err != nil || !assets.Seeded {
		return order, charges, out, err
	}
	for _, p := range assets.Snapshot.Players {
		if assets.Snapshot.SideOf(p.Franchise) == basis.key.Side {
			out.Players = append(out.Players, rookiedraft.PlayerContract{ID: p.ID, Franchise: p.Franchise,
				Salary: p.Salary, Status: p.Status})
		}
	}
	for _, c := range assets.Snapshot.Adjustments {
		if c.Season == 0 || c.Season == basis.rules.Season {
			charges[c.Franchise] = append(charges[c.Franchise], c.Amount)
		}
	}
	return order, charges, out, nil
}

// auctionActs are the recorded nominations and bids through at, and how many sales are recorded.
func auctionActs(records []Record, key DraftKey, at time.Time) ([]rookiedraft.AuctionAct, int) {
	var acts []rookiedraft.AuctionAct
	sales := 0
	through := RecordsThrough(records, at)
	// A restore sets aside the nominations, bids and sales after its point (setAsideByDraftRestores).
	active := Replay(through).Active
	for _, r := range through {
		d := r.Command.Args.Draft
		if d == nil || d.Act == nil || d.key() != key || !active[r.Receipt.Entry] {
			continue
		}
		act := rookiedraft.AuctionAct{At: r.Receipt.RecordedAt, Franchise: d.Act.Franchise, Player: d.Act.Player,
			Amount: domain.Money(d.Act.Amount)}
		switch r.Command.Command {
		case DraftNominate:
			act.Kind = rookiedraft.Nominate
		case DraftBid:
			act.Kind = rookiedraft.Bid
		case DraftSale:
			sales++
			continue
		case DraftTimer:
			if act.Kind = timerAuctionAct(d.Act.Timer); act.Kind == "" {
				continue
			}
		case DraftRevert:
			act.Kind, act.Since = rookiedraft.AuctionRestart, checkpointTime(records, d.Act.To)
			act.Hold = r.Command.Args.DraftOutcome != nil && r.Command.Args.DraftOutcome.Held
		default:
			continue
		}
		acts = append(acts, act)
	}
	return acts, sales
}

// prepareAuctionRestore fixes, when a restore is recorded, whether the commissioner had the startup auction
// paused: the restore sets that pause aside with everything after its point, yet the auction stays paused
// (Lab 11-30: an undo made while paused started the clocks again). It is fixed in the record, not worked
// out on replay, so restores recorded before this rule replay as they happened.
func prepareAuctionRestore(raw *RawCommand, records []Record, now time.Time) {
	d := raw.Args.Draft
	if d == nil || !d.Startup {
		return
	}
	r, ok, err := ReadAuction(records, d.key(), now)
	if err == nil && ok && !r.Auction.Done && r.Auction.Paused {
		raw.Args.DraftOutcome = &DraftOutcome{Held: true}
	}
}

// timerAuctionAct is the auction's step for the commissioner's draft clock control: pause and resume stop
// and restart whichever auction clock is running. Setting a time is for picks: the auction's clocks are
// league settings.
func timerAuctionAct(timer string) rookiedraft.AuctionActKind {
	switch timer {
	case TimerPause:
		return rookiedraft.AuctionStop
	case TimerResume:
		return rookiedraft.AuctionGo
	case TimerEnd:
		return rookiedraft.EndAuction
	}
	return ""
}

// checkAuctionStep checks a step of a running startup auction: a nomination, bid or sale, or the
// commissioner pausing or resuming it. auction is false for every other draft change.
func checkAuctionStep(raw RawCommand, records []Record, at time.Time) (bool, error) {
	if auctionCommand(raw.Command) {
		return true, checkAuctionAppend(raw, records, at)
	}
	if raw.Command != DraftTimer {
		return false, nil
	}
	auction, err := checkAuctionTimer(raw, records, at)
	if !auction && raw.Args.Draft != nil && raw.Args.Draft.Act != nil && raw.Args.Draft.Act.Timer == TimerEnd {
		return true, errors.New("only a running auction can be ended early; close the draft instead")
	}
	return auction, err
}

// checkAuctionTimer checks a pause or resume of a running startup auction; ok is false when the startup
// draft has no auction running (none, or its picks phase), so the clock control works the picks.
func checkAuctionTimer(raw RawCommand, records []Record, at time.Time) (bool, error) {
	d := raw.Args.Draft
	if d == nil || !d.Startup || d.Act == nil {
		return false, nil
	}
	key := d.key()
	reading, ok, err := ReadAuction(records, key, at)
	if err != nil || !ok {
		return false, nil //nolint:nilerr // No readable auction: the picks' own check answers.
	}
	if _, _, finished := auctionFinished(records, key, at); finished {
		return false, nil
	}
	kind := timerAuctionAct(d.Act.Timer)
	if kind == "" {
		return true, errors.New("the auction's bid and nomination clocks are league settings: pause or resume it here")
	}
	acts, _ := auctionActs(records, key, at)
	open, _ := startupOpened(records, key)
	//nolint:wrapcheck // The engine's words are the commissioner's: "the auction is not paused".
	return true, rookiedraft.CheckAuctionAct(reading.Setup, open.Receipt.RecordedAt, acts,
		rookiedraft.AuctionAct{Kind: kind, At: at})
}

// checkAuctionAppend replays the auction with the new step at its instant, so every bidding rule refuses
// in the engine's words; a sale must be the next one the clock has made and not yet recorded.
func checkAuctionAppend(raw RawCommand, records []Record, at time.Time) error {
	d := raw.Args.Draft
	key := d.key()
	if _, closed := closeRecord(records, key); closed {
		return fmt.Errorf("the %s is closed", d.noun())
	}
	reading, ok, err := ReadAuction(records, key, at)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("this league's startup draft has no auction open")
	}
	if raw.Command == DraftSale {
		sales := reading.Auction.Sales
		if reading.Recorded >= len(sales) {
			return errors.New("no sale is due: the bid clock is still running")
		}
		due := sales[reading.Recorded]
		if due.Player != d.Act.Player || due.Franchise != d.Act.Franchise || int64(due.Salary) != d.Act.Amount ||
			d.Act.Years != startupYears(records, at) {
			return errors.New("the sale no longer matches the auction")
		}
		return nil
	}
	kind := rookiedraft.Bid
	if raw.Command == DraftNominate {
		kind = rookiedraft.Nominate
		if err := nominable(records, key, d.Act.Player, at); err != nil {
			return err
		}
	}
	acts, _ := auctionActs(records, key, at)
	open, _ := startupOpened(records, key)
	next := rookiedraft.AuctionAct{Kind: kind, At: at, Franchise: d.Act.Franchise, Player: d.Act.Player,
		Amount: domain.Money(d.Act.Amount)}
	if err := rookiedraft.CheckAuctionAct(reading.Setup, open.Receipt.RecordedAt, acts, next); err != nil {
		return fmt.Errorf("%w", err)
	}
	return nil
}

// authorizeAuction lets an owner nominate and bid only for the franchise they hold; only the app records a
// sale, and the app nominates and bids for computer teams.
func authorizeAuction(state governance.State, raw RawCommand, principal string) (string, error) {
	d := raw.Args.Draft
	if raw.Command == DraftSale {
		if principal != DraftAutoPickPrincipal {
			return "", errors.New("a sale is recorded by the app when the bid clock runs out")
		}
		return "app", nil
	}
	if principal == DraftAutoPickPrincipal {
		// The app nominates and bids for computer teams; CheckAutoAuctionAppend holds it to exactly those turns.
		return "automatic", nil
	}
	if d == nil || d.Act == nil ||
		!state.HoldsSeat(governance.FranchiseID(d.Act.Franchise), governance.Principal(principal)) {
		return "", errors.New("you may nominate and bid only for your own franchise")
	}
	return "owner", nil
}

func auctionLabel(command string, d *RawDraftArgs) string {
	amount := domain.Money(d.Act.Amount).String()
	switch command {
	case DraftNominate:
		return fmt.Sprintf("%s put player %s up for auction at %s", d.Act.Franchise, d.Act.Player, amount)
	case DraftBid:
		return fmt.Sprintf("%s bid %s for player %s", d.Act.Franchise, amount, d.Act.Player)
	}
	// "player <id>" is swapped for the name where the reader knows it (namedLabel).
	return fmt.Sprintf("Sold: player %s to %s for %s", d.Act.Player, d.Act.Franchise, amount)
}

// AuctionRunningFor is whether a commissioner's draft clock control or restore acts on a running startup
// auction. Bids move the league every few seconds there, so such a change is not held to the exact league
// version: the auction's own replay refuses one that no longer fits.
func AuctionRunningFor(raw RawCommand, records []Record, at time.Time) bool {
	d := raw.Args.Draft
	return (raw.Command == DraftTimer || raw.Command == DraftRevert) && d != nil && d.Startup &&
		auctionRunning(records, d.key(), at)
}

// auctionRunning is whether the startup draft's auction is open and not yet finished: a restore may undo its
// sales while it runs.
func auctionRunning(records []Record, key DraftKey, at time.Time) bool {
	r, ok, err := ReadAuction(records, key, at)
	return err == nil && ok && !r.Auction.Done
}

// AuctionEpoch ends the app's request keys for an auction's steps: empty until the commissioner restores the
// draft, then one more mark for each restore, so a lot sold again after an undo is a new request rather
// than the set-aside one.
func AuctionEpoch(records []Record, key DraftKey) string {
	n := 0
	for _, r := range records {
		if r.Command.Command == DraftRevert && ofDraft(r, key) {
			n++
		}
	}
	if n == 0 {
		return ""
	}
	return fmt.Sprintf(".r%d", n)
}

// DueAuctionSale is the next sale the bid clock has made and the league has not recorded, as the command
// the app records for it.
func DueAuctionSale(records []Record, key DraftKey, at time.Time) (RawCommand, bool, error) {
	reading, ok, err := ReadAuction(records, key, at)
	if err != nil || !ok || reading.Recorded >= len(reading.Auction.Sales) {
		return RawCommand{}, false, err
	}
	s := reading.Auction.Sales[reading.Recorded]
	return RawCommand{League: records[0].Command.League, Command: DraftSale, Effective: "now", Visibility: "league",
		Request: fmt.Sprintf("auction-sale-%d-%s-%s", key.Season, key.Side, s.Player) + AuctionEpoch(records, key),
		Args: RawArgs{Draft: &RawDraftArgs{Season: key.Season, Startup: true, Side: key.Side,
			Act: &RawDraftAct{Franchise: s.Franchise, Player: s.Player, Amount: int64(s.Salary),
				Years: startupYears(records, at)}}}}, true, nil
}

// applyDraftSale signs a player bought at auction: the winning bid is his salary, for the startup years.
func applyDraftSale(seed *RawNativeSnapshot, record Record) {
	d := record.Command.Args.Draft
	years := max(d.Act.Years, 1)
	seed.Players = append(seed.Players, NativePlayer{ID: d.Act.Player, Franchise: d.Act.Franchise,
		Status: domain.RosterActive, Salary: domain.Money(d.Act.Amount), ExpirationYear: d.Season + years - 1,
		ContractStatus: domain.CStatusUFA, ContractInfo: fmt.Sprintf("Bought at the %d startup auction", d.Season)})
}

// startupYears is the startup draft's contract length for a sale recorded at the instant.
func startupYears(records []Record, at time.Time) int {
	rules, err := RulesNow(records, at)
	if err != nil {
		return 1
	}
	if s, err := rookiedraft.ResolveStartup(rules); err == nil && s.Terms.Years > 0 {
		return s.Terms.Years
	}
	return 1
}

// StartupDraftKeys are the league's startup drafts, one per side, for the worker to visit.
func StartupDraftKeys(records []Record) []DraftKey { return startupKeys(records) }

// nominable refuses a player who is not a valid player id or already belongs to a team on this side.
func nominable(records []Record, key DraftKey, player string, at time.Time) error {
	if id, err := playerid.New(player); err != nil || id.String() != player {
		return errors.New("choose a player from this draft's pool")
	}
	assets, err := NativeAssetsReading(records[0].Command.League, RecordsThrough(records, at))
	if err != nil || !assets.Seeded {
		return err
	}
	for _, p := range assets.Snapshot.Players {
		if p.ID == player && assets.Snapshot.SideOf(p.Franchise) == key.Side {
			return errors.New("this player already belongs to a team")
		}
	}
	return nil
}
