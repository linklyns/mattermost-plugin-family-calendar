package main

// Which dates an event happens on. A repeating event's occurrences are named by their
// date in the owner's time zone; an event that happens once has the name "".

import (
	"errors"
	"time"

	"github.com/teambition/rrule-go"
)

const dateKey = "2006-01-02"

// occurrenceStart finds when the occurrence with that date starts. For a repeating
// event "" means the first one.
func occurrenceStart(seriesStart time.Time, recurrence string, loc *time.Location, date string) (time.Time, bool) {
	start := seriesStart.In(loc)
	if recurrence == "" {
		return start, date == "" || date == start.Format(dateKey)
	}
	rule, err := rrule.StrToRRule(recurrence)
	if err != nil {
		return time.Time{}, false
	}
	rule.DTStart(start)
	if date == "" {
		first := rule.After(start, true)
		return first, !first.IsZero()
	}
	day, err := time.ParseInLocation(dateKey, date, loc)
	if err != nil {
		return time.Time{}, false
	}
	found := rule.Between(day, day.AddDate(0, 0, 1).Add(-time.Second), true)
	if len(found) == 0 {
		return time.Time{}, false
	}
	return found[0], true
}

// nextOccurrences lists up to n starts after the given time.
func nextOccurrences(seriesStart time.Time, recurrence string, loc *time.Location, after time.Time, n int) []time.Time {
	start := seriesStart.In(loc)
	if recurrence == "" {
		if start.After(after) {
			return []time.Time{start}
		}
		return nil
	}
	rule, err := rrule.StrToRRule(recurrence)
	if err != nil {
		return nil
	}
	rule.DTStart(start)
	found := []time.Time{}
	for t := after; len(found) < n; {
		if t = rule.After(t, false); t.IsZero() {
			break
		}
		found = append(found, t)
	}
	return found
}

// eventOccurrence is one time an event happens.
type eventOccurrence struct {
	Event      *Event
	Date       string // "" for an event that happens once
	Start, End time.Time
	Location   *time.Location
	Cancelled  bool
}

func (p *Plugin) userLocation(userID string) *time.Location {
	user, appErr := p.API.GetUser(userID)
	if appErr != nil {
		return time.UTC
	}
	return p.GetUserLocation(user)
}

// occurrenceOf looks up one occurrence. A removed event, or a date that the event no
// longer happens on, comes back as cancelled.
func (p *Plugin) occurrenceOf(eventID, date string) (*eventOccurrence, error) {
	event, err := p.signupDB().Event(eventID)
	if errors.Is(err, EventNotFound) {
		return &eventOccurrence{Date: date, Cancelled: true, Location: time.UTC}, nil
	}
	if err != nil {
		return nil, err
	}
	loc := p.userLocation(event.Owner)
	o := &eventOccurrence{Event: event, Date: date, Location: loc}
	start, ok := occurrenceStart(event.Start, event.Recurrence, loc, date)
	if !ok {
		o.Cancelled = true
		return o, nil
	}
	o.Start, o.End = start, start.Add(event.End.Sub(event.Start))
	return o, nil
}

// dateOf names the occurrence that starts at the given time; "" for the next one.
func (p *Plugin) dateOf(event *Event, at time.Time) string {
	if event.Recurrence == "" {
		return ""
	}
	loc := p.userLocation(event.Owner)
	if at.IsZero() {
		next := nextOccurrences(event.Start, event.Recurrence, loc, time.Now(), 1)
		if len(next) == 0 {
			return ""
		}
		at = next[0]
	}
	return at.In(loc).Format(dateKey)
}

// allDay is true for events that fill whole days, as locked-in dates without times do.
func allDay(start, end time.Time) bool {
	return start.Hour() == 0 && start.Minute() == 0 && (end.Hour() == 23 && end.Minute() == 59 ||
		end.After(start) && end.Hour() == 0 && end.Minute() == 0)
}
