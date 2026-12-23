package main

// Button taps and dialog submissions. Every family action arrives here, from mobile,
// desktop or web. Mattermost sets the Mattermost-User-Id header from the caller's
// session and strips any the client sent, so it says who is really acting.

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
)

const (
	userIDHeader    = "Mattermost-User-Id"
	contextDialog   = "dialog"
	contextForm     = "form"
	contextChannel  = "channel_id"
	maxRequestBytes = 64 * 1024
)

// cardKind is what a feature implements to react to its cards.
type cardKind interface {
	// HandleAction reacts to a button. The reply, if any, is shown only to the user.
	// triggerID lets it open a dialog.
	HandleAction(userID string, card *Card, action, triggerID string) (reply string, err error)
	// HandleDialog takes a submitted dialog. fieldErrors keeps the dialog open.
	// callbackID says which of the kind's dialogs this is. It comes from the client, so
	// each dialog checks permissions itself.
	HandleDialog(userID string, card *Card, callbackID string, submission map[string]interface{}) (fieldErrors map[string]string, err error)
}

func (p *Plugin) cardKinds() map[string]cardKind {
	return map[string]cardKind{
		demoCardKind:         &demoCard{p},
		pollCardKind:         &pollCard{p},
		pollOrgCardKind:      &pollOrganizerCard{p},
		sheetCardKind:        &sheetCard{p},
		sheetOrgCardKind:     &sheetOrganizerCard{p},
		swapCardKind:         &swapCard{p},
		eventCardKind:        &rsvpCard{p},
		announcementCardKind: &announcementCard{p},
	}
}

// cardForUser loads a card for someone who can read the channel it is in.
func (p *Plugin) cardForUser(cardID, userID string) (*Card, cardKind, error) {
	card, err := p.GetCard(cardID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, Forbidden
	}
	if err != nil {
		p.API.LogError("can't load a card", "error", err.Error())
		return nil, nil, SomethingWentWrong
	}
	if !p.API.HasPermissionToChannel(userID, card.ChannelID, model.PermissionReadChannel) {
		return nil, nil, Forbidden
	}
	kind, ok := p.cardKinds()[card.Kind]
	if !ok {
		return nil, nil, InvalidRequestParams
	}
	return card, kind, nil
}

// openDialog asks Mattermost to show a dialog whose submission comes back for this
// card. The state only works for the user who opened it.
func (p *Plugin) openDialog(userID, triggerID string, card *Card, dialog model.Dialog) error {
	signature, err := p.sign(contextDialog, card.ID, userID)
	if err != nil {
		return err
	}
	state, err := json.Marshal(map[string]string{contextCardID: card.ID, contextSignature: signature})
	if err != nil {
		return err
	}
	dialog.State = string(state)

	return p.showDialog(triggerID, dialog)
}

// showDialog is the only way a dialog reaches Mattermost. The mobile app can't submit
// one without elements ("No values to submit"), so none may be shown.
func (p *Plugin) showDialog(triggerID string, dialog model.Dialog) error {
	if len(dialog.Elements) == 0 {
		return fmt.Errorf("dialog %q has no elements", dialog.Title)
	}
	if appErr := p.API.OpenInteractiveDialog(model.OpenDialogRequest{
		TriggerId: triggerID,
		URL:       "/plugins/" + PluginId + dialogPath,
		Dialog:    dialog,
	}); appErr != nil {
		return appErr
	}
	return nil
}

// openForm shows a dialog that starts something new in a channel, before any card
// exists. Like openDialog, it only works for the user who opened it.
func (p *Plugin) openForm(userID, triggerID, channelID, form string, dialog model.Dialog) error {
	signature, err := p.sign(contextDialog, form, channelID, userID)
	if err != nil {
		return err
	}
	state, err := json.Marshal(map[string]string{contextForm: form, contextChannel: channelID, contextSignature: signature})
	if err != nil {
		return err
	}
	dialog.State = string(state)
	return p.showDialog(triggerID, dialog)
}

