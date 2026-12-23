package main

import (
	"net/http"

	"github.com/gorilla/mux"
)

func (p *Plugin) InitAPI() *mux.Router {
	r := mux.NewRouter()
	r.HandleFunc("/events", p.GetEvents).Methods("GET")
	r.HandleFunc("/events/{eventId}", p.GetEvent).Methods("GET")
	r.HandleFunc("/events/{eventId}", p.RemoveEvent).Methods("DELETE")
	r.HandleFunc("/events", p.CreateEvent).Methods("POST")
	r.HandleFunc("/events", p.UpdateEvent).Methods("PUT")

	r.HandleFunc("/settings", p.GetSettings).Methods("GET")
	r.HandleFunc("/settings", p.UpdateSettings).Methods("PUT")

	r.HandleFunc("/schedule", p.GetSchedule).Methods("GET")

	// Button taps and dialog submissions
	r.HandleFunc(actionPath, p.handlePostAction).Methods("POST")
	r.HandleFunc(agendaPath, p.handleAgendaOpen).Methods("POST")
	r.HandleFunc(dialogPath, p.handleDialog).Methods("POST")
	r.HandleFunc("/polls", p.CreatePollFromWeb).Methods("POST")
	r.HandleFunc(icsPath+"/{cardId}", p.ServeEventICS).Methods("GET")
	r.HandleFunc("/signup/templates", p.GetSheetTemplates).Methods("GET")
	r.HandleFunc("/events/{eventId}/signup", p.GetEventSignups).Methods("GET")
	r.HandleFunc("/events/{eventId}/signup", p.CreateEventSignups).Methods("POST")
	r.HandleFunc("/signups/{sheetId}/claims", p.CreateClaim).Methods("POST")
	r.HandleFunc("/signups/{sheetId}/claims/{claimId}", p.RemoveClaim).Methods("DELETE")

	// iCal token management
	r.HandleFunc("/ical/token", p.GetICalToken).Methods("GET")
	r.HandleFunc("/ical/token", p.GenerateICalToken).Methods("POST")
	r.HandleFunc("/ical/token", p.RevokeICalToken).Methods("DELETE")
	// iCal feed endpoint (token is 64-char hex string)
	r.HandleFunc("/ical/feed/{token}", p.ServeICalFeed).Methods("GET")

	// CalDAV endpoints (use PathPrefix for all CalDAV requests)
	// Handle both with and without trailing slash
	r.PathPrefix("/caldav/{token}/").HandlerFunc(p.ServeCalDAV)
	r.HandleFunc("/caldav/{token}", p.ServeCalDAV)

	// 404 handler
	r.Handle("{anything:.*}", http.NotFoundHandler())
	return r
}
