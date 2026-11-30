package commissioner

import (
	"fmt"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/governance"
)

// DraftAutodraft is an owner's standing instruction for one draft: while it is on, the app makes that
// franchise's pick as soon as it comes on the clock, from the owner's queue and then the league's ranking.
// It is a league record, not a private setting, so every automatic pick it causes can be checked from the
// ledger alone, and the league can see who is drafting automatically.
const DraftAutodraft = "draft.autodraft"

// The two states an owner can put autodraft in.
const (
	AutodraftOn  = "on"
	AutodraftOff = "off"
)

func (a RawDraftAct) keptAutodraft() (RawDraftAct, error) {
	if blank(a.Franchise) || (a.Auto != AutodraftOn && a.Auto != AutodraftOff) {
		return a, fmt.Errorf("choose your franchise and turn autodraft on or off")
	}
	return RawDraftAct{Franchise: a.Franchise, Auto: a.Auto}, nil
}

// Autodrafting reports whether the franchise last turned autodraft on for this draft.
func Autodrafting(records []Record, key DraftKey, franchise string) bool {
	on := false
	for _, r := range records {
		d := r.Command.Args.Draft
		if r.Command.Command != DraftAutodraft || d == nil || d.Act == nil || d.key() != key ||
			d.Act.Franchise != franchise {
			continue
		}
		on = d.Act.Auto == AutodraftOn
	}
	return on
}

// Autodrafters lists the franchises with autodraft on for this draft.
func Autodrafters(records []Record, key DraftKey) []string {
	state := map[string]bool{}
	var order []string
	for _, r := range records {
		d := r.Command.Args.Draft
		if r.Command.Command != DraftAutodraft || d == nil || d.Act == nil || d.key() != key {
			continue
		}
		if _, seen := state[d.Act.Franchise]; !seen {
			order = append(order, d.Act.Franchise)
		}
		state[d.Act.Franchise] = d.Act.Auto == AutodraftOn
	}
	out := []string{}
	for _, f := range order {
		if state[f] {
			out = append(out, f)
		}
	}
	return out
}

// checkAutodraft accepts the switch for a franchise in the league while its draft is not closed.
func checkAutodraft(raw RawCommand, records []Record) error {
	d := raw.Args.Draft
	state, err := GovernanceState(records)
	if err != nil {
		return fmt.Errorf("read league seats: %w", err)
	}
	if _, ok := state.Franchise(governance.FranchiseID(d.Act.Franchise)); !ok {
		return fmt.Errorf("choose a franchise in this league")
	}
	if err := checkDraftSide(records, d.key()); err != nil {
		return err
	}
	if _, closed := closeRecord(records, d.key()); closed {
		return fmt.Errorf("the %s is closed", d.noun())
	}
	return nil
}

// authorizeAutodraft lets an owner switch autodraft only for the franchise they hold.
func authorizeAutodraft(state governance.State, raw RawCommand, principal string) (string, error) {
	d := raw.Args.Draft
	if d == nil || d.Act == nil ||
		!state.HoldsSeat(governance.FranchiseID(d.Act.Franchise), governance.Principal(principal)) {
		return "", fmt.Errorf("you may switch autodraft only for your own franchise")
	}
	return "owner", nil
}

func autodraftLabel(d *RawDraftArgs) string {
	if d.Act.Auto == AutodraftOn {
		return fmt.Sprintf("%s turned autodraft on for the %s", d.Act.Franchise, d.noun())
	}
	return fmt.Sprintf("%s turned autodraft off for the %s", d.Act.Franchise, d.noun())
}

// autodraftTurn is whether the franchise on the clock has autodraft on, so its pick is due now.
func autodraftTurn(records []Record, key DraftKey, owner string, at time.Time) bool {
	return Autodrafting(RecordsThrough(records, at), key, owner)
}
