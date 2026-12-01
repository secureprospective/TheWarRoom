package accounts

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/secureprospective/TheWarRoom/internal/governance"
)

var (
	// ErrJoinRefused never says whether the league, the link or the code was wrong.
	ErrJoinRefused = errors.New("this join link is not valid; ask the commissioner for the current link")
	// ErrFranchiseTaken is the loser of a claim race, or a pick of a franchise that already has an owner.
	ErrFranchiseTaken = errors.New("that franchise already has an owner; pick another or ask the commissioner")
	// ErrLeagueFull is a live link opened or used when every franchise already has an owner.
	// The join page shows LeagueFullMessage for it.
	ErrLeagueFull = errors.New("every franchise in this league already has an owner")
	// ErrJoinCredentials is a username or password the claimant must change; it reveals nothing else.
	ErrJoinCredentials = errors.New("choose a username of 3 to 64 letters, digits, dots, underscores or hyphens and a longer password")
	// ErrJoinTeamName is a team name or short name the claimant must change.
	ErrJoinTeamName = errors.New("name your team in 2 to 40 characters, with a short name of 2 to 4 letters or digits")
	// ErrTeamNameNotSaved is a claim that seated the owner but could not record the team's new name; the
	// owner is in and the commissioner can rename the team.
	ErrTeamNameNotSaved = errors.New("you have your team, but its new name was not saved; ask your commissioner to rename it")
)

// LeagueFullMessage is what a holder of a live link reads when the league has no open seat.
const LeagueFullMessage = "Every franchise in this league already has an owner. Ask your commissioner if you think this is wrong."

// JoinRepository holds join link digests and creates the claimant's account.
type JoinRepository interface {
	SetJoinLink(ctx context.Context, league, digest string, issuer governance.Principal) error
	RevokeJoinLink(ctx context.Context, league string) error
	JoinLink(ctx context.Context, league string) (string, governance.Principal, error)
	Insert(ctx context.Context, credential Credential, onlyIfEmpty bool) error
	SignInName(ctx context.Context, accountID string) (string, error)
}

// JoinFranchise is what a holder of the join link sees of one franchise before claiming.
type JoinFranchise struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Abbreviation string `json:"abbreviation,omitempty"`
	Taken        bool   `json:"taken"`
	ClaimedBy    string `json:"claimedBy"`
	// Seat is the owner's principal, resolved into ClaimedBy and never sent to the browser.
	Seat string `json:"-"`
}

// JoinSeats is the league ledger as the join link uses it. Claim records the owner's seat and the
// link digest it was claimed with in one commissioner event; Seat and Release remain ordinary league actions.
type JoinSeats interface {
	Franchises(ctx context.Context, league string) ([]JoinFranchise, error)
	IsCommissioner(ctx context.Context, league string, p governance.Principal) (bool, error)
	Seat(ctx context.Context, league, franchise string, owner, issuer governance.Principal) error
	Claim(ctx context.Context, league, franchise string, owner, issuer governance.Principal, digest string) error
	// Name records the new owner's name for the franchise they just claimed, as the link's issuer.
	Name(ctx context.Context, league, franchise, name, abbreviation string, issuer governance.Principal) error
	Release(ctx context.Context, league, franchise string, commissioner governance.Principal) error
}

// FUTURE-SEAM(join): every link-based sign-up (league recruiting, share-to-join) redeems through this
// one service: a revocable per-league secret, first pick binds, an ordinary owner seat, ledger events.
//
// JoinService is pick-your-team sign-up: one revocable link per league, reusable for every open seat
// until the commissioner replaces or revokes it (ruling 2026-11-23). Each claim takes one franchise and
// makes one new account, an ordinary owner of its seat.
type JoinService struct {
	store JoinRepository
	seats JoinSeats
	work  *PasswordWork
	// claims serializes check-then-create-then-seat in this process, so a losing claimant gets no
	// account. JoinSeats.Seat re-checks vacancy at the revision it appends at, so even claims from two
	// processes can never both be seated.
	claims sync.Mutex
}

func NewJoin(store JoinRepository, seats JoinSeats, work *PasswordWork) *JoinService {
	if work == nil {
		work = NewPasswordWork()
	}
	return &JoinService{store: store, seats: seats, work: work}
}

// JoinCode is returned only to the local console, never in a league event or log.
type JoinCode struct{ Code string }

func (j JoinCode) String() string   { return "[join code redacted]" }
func (j JoinCode) GoString() string { return j.String() }

func (s *JoinService) requireCommissioner(ctx context.Context, league string, p governance.Principal) error {
	ok, err := s.seats.IsCommissioner(ctx, league, p)
	if err != nil {
		return fmt.Errorf("league policy: %w", err)
	}
	if !ok {
		return fmt.Errorf("only the league commissioner may manage its join link")
	}
	return nil
}

