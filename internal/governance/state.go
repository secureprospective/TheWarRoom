// Package governance is an identity-agnostic, pure league policy fold.
// Desktop callers must refuse remote ballots and invite redemptions: "Remote
// owners cannot vote or join from this desktop until a league server exists."
// Principals and activity evidence must come from a trusted adapter, not a selector.
package governance

import (
	"fmt"
	"maps"
	"slices"
	"sort"
	"time"
)

type Principal string
type FranchiseID string
type Role string

const (
	Commissioner   Role = "commissioner"
	CoCommissioner Role = "co-commissioner"
	Deputy         Role = "deputy"
	DOT            Role = "DOT"
	Owner          Role = "owner"
)

type DeputyPermission string

const (
	ApproveStatFixes DeputyPermission = "approve-stat-fixes"
	RuleOnTrades     DeputyPermission = "rule-on-trades"
	EditLineups      DeputyPermission = "edit-lineups"
	MovePicks        DeputyPermission = "move-picks"
	ChangeRules      DeputyPermission = "change-rules"
	RunRollover      DeputyPermission = "run-rollover"
)

func AllDeputyPermissions() []DeputyPermission {
	return []DeputyPermission{ApproveStatFixes, RuleOnTrades, EditLineups, MovePicks, ChangeRules, RunRollover}
}

func ValidDeputyPermission(permission DeputyPermission) bool {
	for _, allowed := range AllDeputyPermissions() {
		if permission == allowed {
			return true
		}
	}
	return false
}

type Franchise struct {
	ID                 FranchiseID
	Name, Abbreviation string
	Seat               Principal
	Caretaker          Principal
	Abilities          map[string]bool
	// Direction is where the owner is taking the franchise: contend, retool or rebuild. Empty until set.
	Direction string `json:",omitempty"`
}
type Invite struct {
	ID                string
	Franchise         FranchiseID
	Redeemer          Principal
	Revoked, Redeemed bool
}
type State struct {
	created                      bool
	franchises                   map[FranchiseID]Franchise
	roles                        map[Principal]map[Role]bool
	invites                      map[string]Invite
	visibility                   map[string]string
	activity                     map[Principal]time.Time
	inSeason, offseason          time.Duration
	votes                        map[string]Vote
	pending                      Principal
	outgoing                     Principal
	coCommissioners              []Principal
	deputyPermissions            map[Principal]map[DeputyPermission]bool
	electionPeriod, runoffPeriod time.Duration
}
type Event interface {
	apply(*State) error
	Private() bool
}

func emptyState() State {
	return State{franchises: make(map[FranchiseID]Franchise), roles: make(map[Principal]map[Role]bool),
		invites: make(map[string]Invite), visibility: make(map[string]string), activity: make(map[Principal]time.Time),
		deputyPermissions: make(map[Principal]map[DeputyPermission]bool),
		inSeason:          14 * 24 * time.Hour, offseason: 30 * 24 * time.Hour, electionPeriod: 7 * 24 * time.Hour,
		runoffPeriod: 7 * 24 * time.Hour, votes: make(map[string]Vote)}
}

// HasAuthority reports whether p holds any role, pending or outgoing commissioner seat,
// co-commissioner slot, deputy permission, franchise seat, or caretaker seat.
func (s State) HasAuthority(p Principal) bool {
	if s.pending == p || s.outgoing == p || slices.Contains(s.coCommissioners, p) {
		return true
	}
	for _, held := range s.roles[p] {
		if held {
			return true
		}
	}
	for _, held := range s.deputyPermissions[p] {
		if held {
			return true
		}
	}
	for _, f := range s.franchises {
		if f.Seat == p || f.Caretaker == p {
			return true
		}
	}
	return false
}

