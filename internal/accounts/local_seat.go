package accounts

import (
	"context"
	"errors"

	"github.com/secureprospective/TheWarRoom/internal/governance"
)

var ErrAliasTaken = errors.New("this computer is already linked to a different sign-in")

// Alias is one desktop identity a password-verified account has claimed.
type Alias struct {
	Alias   governance.Principal
	Account governance.Principal
}

// SeatStatus is what a desktop may show before sign-in: whether any local account exists and
// which username, if any, this computer's identity is already linked to.
type SeatStatus struct {
	HasAccount bool   `json:"hasAccount"`
	Username   string `json:"username,omitempty"`
}

// SignInFact is what a commissioner may see of one identity's sign-in: whether its authenticator is
// confirmed (TOTP is opt-in) and when it last acted, as RFC 3339 UTC, empty if never.
type SignInFact struct {
	Principal     governance.Principal `json:"principal"`
	Authenticator bool                 `json:"authenticator"`
	LastSeen      string               `json:"lastSeen,omitempty"`
}

type SeatRepository interface {
	BindAlias(ctx context.Context, accountID, alias string) error
	Aliases(ctx context.Context) ([]Alias, error)
	SeatStatus(ctx context.Context, alias string) (SeatStatus, error)
	SignInFacts(ctx context.Context) ([]SignInFact, error)
}
