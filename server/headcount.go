package main

// Who is coming. An answer belongs to a party: a household, or one person who isn't in one.

import (
	"sort"
	"strings"
)

const (
	rsvpGoing = "going"
	rsvpMaybe = "maybe"
	rsvpNo    = "no"

	maxPerHousehold = 30

	householdParty = "h:"
	personParty    = "u:"
)

type RSVP struct {
	Party   string `db:"party"`
	UserID  string `db:"user_id"` // who answered
	Status  string `db:"status"`
	Adults  int    `db:"adults"`
	Kids    int    `db:"kids"`
	Updated int64  `db:"updated_at"`
}

type Headcount struct {
	Adults, Kids           int // going
	MaybeAdults, MaybeKids int
	Going, Maybe, No       []RSVP
}

func (h Headcount) Total() int      { return h.Adults + h.Kids }
func (h Headcount) MaybeTotal() int { return h.MaybeAdults + h.MaybeKids }

// headcount adds up the answers. householdOf says which household each person is in
// now: once a household has answered, what its members said on their own is ignored,
// so nobody is counted twice.
func headcount(rsvps []RSVP, householdOf map[string]string) Headcount {
	answered := map[string]bool{}
	for _, r := range rsvps {
		if strings.HasPrefix(r.Party, householdParty) {
			answered[r.Party] = true
		}
	}
	ordered := append([]RSVP{}, rsvps...)
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].Updated < ordered[j].Updated })

	var h Headcount
	for _, r := range ordered {
		if user, solo := strings.CutPrefix(r.Party, personParty); solo {
			if id := householdOf[user]; id != "" && answered[householdParty+id] {
				continue
			}
		}
		switch r.Status {
		case rsvpGoing:
			h.Adults += r.Adults
			h.Kids += r.Kids
			h.Going = append(h.Going, r)
		case rsvpMaybe:
			h.MaybeAdults += r.Adults
			h.MaybeKids += r.Kids
			h.Maybe = append(h.Maybe, r)
		case rsvpNo:
			h.No = append(h.No, r)
		}
	}
	return h
}