// Rotate issues a new join link for league, replacing (and so revoking) any earlier one.
func (s *JoinService) Rotate(ctx context.Context, league string, commissioner governance.Principal) (JoinCode, error) {
	if err := s.requireCommissioner(ctx, league, commissioner); err != nil {
		return JoinCode{}, err
	}
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return JoinCode{}, fmt.Errorf("generate join link: %w", err)
	}
	code := base64.RawURLEncoding.EncodeToString(secret[:])
	if err := s.store.SetJoinLink(ctx, league, enrollmentDigest(code), commissioner); err != nil {
		return JoinCode{}, fmt.Errorf("save join link: %w", err)
	}
	return JoinCode{Code: code}, nil
}

// Revoke stops league's join link from working.
func (s *JoinService) Revoke(ctx context.Context, league string, commissioner governance.Principal) error {
	if err := s.requireCommissioner(ctx, league, commissioner); err != nil {
		return err
	}
	return s.store.RevokeJoinLink(ctx, league) //nolint:wrapcheck // the store words its own failure
}

// Release removes franchise's owner so it can be claimed again; the removal is a league event.
func (s *JoinService) Release(ctx context.Context, league, franchise string, commissioner governance.Principal) error {
	if err := s.requireCommissioner(ctx, league, commissioner); err != nil {
		return err
	}
	s.claims.Lock()
	defer s.claims.Unlock()
	if err := s.seats.Release(ctx, league, franchise, commissioner); err != nil {
		return fmt.Errorf("release franchise: %w", err)
	}
	return nil
}

// Take seats the commissioner on an open franchise as its owner too, so one sign-in holds both seats.
func (s *JoinService) Take(ctx context.Context, league, franchise string, commissioner governance.Principal) error {
	if err := s.requireCommissioner(ctx, league, commissioner); err != nil {
		return err
	}
	s.claims.Lock()
	defer s.claims.Unlock()
	if err := s.seats.Seat(ctx, league, franchise, commissioner, commissioner); err != nil {
		return fmt.Errorf("take franchise: %w", err)
	}
	return nil
}

// RawJoin is a join link presented by its holder.
type RawJoin struct {
	League string `json:"league"`
	Code   string `json:"code"`
}

func (r RawJoin) String() string   { return "[join link redacted]" }
func (r RawJoin) GoString() string { return r.String() }

func (r RawJoin) Validate() error {
	code, err := base64.RawURLEncoding.Strict().DecodeString(r.Code)
	if err != nil || len(code) != 32 || len(r.Code) != 43 || !strings.HasPrefix(r.League, "native.") || len(r.League) > 128 {
		return ErrJoinRefused
	}
	return nil
}

// check compares the presented code's digest with the live one in constant time.
func (s *JoinService) check(ctx context.Context, raw RawJoin) (governance.Principal, error) {
	if err := raw.Validate(); err != nil {
		return "", err
	}
	digest, issuer, err := s.store.JoinLink(ctx, raw.League)
	presented := enrollmentDigest(raw.Code)
	if err != nil {
		// Spend the same comparison on a missing link as on a wrong code.
		_ = subtle.ConstantTimeCompare([]byte(presented), []byte(strings.Repeat("0", len(presented))))
		if errors.Is(err, ErrJoinRefused) {
			return "", ErrJoinRefused
		}
		return "", fmt.Errorf("read join link: %w", err)
	}
	if subtle.ConstantTimeCompare([]byte(presented), []byte(digest)) != 1 {
		return "", ErrJoinRefused
	}
	return issuer, nil
}

// Franchises lists league's franchises and which are taken, to a holder of the live link.
func (s *JoinService) Franchises(ctx context.Context, raw RawJoin) ([]JoinFranchise, error) {
	if _, err := s.check(ctx, raw); err != nil {
		if !errors.Is(err, ErrJoinRefused) {
			return nil, err
		}
		_, claim, ok, cerr := s.seatClaim(ctx, raw)
		if cerr != nil || !ok {
			return nil, errors.Join(err, cerr)
		}
		return claimFranchises(claim), nil
	}
	list, err := s.seats.Franchises(ctx, raw.League)
	if err != nil {
		return nil, fmt.Errorf("read franchises: %w", err)
	}
	if leagueFull(list) {
		return nil, ErrLeagueFull
	}
	for i := range list {
		id := strings.TrimPrefix(list[i].Seat, "acct.")
		if id == "" || id == list[i].Seat {
			continue
		}
		name, err := s.store.SignInName(ctx, id)
		if errors.Is(err, ErrNotFound) {
			// The seat's account is gone from this server (sign-ins reset or moved): still taken, no name.
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("read claimant sign-in name: %w", err)
		}
		list[i].ClaimedBy = name
	}
	return list, nil
}

// RawJoinClaim picks one franchise and sets the new owner's sign-in.
type RawJoinClaim struct {
	RawJoin
	Franchise string `json:"franchise"`
	Username  string `json:"username"`
	Password  string `json:"password"`
	// TeamName and TeamAbbreviation are the name the owner gives the team on claiming it; empty keeps the
	// team's name (ruling 11-29: owners name their own team when they claim it).
	TeamName         string `json:"teamName,omitempty"`
	TeamAbbreviation string `json:"teamAbbreviation,omitempty"`
}

func (r RawJoinClaim) String() string   { return "[join claim redacted]" }
func (r RawJoinClaim) GoString() string { return r.String() }

