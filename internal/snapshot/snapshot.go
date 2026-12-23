// Package snapshot builds the target UI contract without fetching or writing data.
package snapshot

import (
	"github.com/secureprospective/TheWarRoom/internal/domain"
	"github.com/secureprospective/TheWarRoom/internal/playerid"
)

type Provenance struct {
	Source    string           `json:"source"`
	Freshness domain.Freshness `json:"freshness"`
	Kind      string           `json:"kind"`
}

type Sourced[T any] struct {
	Value      T          `json:"value"`
	Provenance Provenance `json:"provenance"`
}

type Snapshot struct {
	League     Sourced[League]      `json:"league"`
	Franchises Sourced[[]Franchise] `json:"franchises"`
	Rosters    Sourced[[]Roster]    `json:"rosters"`
	Players    Sourced[[]Player]    `json:"players"`
}

type League struct {
	Season         int           `json:"season"`
	FranchiseCount int           `json:"franchiseCount"`
	SalaryCap      *domain.Money `json:"salaryCap,omitempty"`
}

type Franchise struct {
	ID      string        `json:"id"`
	Name    string        `json:"name,omitempty"`
	CapUsed *domain.Money `json:"capUsed,omitempty"`
	CapRoom *domain.Money `json:"capRoom,omitempty"`
}

type Roster struct {
	FranchiseID string         `json:"franchiseId"`
	Players     []RosterPlayer `json:"players"`
}

type RosterPlayer struct {
	ID             playerid.PlayerID     `json:"id"`
	Salary         domain.Money          `json:"salary"`
	YearsRemaining *int                  `json:"yearsRemaining,omitempty"`
	ContractStatus domain.ContractStatus `json:"contractStatus"`
	RosterStatus   domain.RosterStatus   `json:"rosterStatus"`
}

type Player struct {
	ID        playerid.PlayerID `json:"id"`
	Name      string            `json:"name,omitempty"`
	Position  domain.Position   `json:"position,omitempty"`
	Team      string            `json:"team,omitempty"`
	Birthdate *int64            `json:"birthdate,omitempty"`
	IsRookie  *bool             `json:"isRookie,omitempty"`
}
