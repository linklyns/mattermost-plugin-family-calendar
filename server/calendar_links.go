package main

// "Add to Google Calendar" and .ics links. Google only re-reads a subscribed feed every
// 12 to 24 hours, so these put one event on someone's calendar straight away.

import (
	"net/http"
	"net/url"
	"strings"
	"time"

	ics "github.com/arran4/golang-ical"
	"github.com/gorilla/mux"
)

const (
	icsPath    = "/ics"
	contextICS = "ics"
)

// googleCalendarURL fills in Google's "new event" form.
func googleCalendarURL(o *eventOccurrence) string {
	dates := o.Start.UTC().Format("20060102T150405Z") + "/" + o.End.UTC().Format("20060102T150405Z")
	if allDay(o.Start, o.End) {
		// Google's end date is the day after the last one.
		dates = o.Start.Format("20060102") + "/" + o.End.Add(time.Minute).Format("20060102")
	}
	query := url.Values{"action": {"TEMPLATE"}, "text": {o.Event.Title}, "dates": {dates}}
	if o.Event.Description != "" {
		query.Set("details", o.Event.Description)
	}
	return "https://calendar.google.com/calendar/render?" + query.Encode()
}

func occurrenceICS(o *eventOccurrence) string {
	cal := ics.NewCalendar()
	cal.SetMethod(ics.MethodPublish)
	cal.SetProductId("-//Family Calendar//EN")
	uid := o.Event.Id
	if o.Date != "" {
		uid += "-" + o.Date
	}
	event := cal.AddEvent(uid)
	event.SetDtStampTime(time.Now())
	if allDay(o.Start, o.End) {
		event.SetAllDayStartAt(o.Start)
		event.SetAllDayEndAt(o.End.Add(time.Minute))
	} else {
		event.SetStartAt(o.Start)
		event.SetEndAt(o.End)
	}
	event.SetSummary(o.Event.Title)
	if o.Event.Description != "" {
		event.SetDescription(o.Event.Description)
	}
	return cal.Serialize()
}

// calendarLinks is the line under an event card. It is empty without a site address.
func (p *Plugin) calendarLinks(cardID string, o *eventOccurrence) string {
	site := p.API.GetConfig().ServiceSettings.SiteURL
	if site == nil || *site == "" {
		return ""
	}
	signature, err := p.sign(contextICS, cardID)
	if err != nil {
		p.API.LogError("can't sign a calendar link", "error", err.Error())
		return ""
	}
	// Brackets would end the Markdown link early.
	google := strings.NewReplacer("(", "%28", ")", "%29").Replace(googleCalendarURL(o))
	download := strings.TrimRight(*site, "/") + "/plugins/" + PluginId + icsPath + "/" + cardID + "?s=" + url.QueryEscape(signature)
	return "[Add to Google Calendar](" + google + ") · [Download .ics](" + download + ")"
}

// ServeEventICS needs no login, since phones open downloads in a browser that isn't
// signed in. The signature is only ever shown on the card, and covers that one event.
func (p *Plugin) ServeEventICS(w http.ResponseWriter, r *http.Request) {
	id := mux.Vars(r)["cardId"]
	if !p.validSignature(r.URL.Query().Get("s"), contextICS, id) {
		http.NotFound(w, r)
		return
	}
	card, err := p.rsvpDB().EventCard(id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	o, err := p.occurrenceOf(card.EventID, card.Occurrence)
	if err != nil || o.Cancelled {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/calendar; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="event.ics"`)
	_, _ = w.Write([]byte(occurrenceICS(o)))
}