func (r RawJoinClaim) Validate() error {
	if err := r.RawJoin.Validate(); err != nil {
		return err
	}
	if r.Franchise == "" || len(r.Franchise) > 64 {
		return ErrJoinRefused
	}
	if err := (RawCredentials{Username: r.Username, Password: r.Password}).Validate(); err != nil {
		return ErrJoinCredentials
	}
	if _, _, err := r.team(); err != nil {
		return err
	}
	return nil
}

// team is the owner's chosen team name and short name, tidied; both empty when the owner keeps the name.
// A short name left blank is made from the name's initials.
func (r RawJoinClaim) team() (string, string, error) {
	name := strings.Join(strings.Fields(r.TeamName), " ")
	abbreviation := strings.ToUpper(strings.TrimSpace(r.TeamAbbreviation))
	if name == "" {
		if abbreviation != "" {
			return "", "", ErrJoinTeamName
		}
		return "", "", nil
	}
	if abbreviation == "" {
		abbreviation = initials(name)
	}
	n := utf8.RuneCountInString(name)
	if n < 2 || n > 40 || strings.IndexFunc(name, unicode.IsControl) >= 0 || !shortName(abbreviation) {
		return "", "", ErrJoinTeamName
	}
	return name, abbreviation, nil
}

func shortName(s string) bool {
	if len(s) < 2 || len(s) > 4 {
		return false
	}
	for _, c := range s {
		if (c < 'A' || c > 'Z') && (c < '0' || c > '9') {
			return false
		}
	}
	return true
}

// initials is a short name from the first letters or digits of the name's words, padded from the first
// word when the name is one word: "Gotham Rogues" is GR, "Bandits" is BAN.
func initials(name string) string {
	var out []rune
	for _, w := range strings.Fields(strings.ToUpper(name)) {
		for _, c := range w {
			if (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
				out = append(out, c)
				break
			}
		}
	}
	if len(out) < 2 {
		out = out[:0]
		for _, c := range strings.ToUpper(name) {
			if (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
				out = append(out, c)
			}
		}
		out = out[:min(len(out), 3)]
	}
	return string(out[:min(len(out), 4)])
}

// Claim creates the owner's account and seats it in franchise, if the link is live and the franchise
// has no owner. The link stays live for the next claimant; a full league gets ErrLeagueFull.
func (s *JoinService) Claim(ctx context.Context, raw RawJoinClaim) (Account, error) {
	if err := raw.Validate(); err != nil {
		return Account{}, err
	}
	issuer, err := s.check(ctx, raw.RawJoin)
	if errors.Is(err, ErrJoinRefused) {
		claims, claim, ok, cerr := s.seatClaim(ctx, raw.RawJoin)
		if cerr != nil || !ok {
			return Account{}, errors.Join(err, cerr)
		}
		return s.claimSeat(ctx, claims, claim, raw)
	}
	if err != nil {
		return Account{}, err
	}
	username, err := CanonicalUsername(raw.Username)
	if err != nil {
		return Account{}, ErrJoinRefused
	}
	hash, err := s.work.Hash(ctx, raw.Password)
	if err != nil {
		return Account{}, err
	}
	id, err := newAccountID()
	if err != nil {
		return Account{}, err
	}
	account := Account{ID: id, Username: username}
	principal, err := account.Principal()
	if err != nil {
		return Account{}, fmt.Errorf("new owner identity: %w", err)
	}
	s.claims.Lock()
	defer s.claims.Unlock()
	if err := s.vacant(ctx, raw.League, raw.Franchise); err != nil {
		return Account{}, err
	}
	if err := s.store.Insert(ctx, Credential{Account: account, PasswordHash: hash}, false); err != nil {
		return Account{}, err //nolint:wrapcheck // ErrUsernameTaken is shown as is
	}
	if err := s.seats.Claim(ctx, raw.League, raw.Franchise, principal, issuer, enrollmentDigest(raw.Code)); err != nil {
		return Account{}, fmt.Errorf("seat the new owner (the account exists without a franchise; ask the commissioner): %w", err)
	}
	// The owner is seated; a name that cannot be recorded leaves them in, with the team's old name.
	if name, abbreviation, _ := raw.team(); name != "" {
		if err := s.seats.Name(ctx, raw.League, raw.Franchise, name, abbreviation, issuer); err != nil {
			return account, errors.Join(ErrTeamNameNotSaved, err)
		}
	}
	return account, nil
}

func (s *JoinService) vacant(ctx context.Context, league, franchise string) error {
	list, err := s.seats.Franchises(ctx, league)
	if err != nil {
		return fmt.Errorf("read franchises: %w", err)
	}
	if leagueFull(list) {
		return ErrLeagueFull
	}
	for _, f := range list {
		if f.ID == franchise {
			if f.Taken {
				return ErrFranchiseTaken
			}
			return nil
		}
	}
	return ErrJoinRefused
}

// leagueFull reports whether every franchise already has an owner.
func leagueFull(list []JoinFranchise) bool {
	for _, f := range list {
		if !f.Taken {
			return false
		}
	}
	return len(list) > 0
}
