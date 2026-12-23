package main

// The sign-ups panel on the web calendar's event form. Swapping and the organizer's
// actions stay in chat.

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/gorilla/mux"
	"github.com/mattermost/mattermost/server/public/model"
)

type sheetClaimView struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	OnBehalf   string `json:"onBehalf"`
	Note       string `json:"note"`
	Qty        int    `json:"qty"`
	Waitlisted bool   `json:"waitlisted"`
	Mine       bool   `json:"mine"`
}

type sheetSlotView struct {
	ID       string           `json:"id"`
	Category string           `json:"category"`
	Label    string           `json:"label"`
	Needed   int              `json:"needed"`
	Taken    int              `json:"taken"`
	Claims   []sheetClaimView `json:"claims"`
}

type sheetView struct {
	ID    string          `json:"id"`
	Slots []sheetSlotView `json:"slots"`
}

type templateView struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type eventSignupView struct {
	Sheet     *sheetView     `json:"sheet"`
	CanCreate bool           `json:"canCreate"`
	Templates []templateView `json:"templates"`
}

// writeProblem answers with the reason in "message", which the web form shows.
func (p *Plugin) writeProblem(w http.ResponseWriter, err error) {
	status, message := http.StatusInternalServerError, "Something went wrong."
	var rule ruleError
	var appErr *model.AppError
	switch {
	case errors.As(err, &rule):
		status, message = http.StatusBadRequest, string(rule)
	case errors.As(err, &appErr):
		status, message = appErr.StatusCode, appErr.Message
	default:
		p.API.LogError("sign-up request failed", "error", err.Error())
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"message": message})
}

func templateViews() []templateView {
	views := []templateView{}
	for _, t := range sheetTemplates {
		views = append(views, templateView{t.ID, t.Name})
	}
	return views
}

// GetSheetTemplates is for the form of an event that isn't saved yet.
func (p *Plugin) GetSheetTemplates(w http.ResponseWriter, r *http.Request) {
	if _, ok := p.sessionFromRequest(w, r); !ok {
		return
	}
	apiResponse(w, templateViews())
}

func (p *Plugin) eventSignups(userID, eventID string, at time.Time) (*eventSignupView, error) {
	event, err := p.signupDB().Event(eventID)
	if err != nil {
		return nil, err
	}
	if !p.canViewEvent(userID, event) {
		return nil, EventNotFound
	}
	view := &eventSignupView{Templates: templateViews()}
	date := p.dateOf(event, at)
	id, err := p.signupDB().SheetForEvent(eventID, date)
	if err != nil {
		return nil, err
	}
	if id == "" {
		view.CanCreate = event.Owner == userID
		return view, nil
	}
	sheet, err := p.loadSheet(id)
	if err != nil {
		return nil, err
	}
	// The sheet belongs to its channel: seeing the event isn't enough to read it.
	if !p.API.HasPermissionToChannel(userID, sheet.ChannelID, model.PermissionReadChannel) {
		return view, nil
	}
	view.Sheet = &sheetView{ID: sheet.ID}
	for _, slot := range sheet.Slots {
		s := sheetSlotView{
			ID: slot.ID, Category: slot.Category, Label: slot.Label,
			Needed: slot.Needed, Taken: slot.taken(), Claims: []sheetClaimView{},
		}
		for _, c := range slot.Claims {
			s.Claims = append(s.Claims, sheetClaimView{
				ID: c.ID, Name: p.displayName(c.UserID), OnBehalf: c.OnBehalf, Note: c.Note,
				Qty: c.Qty, Waitlisted: c.Waitlisted, Mine: c.UserID == userID,
			})
		}
		view.Sheet.Slots = append(view.Sheet.Slots, s)
	}
	return view, nil
}

func (p *Plugin) GetEventSignups(w http.ResponseWriter, r *http.Request) {
	session, ok := p.sessionFromRequest(w, r)
	if !ok {
		return
	}
	view, err := p.eventSignups(session.UserId, mux.Vars(r)["eventId"], parseInstant(r.URL.Query().Get("at")))
	if err != nil {
		p.writeProblem(w, err)
		return
	}
	apiResponse(w, view)
}

// parseInstant reads the start the web calendar shows; zero if there is none.
func parseInstant(s string) time.Time {
	t, _ := time.Parse(time.RFC3339, s)
	return t
}

// signupRequest reads a logged-in user's JSON request.
func (p *Plugin) signupRequest(w http.ResponseWriter, r *http.Request, into interface{}) (string, bool) {
	session, ok := p.sessionFromRequest(w, r)
	if !ok {
		return "", false
	}
	if into != nil {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRequestBytes)).Decode(into); err != nil {
			errorResponse(w, InvalidRequestParams)
			return "", false
		}
	}
	return session.UserId, true
}

func (p *Plugin) CreateEventSignups(w http.ResponseWriter, r *http.Request) {
	var input struct {
		ChannelID string `json:"channel_id"`
		Template  string `json:"template"`
		Slots     string `json:"slots"`
		At        string `json:"at"`
	}
	userID, ok := p.signupRequest(w, r, &input)
	if !ok {
		return
	}
	eventID, date := mux.Vars(r)["eventId"], ""
	if event, err := p.signupDB().Event(eventID); err == nil {
		date = p.dateOf(event, parseInstant(input.At))
	}
	sheet, err := p.createSheet(userID, input.ChannelID, eventID, date, input.Template, input.Slots)
	if err != nil {
		p.writeProblem(w, err)
		return
	}
	apiResponse(w, map[string]string{"id": sheet.ID})
}

func (p *Plugin) CreateClaim(w http.ResponseWriter, r *http.Request) {
	var input struct {
		SlotID   string `json:"slot_id"`
		Qty      int    `json:"qty"`
		Note     string `json:"note"`
		OnBehalf string `json:"for"`
		IfShort  string `json:"if_short"`
	}
	userID, ok := p.signupRequest(w, r, &input)
	if !ok {
		return
	}
	claim, err := p.claimSlot(userID, mux.Vars(r)["sheetId"], claimInput{
		SlotID: input.SlotID, Qty: input.Qty, Note: input.Note, OnBehalf: input.OnBehalf, IfShort: input.IfShort,
	}, time.Now())
	var short *shortError
	if errors.As(err, &short) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"message": short.Error(), "open": short.open})
		return
	}
	if err != nil {
		p.writeProblem(w, err)
		return
	}
	apiResponse(w, map[string]bool{"waitlisted": claim.Waitlisted})
}

func (p *Plugin) RemoveClaim(w http.ResponseWriter, r *http.Request) {
	userID, ok := p.signupRequest(w, r, nil)
	if !ok {
		return
	}
	vars := mux.Vars(r)
	if err := p.dropClaim(userID, vars["sheetId"], vars["claimId"], time.Now()); err != nil {
		p.writeProblem(w, err)
		return
	}
	apiResponse(w, map[string]bool{"removed": true})
}
