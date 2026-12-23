package main

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
)

const (
	familyCommand = "family"

	upcomingDays     = 14
	upcomingMaxLines = 50

	familyHelp = "#### Family\n" +
		"- `/family upcoming` — your events for the next 14 days\n" +
		"- `/family poll` — ask when works\n" +
		"- `/family signup` — sign-up sheets (coming soon)\n" +
		"- `/family mine` — what you signed up for (coming soon)\n" +
		"- `/family demo` — post a test card with buttons\n" +
		"- `/family help` — this help"
)

var familySubcommands = []struct{ name, description string }{
	{"help", "What /family can do"},
	{"upcoming", "Your events for the next 14 days"},
	{"poll", "Ask when works"},
	{"signup", "Sign-up sheets (coming soon)"},
	{"mine", "What you signed up for (coming soon)"},
	{"demo", "Post a test card with buttons"},
}

func createFamilyCommand() *model.Command {
	menu := model.NewAutocompleteData(familyCommand, "[command]", "Family calendar, polls and sign-ups")
	for _, sub := range familySubcommands {
		menu.AddCommand(model.NewAutocompleteData(sub.name, "", sub.description))
	}
	return &model.Command{
		Trigger:          familyCommand,
		AutoComplete:     true,
		AutoCompleteDesc: "Family calendar, polls and sign-ups",
		AutoCompleteHint: "[command]",
		AutocompleteData: menu,
	}
}

func ephemeral(text string) *model.CommandResponse {
	return &model.CommandResponse{ResponseType: model.CommandResponseTypeEphemeral, Text: text}
}

func (p *Plugin) executeFamilyCommand(args *model.CommandArgs, action string) (*model.CommandResponse, *model.AppError) {
	switch action {
	case "", "help":
		return ephemeral(familyHelp), nil
	case "upcoming":
		return p.executeUpcoming(args.UserId, time.Now())
	case "poll":
		if !p.canStartPoll(args.UserId, args.ChannelId) {
			return ephemeral("You can't start a poll here."), nil
		}
		if err := p.openForm(args.UserId, args.TriggerId, args.ChannelId, formPoll, pollDialog()); err != nil {
			p.API.LogError("can't open the poll dialog", "error", err.Error())
			return ephemeral("Sorry, I couldn't open the poll form."), nil
		}
		return &model.CommandResponse{}, nil
	case "signup", "mine":
		return ephemeral("`/family " + action + "` is coming soon."), nil
	case "demo":
		if _, err := p.CreateCard(args.ChannelId, demoCardKind, model.NewId(), p.demoContent(demoState{})); err != nil {
			p.API.LogError("can't create the demo card", "error", err.Error())
			return ephemeral("Sorry, I couldn't post the card here."), nil
		}
		return &model.CommandResponse{}, nil
	default:
		return ephemeral("I don't know that one.\n\n" + familyHelp), nil
	}
}

// executeUpcoming lists what the user can see from now until two weeks ahead. It is a
// list, not a table, so that it reads well on a phone.
func (p *Plugin) executeUpcoming(userID string, now time.Time) (*model.CommandResponse, *model.AppError) {
	user, appErr := p.API.GetUser(userID)
	if appErr != nil {
		return nil, NotAuthorizedError
	}
	loc := p.GetUserLocation(user)
	until := now.AddDate(0, 0, upcomingDays)

	// Start the search earlier so events already under way are included.
	found, appErr := p.GetUserEventsUTC(userID, loc, now.AddDate(0, 0, -scheduleLookbackDays).UTC(), until.UTC())
	if appErr != nil {
		return nil, appErr
	}
	events := []Event{}
	for _, event := range found {
		if event.End.After(now) && event.Start.Before(until) {
			events = append(events, event)
		}
	}
	if len(events) == 0 {
		return ephemeral("Nothing on your calendar in the next 14 days."), nil
	}
	sort.SliceStable(events, func(i, j int) bool { return events[i].Start.Before(events[j].Start) })

	var text strings.Builder
	text.WriteString("#### Next 14 days\n")
	day := ""
	for i, event := range events {
		if i == upcomingMaxLines {
			fmt.Fprintf(&text, "\n…and %d more.", len(events)-i)
			break
		}
		start := event.Start.In(loc)
		if d := start.Format("Monday, Jan 2"); d != day {
			day = d
			fmt.Fprintf(&text, "\n**%s**\n", day)
		}
		fmt.Fprintf(&text, "- %s — %s\n", start.Format("3:04 PM"), safeText(event.Title))
	}
	return ephemeral(text.String()), nil
}
