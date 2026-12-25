package commissioner

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"slices"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/governance"

	"github.com/secureprospective/TheWarRoom/internal/leaguerules"
	"github.com/secureprospective/TheWarRoom/internal/nativecheck"
)

type recipientKey struct{}
type recipientView struct {
	principal string
	at        time.Time
}

// WithRecipient selects concurrency tokens for a trusted hosted identity. It grants no access.
func WithRecipient(ctx context.Context, principal string, at time.Time) context.Context {
	return context.WithValue(ctx, recipientKey{}, recipientView{principal, at})
}

// HasRecipient reports whether the trusted adapter selected recipient-scoped concurrency.
func HasRecipient(ctx context.Context) bool {
	_, ok := ctx.Value(recipientKey{}).(recipientView)
	return ok
}

// ViewRevision preserves local ledger revisions unless the trusted adapter selected a recipient.
func ViewRevision(ctx context.Context, records []Record, local int64) int64 {
	view, hosted := ctx.Value(recipientKey{}).(recipientView)
	if !hosted {
		return local
	}
	return RecipientRevision(records, view.principal, view.at)
}

// RevisionSnapshot caches the shared per-ledger state needed to compute RecipientRevision for
// many recipients at one (records, at) instant without re-folding governance or re-scanning public
// entries for each caller.
type RevisionSnapshot struct {
	records    []Record
	league     string
	state      governance.State
	stateErr   error
	open       bool
	roots      map[string]int
	publicIDs  []string
	restricted []int
}

// NewRevisionSnapshot precomputes the recipient-independent portion of RecipientRevision for
// records at instant at. The returned snapshot is safe for concurrent For calls while records is
// not mutated.
func NewRevisionSnapshot(records []Record, at time.Time) *RevisionSnapshot {
	if len(records) == 0 {
		return &RevisionSnapshot{}
	}
	league := records[0].Command.League
	state, stateErr := GovernanceState(records)
	rules, rulesErr := RulesNow(records, at)
	mode, modeErr := nativecheck.BidMode(rules.Bids, leaguerules.UFAProcess)
	open := rulesErr == nil && modeErr == nil && mode == leaguerules.Open
	roots := reversalRoots(records)
	publicIDs := make([]string, 0, len(records))
	var restricted []int
	for i, r := range records {
		target := records[roots[r.Receipt.Entry]]
		// Private contract decisions immediately change the public contract projection. Keep their opaque
		// identities in every recipient's concurrency token without making the private ledger body visible.
		switch {
		case target.Command.Command == ContractDecisionSet || (open && privateBidRecord(r, records)):
			publicIDs = append(publicIDs, r.Receipt.Entry)
		case privateWaiverRecord(target, records) || privateBidRecord(target, records):
			restricted = append(restricted, i)
		case r.Command.Visibility != "private":
			publicIDs = append(publicIDs, r.Receipt.Entry)
		default:
			restricted = append(restricted, i)
		}
	}
	return &RevisionSnapshot{
		records:    records,
		league:     league,
		state:      state,
		stateErr:   stateErr,
		open:       open,
		roots:      roots,
		publicIDs:  publicIDs,
		restricted: restricted,
	}
}

// For computes the opaque, JavaScript-safe RecipientRevision equality token for principal.
func (s *RevisionSnapshot) For(principal string) int64 {
	if s == nil || len(s.records) == 0 {
		return 0
	}
	resolved := PrincipalFor(s.records, principal)
	privileged := s.stateErr == nil && privilegedLedgerReader(s.league, principal, GovernanceAuthorizer{State: s.state})
	who := governance.Principal(resolved)
	holds := func(franchise string) bool {
		return s.stateErr == nil && s.state.HoldsSeat(governance.FranchiseID(franchise), who)
	}
	ids := make([]string, 0, 2+len(s.publicIDs)+len(s.restricted))
	ids = append(ids, s.league, resolved)
	ids = append(ids, s.publicIDs...)
	for _, i := range s.restricted {
		r := s.records[i]
		target := s.records[s.roots[r.Receipt.Entry]]
		own := SamePrincipal(s.records, target.Principal, principal) || SamePrincipal(s.records, r.Principal, principal)
		if own || ledgerEntryVisibleTo(r, target, s.records, principal, privileged, holds) {
			ids = append(ids, r.Receipt.Entry)
		}
	}
	// Sorting also makes insertion of an invisible entry independent of ledger offsets.
	slices.Sort(ids[2:])
	h := sha256.New()
	for _, id := range ids {
		_, _ = h.Write([]byte(id))
		_, _ = h.Write([]byte{0})
	}
	return max(2, int64(binary.BigEndian.Uint64(h.Sum(nil)[:8])&((1<<53)-1)))
}

// RecipientRevision is an opaque, JavaScript-safe equality token, not an event count.
// Readings share a recipient's visible-ledger scope so any of them can supply Expected.
// Visible entry identities and private entries with public projections enter the digest; canonical
// bodies contain global revisions.
func RecipientRevision(records []Record, principal string, at time.Time) int64 {
	return NewRevisionSnapshot(records, at).For(principal)
}

// ViewRevisionAt samples visibility at the store's admission or original receipt instant.
func ViewRevisionAt(ctx context.Context, records []Record, local int64, at time.Time) int64 {
	view, hosted := ctx.Value(recipientKey{}).(recipientView)
	if !hosted {
		return local
	}
	return RecipientRevision(records, view.principal, at)
}
