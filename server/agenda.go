package main

// `/family calendar`: the calendar as a phone can show it. The agenda is private to the
// person who asked, and each event's title is a link to its card. It has no buttons: the
// mobile app removes a private (ephemeral) post when its body is tapped.

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
)

const (
	agendaWeek     = "week"
	agendaMonth    = "month"
	agendaMaxLines = 30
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
	response, err := p.agenda(args, heading, days, now)
	if err != nil {
		p.API.LogError("can't list the calendar", "error", err.Error())
		return ephemeral("Sorry, I couldn't read the calendar.")
	}
	return response
}

func (p *Plugin) agenda(args *model.CommandArgs, heading string, days int, now time.Time) (*model.CommandResponse, error) {
	userID := args.UserId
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

	day := ""
	for _, e := range entries {
		if d := e.start.Format("Monday, Jan 2"); d != day {
			day = d
			response.Text += "\n\n##### " + d
		}
		when := "All day"
		if !allDay(e.start, e.end) {
			when = e.start.Format("3:04 PM") + " – " + e.end.Format("3:04 PM")
		}
		detail, err := p.agendaDetail(userID, e, householdOf)
		if err != nil {
			return nil, err
		}
		title := safeText(e.event.Title)
		link, err := p.eventCardLink(userID, args.ChannelId, args.TeamId, e.event, e.occurrence)
		if err != nil {
			// The rest of the calendar is still worth showing.
			p.API.LogError("can't link an event card", "error", err.Error())
		} else if link != "" {
			title = "[" + title + "](" + link + ")"
		}
		response.Text += "\n**" + when + "** " + title + "\n" + detail
	}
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

// eventCardLink is the permalink to the card for one occurrence. If there is none the
// person can see, it first posts one in their direct message with the bot. It is empty
// for an event they may not see.
func (p *Plugin) eventCardLink(userID, channelID, teamID string, event *Event, occurrence string) (string, error) {
	if !p.canViewEvent(userID, event) {
		return "", nil
	}

	// Asking twice at once must not post two cards.
	p.agendaLock.Lock()
	defer p.agendaLock.Unlock()

	post, err := p.cardPostFor(userID, channelID, event.Id, occurrence)
	if err != nil {
		return "", err
	}
	postID, cardChannel := "", ""
	if post != nil {
		postID, cardChannel = post.Id, post.ChannelId
	} else {
		direct, appErr := p.API.GetDirectChannel(userID, p.BotId)
		if appErr != nil {
			return "", appErr
		}
		card, err := p.postEventCard(userID, direct.Id, event, occurrence)
		if err != nil {
			return "", err
		}
		postID, cardChannel = card.PostID, direct.Id
	}

	// A direct message has no team of its own; the link uses the one they are in.
	if channel, appErr := p.API.GetChannel(cardChannel); appErr == nil && channel.TeamId != "" {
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
	return site + "/" + team.Name + "/pl/" + postID, nil
}
