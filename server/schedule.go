package main

import (
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	maxScheduleUsers = 50
	maxScheduleDays  = 31
	// Events that started this long before the requested range can still overlap it.
	scheduleLookbackDays = 31
	slotsPerDay          = 24 * 60 / DefaultSlotTime
)

type UserScheduleEvent struct {
	Start    time.Time `json:"start" db:"start"`
	End      time.Time `json:"end" db:"end"`
	Duration int32     `json:"duration"`
}

type GetScheduleResponse struct {
	Users          map[string][]UserScheduleEvent `json:"users"`
	AvailableTimes []string                       `json:"available_times"`
}

// markBusy marks the slots, counted from windowStart, that the event covers.
// Parts of the event outside the slots are ignored.
func markBusy(busy []bool, windowStart, start, end time.Time) {
	slot := float64(DefaultSlotTime * time.Minute)
	first := int(math.Floor(float64(start.Sub(windowStart)) / slot))
	limit := int(math.Ceil(float64(end.Sub(windowStart)) / slot))
	for i := max(first, 0); i < min(limit, len(busy)); i++ {
		busy[i] = true
	}
}

// GetSchedule returns the busy times of the requested users who share a team with the
// requester, and the start times in the first day of the range that are free for all.
func (p *Plugin) GetSchedule(w http.ResponseWriter, r *http.Request) {
	session, ok := p.sessionFromRequest(w, r)
	if !ok {
		return
	}

	user, err := p.API.GetUser(session.UserId)
	if err != nil {
		p.API.LogError("can't get user")
		errorResponse(w, UserNotFound)
		return
	}
	userLoc := p.GetUserLocation(user)

	query := r.URL.Query()
	users := strings.Split(query.Get("users"), ",")
	if query.Get("users") == "" || len(users) > maxScheduleUsers {
		errorResponse(w, InvalidRequestParams)
		return
	}

	start, errStart := time.ParseInLocation(EventDateTimeLayout, query.Get("start"), userLoc)
	end, errEnd := time.ParseInLocation(EventDateTimeLayout, query.Get("end"), userLoc)
	if errStart != nil || errEnd != nil || !end.After(start) || end.After(start.AddDate(0, 0, maxScheduleDays)) {
		errorResponse(w, InvalidRequestParams)
		return
	}

	slotParts := 1
	if query.Get("slot_time") != "" {
		slotTime, errConvert := strconv.Atoi(query.Get("slot_time"))
		if errConvert != nil || slotTime < 0 || slotTime > 24*60 {
			errorResponse(w, InvalidRequestParams)
			return
		}
		slotParts = max(1, (slotTime+DefaultSlotTime-1)/DefaultSlotTime)
	}

	requesterTeams, errTeams := p.GetUserTeams(session.UserId)
	if errTeams != nil {
		errorResponse(w, errTeams)
		return
	}

	usersEvents := make(map[string][]UserScheduleEvent)
	busy := make([]bool, slotsPerDay)

	for _, userID := range users {
		if _, done := usersEvents[userID]; done || !p.sharesTeam(session.UserId, requesterTeams, userID) {
			continue
		}

		events, errEvents := p.GetUserEventsUTC(userID, userLoc, start.AddDate(0, 0, -scheduleLookbackDays).In(time.UTC), end.In(time.UTC))
		if errEvents != nil {
			errorResponse(w, errEvents)
			return
		}

		userSchedule := []UserScheduleEvent{}
		for _, event := range events {
			if !event.End.After(start) || !event.Start.Before(end) {
				continue
			}
			markBusy(busy, start, event.Start, event.End)
			userSchedule = append(userSchedule, UserScheduleEvent{
				Start:    event.Start.In(userLoc),
				End:      event.End.In(userLoc),
				Duration: int32(event.End.Sub(event.Start).Minutes()),
			})
		}
		usersEvents[userID] = userSchedule
	}

	availableTimes := make([]string, 0)
	for j := 0; j < slotsPerDay; j++ {
		free := true
		for k := j; k < min(j+slotParts, slotsPerDay); k++ {
			if busy[k] {
				free = false
				break
			}
		}
		if free {
			availableTimes = append(availableTimes, start.Add(time.Duration(j)*DefaultSlotTime*time.Minute).Format("15:04"))
		}
	}

	apiResponse(w, &GetScheduleResponse{
		Users:          usersEvents,
		AvailableTimes: availableTimes,
	})
}

func (p *Plugin) sharesTeam(requesterID string, requesterTeams []string, userID string) bool {
	if userID == requesterID {
		return true
	}
	teams, err := p.GetUserTeams(userID)
	if err != nil {
		return false
	}
	for _, team := range teams {
		if contains(requesterTeams, team) {
			return true
		}
	}
	return false
}
