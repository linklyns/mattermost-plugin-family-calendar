package main

// Sign-up sheets and the rules for claiming, waitlisting, promoting and swapping.
// The rules here only change the Sheet in memory; signup_actions.go saves the result.

import (
	"slices"
	"sort"
	"time"
)

const (
	maxClaimQty          = 99
	defaultReminderHours = 48

	swapPending  = "pending"
	swapAccepted = "accepted"
	swapDeclined = "declined"
)

type Sheet struct {
	ID            string
	EventID       string
	ChannelID     string
	CreatedBy     string
	ReminderHours int
	CreatedAt     int64
	Slots         []*Slot

	Occurrence string // the date, for a repeating event

	// From the event. EventStart is this occurrence's, and zero if it is cancelled.
	EventTitle  string
	EventStart  time.Time
	SeriesStart time.Time
	Recurrence  string
	Cancelled   bool
}

type Slot struct {
	ID       string
	Category string
	Label    string
	Needed   int
	Sort     int
	Claims   []*Claim // in the order they were made
}

type Claim struct {
	ID         string
	SlotID     string
	UserID     string
	OnBehalf   string // empty when the claim is for the user
	Note       string
	Qty        int
	Waitlisted bool
	Reminded   bool
	Late       bool // made once reminders had started: reminded on the morning instead
	Created    int64
}

type Swap struct {
	ID        string
	SheetID   string
	FromClaim string
	ToClaim   string
	FromUser  string
	ToUser    string
	FromQty   int
	ToQty     int
	Status    string
}

// ruleError is a refusal to show the person who asked.
type ruleError string

func (e ruleError) Error() string { return string(e) }

func (s *Sheet) slot(id string) *Slot {
	i := slices.IndexFunc(s.Slots, func(slot *Slot) bool { return slot.ID == id })
	if i < 0 {
		return nil
	}
	return s.Slots[i]
}

func (s *Sheet) claim(id string) (*Slot, *Claim) {
	for _, slot := range s.Slots {
		for _, claim := range slot.Claims {
			if claim.ID == id {
				return slot, claim
			}
		}
	}
	return nil, nil
}

// claimsBy lists one person's claims in card order.
func (s *Sheet) claimsBy(userID string) []*Claim {
	claims := []*Claim{}
	for _, slot := range s.Slots {
		for _, claim := range slot.Claims {
			if claim.UserID == userID {
				claims = append(claims, claim)
			}
		}
	}
	return claims
}

// taken is how much of the slot is filled. The waitlist doesn't count.
func (slot *Slot) taken() int {
	total := 0
	for _, claim := range slot.Claims {
		if !claim.Waitlisted {
			total += claim.Qty
		}
	}
	return total
}

func (slot *Slot) open() int { return max(slot.Needed-slot.taken(), 0) }

func checkQty(slot *Slot, qty int) error {
	if qty < 1 || qty > maxClaimQty {
		return ruleError("Quantity must be a number from 1 to 99.")
	}
	if qty > slot.Needed {
		return ruleError("That is more than the whole slot needs.")
	}
	return nil
}

// addClaim puts a claim on the sheet. It is waitlisted if it doesn't fit whole.
func (s *Sheet) addClaim(claim *Claim) error {
	slot := s.slot(claim.SlotID)
	if slot == nil {
		return ruleError("That slot isn't on this sheet.")
	}
	if err := checkQty(slot, claim.Qty); err != nil {
		return err
	}
	claim.Waitlisted = claim.Qty > slot.open()
	slot.Claims = append(slot.Claims, claim)
	return nil
}

// promote moves waitlisted claims into free space, longest waiting first. One that is
// too big for the space is passed over, so the space doesn't sit empty.
func (slot *Slot) promote() []*Claim {
	waiting := []*Claim{}
	for _, claim := range slot.Claims {
		if claim.Waitlisted {
			waiting = append(waiting, claim)
		}
	}
	sort.SliceStable(waiting, func(i, j int) bool { return waiting[i].Created < waiting[j].Created })
	promoted := []*Claim{}
	for _, claim := range waiting {
		if claim.Qty <= slot.open() {
			claim.Waitlisted = false
			promoted = append(promoted, claim)
		}
	}
	return promoted
}

