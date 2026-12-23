package main

// `/family calendar`: the calendar as a phone can show it. The agenda is private to the
// person who asked, and each event has a button that opens its card.

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
)

const (
	agendaPath     = "/agenda/open"
	agendaWeek     = "week"
	agendaMonth    = "month"
	agendaMaxLines = 30
	agendaLabelLen = 30

	contextEventID    = "event_id"
	contextOccurrence = "occurrence_date"
)

type agendaEntry struct {
	event      *Event // as saved
	occurrence string
	start, end time.Time
}

// agendaEntries lists what the user can see from now to the end of the range.
func (p *Plugin) agendaEntries(userID string, loc *time.Location, now time.Time, days int) ([]agendaEntry, error) {
	local := now.In(loc)
	until := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc).AddDate(0, 0, days)
	found, appErr := p.GetUserEventsUTC(userID, loc, now.AddDate(0, 0, -scheduleLookbackDays).UTC(), until.UTC())
	if appErr != nil {
		return nil, appErr
	}
	sort.SliceStable(found, func(i, j int) bool { return found[i].Start.Before(found[j].Start) })

	saved := map[string]*Event{}
	entries := []agendaEntry{}
	for _, f := range found {
		if !f.End.After(now) || !f.Start.Before(until) {
			continue
		}
		event, ok := saved[f.Id]
		if !ok {
			var err error
			if event, err = p.signupDB().Event(f.Id); errors.Is(err, EventNotFound) {
				continue
			} else if err != nil {
				return nil, err
			}
			saved[f.Id] = event
		}
		entries = append(entries, agendaEntry{event, p.dateOf(event, f.Start), f.Start.In(loc), f.End.In(loc)})
	}
	return entries, nil
}

// agendaDetail is the head count and, where there is a sheet, what is still wanted.
func (p *Plugin) agendaDetail(userID string, e agendaEntry, householdOf map[string]string) (string, error) {
	rsvps, err := p.rsvpDB().RSVPs(e.event.Id, e.occurrence)
	if err != nil {
		return "", err
	}
	count := headcount(rsvps, householdOf)
	text := fmt.Sprintf("Going %d", count.Total())
	if count.MaybeTotal() > 0 {
		text += fmt.Sprintf(" · Maybe %d", count.MaybeTotal())
	}

	id, err := p.signupDB().SheetForEvent(e.event.Id, e.occurrence)
	if err != nil || id == "" {
		return text, err
	}
	sheet, err := p.loadSheet(id)
	if err != nil {
		return "", err
	}
	// The sheet belongs to its channel.
	if !p.API.HasPermissionToChannel(userID, sheet.ChannelID, model.PermissionReadChannel) {
		return text, nil
	}
	open := []string{}
	for _, slot := range sheet.Slots {
		if left := slot.Needed - slot.taken(); left > 0 {
			open = append(open, fmt.Sprintf("%s ×%d", safeText(slot.Label), left))
		}
	}
	if len(open) == 0 {
		return text + "\nSign-ups: full", nil
	}
	return text + "\nStill needed: " + strings.Join(open, ", "), nil
}

func (p *Plugin) executeAgenda(args *model.CommandArgs, option string, now time.Time) *model.CommandResponse {
	days, heading := 7, "Next 7 days"
	switch option {
	case "", agendaWeek:
	case agendaMonth:
		days, heading = 31, "Next 31 days"
	default:
		return ephemeral("Use `/family calendar week` or `/family calendar month`.")
	}
	response, err := p.agenda(args.UserId, heading, days, now)
	if err != nil {
		p.API.LogError("can't list the calendar", "error", err.Error())
		return ephemeral("Sorry, I couldn't read the calendar.")
	}
	return response
}