func (s State) clone() State {
	n := s
	n.coCommissioners = slices.Clone(s.coCommissioners)
	n.franchises = maps.Clone(s.franchises)
	for id, f := range n.franchises {
		f.Abilities = maps.Clone(f.Abilities)
		n.franchises[id] = f
	}
	n.roles = maps.Clone(s.roles)
	for p, roles := range n.roles {
		n.roles[p] = maps.Clone(roles)
	}
	n.invites = maps.Clone(s.invites)
	n.visibility = maps.Clone(s.visibility)
	n.activity = maps.Clone(s.activity)
	n.deputyPermissions = maps.Clone(s.deputyPermissions)
	for p, permissions := range n.deputyPermissions {
		n.deputyPermissions[p] = maps.Clone(permissions)
	}
	n.votes = maps.Clone(s.votes)
	for id, v := range n.votes {
		v = v.clone()
		n.votes[id] = v
	}
	return n
}
func Apply(s State, e Event) (State, error) {
	if e == nil {
		return s, fmt.Errorf("no league change was supplied")
	}
	n := s.clone()
	if !n.created {
		n = emptyState()
	}
	if err := e.apply(&n); err != nil {
		return s, fmt.Errorf("league change refused: %w", err)
	}
	return n, nil
}
func Replay(events []Event) (State, error) {
	s := emptyState()
	for i, e := range events {
		if e == nil {
			return State{}, fmt.Errorf("change %d: no league change was supplied", i+1)
		}
		if !s.created {
			s = emptyState()
		}
		// Replay owns its state until it succeeds; Apply must clone an externally held state.
		if err := e.apply(&s); err != nil {
			return State{}, fmt.Errorf("change %d: league change refused: %w", i+1, err)
		}
	}
	return s, nil
}
func (s State) HasRole(p Principal, r Role) bool { return s.roles[p][r] }

func (s State) HasDeputyPermission(p Principal, permission DeputyPermission) bool {
	return s.HasRole(p, Deputy) && s.deputyPermissions[p][permission]
}

func (s State) DeputyPermissions(p Principal) []DeputyPermission {
	permissions := []DeputyPermission{}
	for _, permission := range AllDeputyPermissions() {
		if s.HasDeputyPermission(p, permission) {
			permissions = append(permissions, permission)
		}
	}
	return permissions
}
func (s State) Franchise(id FranchiseID) (Franchise, bool) {
	f, ok := s.franchises[id]
	f.Abilities = maps.Clone(f.Abilities)
	return f, ok
}

// Directions is the direction each franchise's owner has set; a franchise without one is absent.
func (s State) Directions() map[FranchiseID]string {
	out := map[FranchiseID]string{}
	for id, f := range s.franchises {
		if f.Direction != "" {
			out[id] = f.Direction
		}
	}
	return out
}
func (s State) Invite(id string) (Invite, bool) { i, ok := s.invites[id]; return i, ok }
func (s State) Audience(report string) string   { return s.visibility[report] }

// Members lists who holds role r now.
func (s State) Members(r Role) []Principal { return s.members(r) }

func (s State) members(r Role) []Principal {
	ps := []Principal{}
	for p, roles := range s.roles {
		if roles[r] {
			ps = append(ps, p)
		}
	}
	sort.Slice(ps, func(i, j int) bool { return ps[i] < ps[j] })
	return ps
}
func (s State) seat(p Principal) FranchiseID {
	for id, f := range s.franchises {
		if p != "" && f.Seat == p {
			return id
		}
	}
	return ""
}
func (s *State) grant(p Principal, r Role) {
	if s.roles[p] == nil {
		s.roles[p] = make(map[Role]bool)
	}
	s.roles[p][r] = true
}
func validRole(r Role) bool {
	return r == Commissioner || r == CoCommissioner || r == Deputy || r == DOT
}
func (s State) requireCreated() error {
	if !s.created {
		return fmt.Errorf("create the league first")
	}
	return nil
}

// SuccessionPeriods returns the inactivity and voting periods currently in force.
func (s State) SuccessionPeriods() (time.Duration, time.Duration, time.Duration, time.Duration) {
	return s.inSeason, s.offseason, s.electionPeriod, s.runoffPeriod
}

// LastActivity is the recorded activity evidence, never a wall-clock guess.
func (s State) LastActivity(p Principal) time.Time { return s.activity[p] }

// CoCommissioners returns priority order. Grants append; reordering preserves roles.
func (s State) CoCommissioners() []Principal { return slices.Clone(s.coCommissioners) }

func (s State) firstDeputy(excluded []Principal) Principal {
	for _, p := range s.coCommissioners {
		if s.HasRole(p, CoCommissioner) && !slices.Contains(excluded, p) {
			return p
		}
	}
	return ""
}

// HoldsSeat includes a caretaker only while the franchise is vacant and the caretaker
// still holds the commissioner role. An owner assignment permanently clears it.
func (s State) HoldsSeat(id FranchiseID, p Principal) bool {
	f, ok := s.franchises[id]
	return ok && p != "" && (f.Seat == p || (f.Seat == "" && f.Caretaker == p && s.HasRole(p, Commissioner)))
}

// OwnsAFranchise reports whether p is the seated owner of any franchise (a caretaker is not an owner).
func (s State) OwnsAFranchise(p Principal) bool { return s.seat(p) != "" }