func (s *Sheet) ownClaim(userID, claimID string) (*Slot, *Claim, error) {
	slot, claim := s.claim(claimID)
	if claim == nil || claim.UserID != userID {
		return nil, nil, ruleError("That isn't one of your claims any more.")
	}
	return slot, claim, nil
}

// dropClaim removes someone's own claim and returns the claims it let in.
func (s *Sheet) dropClaim(userID, claimID string) ([]*Claim, error) {
	slot, claim, err := s.ownClaim(userID, claimID)
	if err != nil {
		return nil, err
	}
	slot.Claims = slices.DeleteFunc(slot.Claims, func(c *Claim) bool { return c == claim })
	return slot.promote(), nil
}

// changeClaim edits someone's own claim and returns the claims that moved off the
// waitlist. A confirmed claim can't grow past what is open.
func (s *Sheet) changeClaim(userID, claimID string, qty int, note, onBehalf string) ([]*Claim, error) {
	slot, claim, err := s.ownClaim(userID, claimID)
	if err != nil {
		return nil, err
	}
	if err := checkQty(slot, qty); err != nil {
		return nil, err
	}
	if !claim.Waitlisted && qty-claim.Qty > slot.open() {
		return nil, ruleError("There isn't room for that many.")
	}
	claim.Qty, claim.Note, claim.OnBehalf = qty, note, onBehalf
	return slot.promote(), nil
}

// checkSwap says whether userID may offer to trade their claim for another one.
func (s *Sheet) checkSwap(userID, mineID, theirsID string) (*Claim, *Claim, error) {
	_, mine, err := s.ownClaim(userID, mineID)
	if err != nil {
		return nil, nil, err
	}
	_, theirs := s.claim(theirsID)
	switch {
	case theirs == nil:
		return nil, nil, ruleError("That claim is gone.")
	case theirs.UserID == userID:
		return nil, nil, ruleError("Pick someone else's claim.")
	case theirs.SlotID == mine.SlotID:
		return nil, nil, ruleError("You're both on the same slot already.")
	case mine.Waitlisted || theirs.Waitlisted:
		return nil, nil, ruleError("Waitlisted claims can't be swapped.")
	}
	return mine, theirs, nil
}

// applySwap trades the people on two claims. The slots and quantities stay, so no
// slot's count changes. Notes are cleared: they described what the other person planned.
func (s *Sheet) applySwap(swap *Swap) (*Claim, *Claim, error) {
	mine, theirs, err := s.checkSwap(swap.FromUser, swap.FromClaim, swap.ToClaim)
	if err != nil || theirs.UserID != swap.ToUser || mine.Qty != swap.FromQty || theirs.Qty != swap.ToQty {
		return nil, nil, ruleError("Those claims have changed, so this swap is off.")
	}
	mine.UserID, theirs.UserID = theirs.UserID, mine.UserID
	mine.OnBehalf, theirs.OnBehalf = theirs.OnBehalf, mine.OnBehalf
	mine.Note, theirs.Note = "", ""
	return mine, theirs, nil
}

// remindFrom is when reminders for the sheet start going out.
func (s *Sheet) remindFrom() time.Time {
	return s.EventStart.Add(-time.Duration(s.ReminderHours) * time.Hour)
}

// morning is when late claims are reminded: 8 AM on the day, or an hour before an
// event that starts earlier than that.
func (s *Sheet) morning(loc *time.Location) time.Time {
	start := s.EventStart.In(loc)
	morning := time.Date(start.Year(), start.Month(), start.Day(), 8, 0, 0, 0, loc)
	if !morning.Before(start) {
		return start.Add(-time.Hour)
	}
	return morning
}

// reminderDue is when to remind about a claim.
func (s *Sheet) reminderDue(claim *Claim, loc *time.Location) time.Time {
	if claim.Late {
		return s.morning(loc)
	}
	return s.remindFrom()
}

// timeReminder sets up the reminder for a claim that has just become someone's. One
// made after the morning of the event gets none: they have only just seen it.
func (s *Sheet) timeReminder(claim *Claim, now time.Time, loc *time.Location) {
	claim.Late = !s.EventStart.IsZero() && !now.Before(s.remindFrom())
	claim.Reminded = claim.Late && !now.Before(s.morning(loc))
}
