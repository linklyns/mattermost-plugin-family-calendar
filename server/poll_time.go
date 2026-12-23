package main

// Reading dates people type, such as "Sat Jan 9" or "Jan 10 5pm-8pm".

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	defaultOptionLength = 2 * time.Hour

	clockPattern = `(\d{1,2})(?::(\d{2}))?\s*(am|pm)?`
)

var whenPattern = regexp.MustCompile(`^(?:(mon|tue|tues|wed|thu|thur|thurs|fri|sat|sun)(?:[a-z]*day)?\.?,?\s+)?` +
	`(?:([a-z]{3,9})\.?\s+(\d{1,2})(?:st|nd|rd|th)?|(\d{1,2})/(\d{1,2}))` +
	`(?:,?\s+(\d{4}))?` +
	`(?:,?\s+(?:at\s+)?` + clockPattern + `(?:\s*(?:-|–|—|to)\s*` + clockPattern + `)?)?$`)

// when is a date, or a span of time on one.
type when struct {
	Start  time.Time
	End    time.Time
	AllDay bool
}

var errWhen = errors.New(`write it like "Jan 10" or "Jan 10 5pm-8pm"`)

// parseWhen reads one date in the given zone. Without a year it means the next time
// that date comes around.
func parseWhen(text string, now time.Time, loc *time.Location) (when, error) {
	m := whenPattern.FindStringSubmatch(strings.ToLower(strings.TrimSpace(text)))
	if m == nil {
		return when{}, errWhen
	}
	weekday, monthName, day, numMonth, numDay, year := m[1], m[2], m[3], m[4], m[5], m[6]

	var month time.Month
	if monthName != "" {
		for i := time.January; i <= time.December; i++ {
			if full := strings.ToLower(i.String()); monthName == full || monthName == full[:3] || (i == time.September && monthName == "sept") {
				month = i
			}
		}
	} else {
		n, _ := strconv.Atoi(numMonth)
		month, day = time.Month(n), numDay
	}
	d, _ := strconv.Atoi(day)
	if month < time.January || month > time.December {
		return when{}, errWhen
	}

	now = now.In(loc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	y := now.Year()
	if year != "" {
		y, _ = strconv.Atoi(year)
	}
	date := time.Date(y, month, d, 0, 0, 0, 0, loc)
	if year == "" && date.Before(today) {
		date = time.Date(y+1, month, d, 0, 0, 0, 0, loc)
	}
	if date.Month() != month || date.Day() != d {
		return when{}, fmt.Errorf("%s %d is not a real date", month, d)
	}
	if date.Before(today) {
		return when{}, fmt.Errorf("%s is in the past", date.Format("Jan 2, 2006"))
	}
	// A wrong weekday usually means a wrong date, so ask rather than guess.
	if weekday != "" && !strings.HasPrefix(strings.ToLower(date.Weekday().String()), weekday[:3]) {
		return when{}, fmt.Errorf("%s is a %s, not a %s", date.Format("Jan 2, 2006"), date.Weekday(), weekdayName(weekday))
	}

	if m[7] == "" {
		return when{Start: date, End: date.AddDate(0, 0, 1).Add(-time.Minute), AllDay: true}, nil
	}

	startHour, startMin, startHalf := m[7], m[8], m[9]
	endHour, endMin, endHalf := m[10], m[11], m[12]
	// In "5-8pm" the pm covers both times.
	borrowed := startHalf == "" && startMin == "" && endHalf != ""
	if borrowed {
		startHalf = endHalf
	}
	if startHalf == "" && startMin == "" {
		return when{}, fmt.Errorf("add am or pm to %s", startHour)
	}
	start, err := clockOn(date, startHour, startMin, startHalf)
	if err != nil {
		return when{}, err
	}
	if endHour == "" {
		return when{Start: start, End: start.Add(defaultOptionLength)}, nil
	}
	if endHalf == "" && endMin == "" {
		return when{}, fmt.Errorf("add am or pm to %s", endHour)
	}
	end, err := clockOn(date, endHour, endMin, endHalf)
	if err != nil {
		return when{}, err
	}
	// "11-1pm" starts in the morning.
	if borrowed && !start.Before(end) && endHalf == "pm" {
		if start, err = clockOn(date, startHour, startMin, "am"); err != nil {
			return when{}, err
		}
	}
	if !end.After(start) {
		end = end.AddDate(0, 0, 1) // runs past midnight
	}
	return when{Start: start, End: end}, nil
}

func clockOn(date time.Time, hour, minute, half string) (time.Time, error) {
	h, _ := strconv.Atoi(hour)
	m, _ := strconv.Atoi(minute)
	if m > 59 || h > 23 || (half != "" && (h < 1 || h > 12)) {
		return time.Time{}, errors.New("that isn't a time of day")
	}
	if half != "" {
		h %= 12
		if half == "pm" {
			h += 12
		}
	}
	return time.Date(date.Year(), date.Month(), date.Day(), h, m, 0, 0, date.Location()), nil
}

func weekdayName(prefix string) string {
	for d := time.Sunday; d <= time.Saturday; d++ {
		if strings.HasPrefix(strings.ToLower(d.String()), prefix[:3]) {
			return d.String()
		}
	}
	return prefix
}

// parseDeadline accepts the same text as an option, or a web form's date and time.
// A date with no time means the end of that day.
func parseDeadline(text string, now time.Time, loc *time.Location) (time.Time, error) {
	if t, err := time.ParseInLocation("2006-01-02T15:04", text, loc); err == nil {
		return t, nil
	}
	w, err := parseWhen(text, now, loc)
	if err != nil {
		return time.Time{}, err
	}
	if w.AllDay {
		return w.End, nil
	}
	return w.Start, nil
}

// label shows an option in the poll's zone.
func (o *PollOption) label(loc *time.Location) string {
	if o.Date != "" {
		date, err := time.Parse(time.DateOnly, o.Date)
		if err != nil {
			return o.Date
		}
		return date.Format("Mon, Jan 2")
	}
	start := time.UnixMilli(o.Start).In(loc)
	end := time.UnixMilli(o.End).In(loc)
	return fmt.Sprintf("%s · %s – %s", start.Format("Mon, Jan 2"), start.Format("3:04 PM"), end.Format("3:04 PM MST"))
}