func (p *Plugin) handleForm(w http.ResponseWriter, userID string, request *model.SubmitDialogRequest, state map[string]string) {
	form, channelID := state[contextForm], state[contextChannel]
	if request.UserId != userID || !slices.Contains([]string{formPoll, formSheet, formEvent, formHousehold}, form) ||
		!p.validSignature(state[contextSignature], contextDialog, form, channelID, userID) {
		errorResponse(w, Forbidden)
		return
	}
	if request.Cancelled {
		writeJSON(w, &model.SubmitDialogResponse{})
		return
	}
	if !p.canStartPoll(userID, channelID) {
		errorResponse(w, Forbidden)
		return
	}
	if form == formSheet {
		eventID, _ := request.Submission[fieldEvent].(string)
		problems, err := p.submitSheet(userID, channelID, eventID, request.Submission)
		p.writeDialogResponse(w, problems, err)
		return
	}
	text := func(name string) string {
		s, _ := request.Submission[name].(string)
		return s
	}
	switch form {
	case formEvent:
		eventID, date, _ := strings.Cut(text(fieldEvent), "|")
		if eventID == "" {
			p.writeDialogResponse(w, map[string]string{fieldEvent: "Pick an event."}, nil)
			return
		}
		problems, err := refused(p.shareEvent(userID, channelID, eventID, date))
		p.writeDialogResponse(w, problems, err)
		return
	case formHousehold:
		problems, err := p.saveHousehold(userID, text(fieldName), stringList(request.Submission[fieldMembers]))
		p.writeDialogResponse(w, problems, err)
		return
	}
	_, problems, err := p.createPoll(userID, channelID, pollInput{
		Title:       text(fieldTitle),
		Description: text(fieldDescription),
		Options:     text(fieldOptions),
		Deadline:    text(fieldDeadline),
		MustAttend:  stringList(request.Submission[fieldMustAttend]),
	}, time.Now())
	p.writeDialogResponse(w, problems, err)
}

func (p *Plugin) handlePostAction(w http.ResponseWriter, r *http.Request) {
	userID := r.Header.Get(userIDHeader)
	if userID == "" {
		errorResponse(w, NotAuthorizedError)
		return
	}

	var request model.PostActionIntegrationRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRequestBytes)).Decode(&request); err != nil {
		errorResponse(w, InvalidRequestParams)
		return
	}
	cardID, _ := request.Context[contextCardID].(string)
	action, _ := request.Context[contextAction].(string)
	signature, _ := request.Context[contextSignature].(string)

	if request.UserId != userID || !p.validSignature(signature, contextAction, cardID, action) {
		errorResponse(w, Forbidden)
		return
	}
	card, kind, err := p.cardForUser(cardID, userID)
	if err != nil {
		failResponse(w, err)
		return
	}
	if request.PostId != card.PostID {
		errorResponse(w, Forbidden)
		return
	}

	reply, err := kind.HandleAction(userID, card, action, request.TriggerId)
	if err != nil {
		p.API.LogError("card action failed", "kind", card.Kind, "error", err.Error())
		reply = "Sorry, that didn't work. Please try again."
	}
	writeJSON(w, &model.PostActionIntegrationResponse{EphemeralText: reply})
}

func (p *Plugin) handleDialog(w http.ResponseWriter, r *http.Request) {
	userID := r.Header.Get(userIDHeader)
	if userID == "" {
		errorResponse(w, NotAuthorizedError)
		return
	}

	var request model.SubmitDialogRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRequestBytes)).Decode(&request); err != nil {
		errorResponse(w, InvalidRequestParams)
		return
	}
	state := map[string]string{}
	if err := json.Unmarshal([]byte(request.State), &state); err != nil {
		errorResponse(w, InvalidRequestParams)
		return
	}

	if state[contextForm] != "" {
		p.handleForm(w, userID, &request, state)
		return
	}
	if request.UserId != userID || !p.validSignature(state[contextSignature], contextDialog, state[contextCardID], userID) {
		errorResponse(w, Forbidden)
		return
	}
	card, kind, err := p.cardForUser(state[contextCardID], userID)
	if err != nil {
		failResponse(w, err)
		return
	}
	if request.Cancelled {
		writeJSON(w, &model.SubmitDialogResponse{})
		return
	}

	fieldErrors, err := kind.HandleDialog(userID, card, request.CallbackId, request.Submission)
	p.writeDialogResponse(w, fieldErrors, err)
}

// dialogMessage is an error to show the person above the form, keeping it open.
type dialogMessage string

func (m dialogMessage) Error() string { return string(m) }

func (p *Plugin) writeDialogResponse(w http.ResponseWriter, fieldErrors map[string]string, err error) {
	response := &model.SubmitDialogResponse{Errors: fieldErrors}
	var message dialogMessage
	switch {
	case errors.As(err, &message):
		response.Error = string(message)
	case err != nil:
		p.API.LogError("dialog failed", "error", err.Error())
		response.Error = "Sorry, that didn't work. Please try again."
	}
	writeJSON(w, response)
}

func writeJSON(w http.ResponseWriter, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
