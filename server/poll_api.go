package main

import (
	"encoding/json"
	"net/http"
	"time"
)

// CreatePollFromWeb is the web calendar's "New poll" form.
func (p *Plugin) CreatePollFromWeb(w http.ResponseWriter, r *http.Request) {
	session, ok := p.sessionFromRequest(w, r)
	if !ok {
		return
	}
	var input struct {
		pollInput
		ChannelID string `json:"channel_id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRequestBytes)).Decode(&input); err != nil {
		errorResponse(w, InvalidRequestParams)
		return
	}
	if !p.canStartPoll(session.UserId, input.ChannelID) {
		errorResponse(w, Forbidden)
		return
	}
	poll, problems, err := p.createPoll(session.UserId, input.ChannelID, input.pollInput, time.Now())
	if err != nil {
		p.API.LogError("can't create a poll", "error", err.Error())
		errorResponse(w, SomethingWentWrong)
		return
	}
	if len(problems) > 0 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"errors": problems})
		return
	}
	apiResponse(w, map[string]string{"id": poll.ID})
}
