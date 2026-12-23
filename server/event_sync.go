package main

// Keeps cards in step with their event after a rename, move or delete, wherever the
// change came from (web calendar or CalDAV).

import (
	"slices"
	"time"
)

// eventState is what an event looks like now, for cards made from a poll.
type eventState struct {
	Title      string
	Start, End time.Time
	Cancelled  bool
}

// eventChanged redraws everything that shows the event. removed is the event as it
// was, when it has just been deleted. Failures are logged: the event is already saved.
func (p *Plugin) eventChanged(eventID string, removed *Event) {
	defer p.recoverPanic("updating cards for an event", nil)

	p.syncSheets(eventID, removed)
	p.syncPolls(eventID, removed)
	p.syncEventCards(eventID, removed)
}

func (p *Plugin) syncSheets(eventID string, removed *Event) {
	ids, err := p.signupDB().SheetsForEvent(eventID)
	if err != nil {
		p.API.LogError("can't find sign-up sheets to update", "error", err.Error())
		return
	}
	for _, id := range ids {
		func() {
			p.cardLock.Lock()
			defer p.cardLock.Unlock()
			sheet, err := p.loadSheet(id)
			if err != nil {
				p.API.LogError("can't update a sign-up sheet", "error", err.Error())
				return
			}
			if removed != nil {
				sheet.EventTitle, sheet.Cancelled = removed.Title, true
			} else if !sheet.Cancelled && time.Now().Before(sheet.remindFrom()) {
				// Moved later, perhaps: remind again, at the usual time.
				for _, slot := range sheet.Slots {
					for _, claim := range slot.Claims {
						claim.Reminded, claim.Late = false, false
						if err := p.signupDB().UpdateClaim(claim); err != nil {
							p.API.LogError("can't reset a reminder", "error", err.Error())
						}
					}
				}
			}
			p.redrawSheet(sheet)
		}()
	}
}

// syncPolls updates the cards of the poll that made the event, if one did.
func (p *Plugin) syncPolls(eventID string, removed *Event) {
	ids, err := p.pollDB().ByEvent(eventID)
	if err != nil {
		p.API.LogError("can't find polls to update", "error", err.Error())
		return
	}
	for _, id := range ids {
		func() {
			p.cardLock.Lock()
			defer p.cardLock.Unlock()
			poll, err := p.pollDB().Get(id)
			if err != nil {
				p.API.LogError("can't update a poll", "error", err.Error())
				return
			}
			state := &eventState{Cancelled: true}
			if removed != nil {
				state.Title = removed.Title
			} else {
				event, err := p.signupDB().Event(eventID)
				if err != nil {
					p.API.LogError("can't update a poll", "error", err.Error())
					return
				}
				state = &eventState{Title: event.Title, Start: event.Start, End: event.End}
			}
			poll.Event = state
			p.redrawPoll(poll)
			// Announcements posted before event cards existed.
			p.redrawCard(announcementCardKind, poll.ID, p.oldAnnouncement(poll))
		}()
	}
}

// seriesLookahead is how many dates of a series are followed when it moves.
const seriesLookahead = 600

// seriesMoved keeps dated sheets, event cards and answers with a repeating event whose
// days changed, say Sundays to Mondays: the third date stays the third date. A date the
// series still has is left alone. Call it before eventChanged.
func (p *Plugin) seriesMoved(before, after *Event) {
	if before.Recurrence == "" || after.Recurrence == "" {
		return
	}
	p.cardLock.Lock()
	defer p.cardLock.Unlock()

	loc := p.userLocation(before.Owner)
	dates := func(e *Event) []string {
		all := []string{}
		for _, t := range nextOccurrences(e.Start, e.Recurrence, loc, e.Start.Add(-time.Second), seriesLookahead) {
			all = append(all, t.In(loc).Format(dateKey))
		}
		return all
	}
	old, now := dates(before), dates(after)
	movedTo := func(date string) string {
		i := slices.Index(old, date)
		if i < 0 || i >= len(now) || slices.Contains(now, date) {
			return ""
		}
		return now[i]
	}

	sheets, err := p.signupDB().SheetsForEvent(before.Id)
	if err != nil {
		p.API.LogError("can't find sign-up sheets to move", "error", err.Error())
		return
	}
	for _, id := range sheets {
		sheet, err := p.signupDB().Get(id)
		if err != nil {
			p.API.LogError("can't move a sign-up sheet", "error", err.Error())
			continue
		}
		if to := movedTo(sheet.Occurrence); to != "" {
			// Fails if that date has a sheet already, which then stays the one.
			if err := p.signupDB().MoveSheet(id, to); err != nil {
				p.API.LogError("can't move a sign-up sheet", "error", err.Error())
			}
		}
	}

	cards, err := p.rsvpDB().EventCards(before.Id)
	if err != nil {
		p.API.LogError("can't find event cards to move", "error", err.Error())
		return
	}
	done := map[string]bool{}
	for _, card := range cards {
		from := card.Occurrence
		if to := movedTo(from); to != "" && !done[from] {
			done[from] = true
			if err := p.rsvpDB().MoveOccurrence(before.Id, from, to); err != nil {
				p.API.LogError("can't move an event card", "error", err.Error())
			}
		}
	}
}