func (p *Plugin) agenda(userID, heading string, days int, now time.Time) (*model.CommandResponse, error) {
	user, appErr := p.API.GetUser(userID)
	if appErr != nil {
		return nil, appErr
	}
	loc := p.GetUserLocation(user)
	entries, err := p.agendaEntries(userID, loc, now, days)
	if err != nil {
		return nil, err
	}
	if len(entries) == 0 {
		return ephemeral("#### " + heading + "\nNothing on the calendar."), nil
	}
	households, err := p.rsvpDB().Households()
	if err != nil {
		return nil, err
	}
	householdOf := map[string]string{}
	for _, h := range households {
		for _, member := range h.Members {
			householdOf[member] = h.ID
		}
	}

	response := ephemeral("#### " + heading + "\n_" + timesIn(loc) + "_")
	if more := len(entries) - agendaMaxLines; more > 0 {
		response.Text += fmt.Sprintf("\nShowing the first %d; %d more are on the web calendar.", agendaMaxLines, more)
		entries = entries[:agendaMaxLines]
	}

	day, lines := "", []string{}
	var current *model.MessageAttachment
	flush := func() {
		if current != nil {
			current.Text = strings.Join(lines, "\n\n")
			response.Attachments = append(response.Attachments, current)
		}
	}
	for i, e := range entries {
		if d := e.start.Format("Monday, Jan 2"); d != day {
			flush()
			day, lines = d, []string{}
			current = &model.MessageAttachment{Title: d, Fallback: d, Color: colorEvent}
		}
		when := "All day"
		if !allDay(e.start, e.end) {
			when = e.start.Format("3:04 PM") + " – " + e.end.Format("3:04 PM")
		}
		detail, err := p.agendaDetail(userID, e, householdOf)
		if err != nil {
			return nil, err
		}
		lines = append(lines, "**"+when+"** "+safeText(e.event.Title)+"\n"+detail)

		label := []rune(e.event.Title)
		if len(label) > agendaLabelLen {
			label = append(label[:agendaLabelLen], '…')
		}
		current.Actions = append(current.Actions, &model.PostAction{
			Id:   fmt.Sprintf("open%d", i),
			Type: model.PostActionTypeButton,
			Name: string(label),
			Integration: &model.PostActionIntegration{
				URL:     "/plugins/" + PluginId + agendaPath,
				Context: map[string]interface{}{contextEventID: e.event.Id, contextOccurrence: e.occurrence},
			},
		})
	}
	flush()
	return response, nil
}

// cardPostFor finds a card for the occurrence in a channel the person belongs to, the
// current one first. Being able to read a channel isn't enough: an admin can read
// other people's direct messages.
func (p *Plugin) cardPostFor(userID, channelID, eventID, occurrence string) (*model.Post, error) {
	cards, err := p.rsvpDB().EventCards(eventID)
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(cards, func(a, b *EventCard) int {
		switch {
		case a.ChannelID == channelID && b.ChannelID != channelID:
			return -1
		case b.ChannelID == channelID && a.ChannelID != channelID:
			return 1
		}
		return 0
	})
	for _, card := range cards {
		if card.Occurrence != occurrence {
			continue
		}
		if _, appErr := p.API.GetChannelMember(card.ChannelID, userID); appErr != nil {
			continue
		}
		posted, err := p.cardByRef(eventCardKind, card.ID)
		if err != nil {
			continue
		}
		if post, appErr := p.API.GetPost(posted.PostID); appErr == nil && post.DeleteAt == 0 {
			return post, nil
		}
	}
	return nil, nil
}

// openEventCard links to the card, posting one in the person's direct message with the
// bot if there is none they can see.
func (p *Plugin) openEventCard(userID, channelID, teamID, eventID, occurrence string) (string, error) {
	event, err := p.signupDB().Event(eventID)
	if errors.Is(err, EventNotFound) || (err == nil && !p.canViewEvent(userID, event)) {
		return "That event is no longer on your calendar.", nil
	}
	if err != nil {
		return "", err
	}

	// Two quick taps must not post two cards.
	p.agendaLock.Lock()
	defer p.agendaLock.Unlock()

	post, err := p.cardPostFor(userID, channelID, eventID, occurrence)
	if err != nil {
		return "", err
	}
	sent := ""
	if post == nil {
		direct, appErr := p.API.GetDirectChannel(userID, p.BotId)
		if appErr != nil {
			return "", appErr
		}
		if err := p.postEventCard(userID, direct.Id, event, occurrence); err != nil {
			return "", err
		}
		if post, err = p.cardPostFor(userID, direct.Id, eventID, occurrence); err != nil || post == nil {
			return "I sent the card to your direct message with **calendar**.", err
		}
		sent = "I sent the card to your direct message with **calendar**. "
	}

	// A direct message has no team of its own; the link uses the one they are in.
	if channel, appErr := p.API.GetChannel(post.ChannelId); appErr == nil && channel.TeamId != "" {
		teamID = channel.TeamId
	}
	team, appErr := p.API.GetTeam(teamID)
	if appErr != nil {
		return "", appErr
	}
	site := ""
	if url := p.API.GetConfig().ServiceSettings.SiteURL; url != nil {
		site = strings.TrimRight(*url, "/")
	}
	return sent + "[Open the card for " + safeText(event.Title) + "](" + site + "/" + team.Name + "/pl/" + post.Id + ")", nil
}

func (p *Plugin) handleAgendaOpen(w http.ResponseWriter, r *http.Request) {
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
	eventID, _ := request.Context[contextEventID].(string)
	occurrence, _ := request.Context[contextOccurrence].(string)
	reply, err := p.openEventCard(userID, request.ChannelId, request.TeamId, eventID, occurrence)
	if err != nil {
		p.API.LogError("can't open an event card", "error", err.Error())
		reply = "Sorry, I couldn't open that card."
	}
	writeJSON(w, &model.PostActionIntegrationResponse{EphemeralText: reply})
}
