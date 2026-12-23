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
		"- `/family poll manage` — get your organizer card again\n" +
		"- `/family signup` — add a sign-up sheet to one of your events\n" +
		"- `/family signup manage` — get your organizer card again\n" +
		"- `/family mine` — what you signed up for (coming soon)\n" +
		"- `/family demo` — post a test card with buttons\n" +
		"- `/family help` — this help"
)

var familySubcommands = []struct{ name, description string }{
	{"help", "What /family can do"},
	{"upcoming", "Your events for the next 14 days"},
	{"poll", "Ask when works"},
	{"signup", "Add a sign-up sheet to your event"},
	{"mine", "What you signed up for (coming soon)"},
	{"demo", "Post a test card with buttons"},
}

func createFamilyCommand() *model.Command {
	menu := model.NewAutocompleteData(familyCommand, "[command]", "Family calendar, polls and sign-ups")
	for _, sub := range familySubcommands {
		data := model.NewAutocompleteData(sub.name, "", sub.description)
		if sub.name == "poll" || sub.name == "signup" {
			data.AddCommand(model.NewAutocompleteData(manageOption, "", "Get your organizer card again"))
		}
		menu.AddCommand(data)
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

func (p *Plugin) executeFamilyCommand(args *model.CommandArgs, action, option string) (*model.CommandResponse, *model.AppError) {
	switch action {
	case "", "help":
		return ephemeral(familyHelp), nil
	case "upcoming":
		return p.executeUpcoming(args.UserId, time.Now())
	case "poll":
		if option == manageOption {
			return p.managePolls(args.UserId, args.ChannelId), nil
		}
		if !p.canStartPoll(args.UserId, args.ChannelId) {
			return ephemeral("You can't start a poll here."), nil
		}
		if err := p.openForm(args.UserId, args.TriggerId, args.ChannelId, formPoll, pollDialog()); err != nil {
			p.API.LogError("can't open the poll dialog", "error", err.Error())
			return ephemeral("Sorry, I couldn't open the poll form."), nil
		}
		return &model.CommandResponse{}, nil
	case "signup":
		if option == manageOption {
			return p.manageSheets(args.UserId, args.ChannelId), nil
		}
		return p.startSheet(args), nil
	case "mine":
		return ephemeral("`/family mine` is coming soon."), nil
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

const manageOption = "manage"

// startSheet opens the new-sheet form, listing the person's own upcoming events.
func (p *Plugin) startSheet(args *model.CommandArgs) *model.CommandResponse {
	if !p.canStartPoll(args.UserId, args.ChannelId) {
		return ephemeral("You can't post a sign-up sheet here.")
	}
	failed := func(err error) *model.CommandResponse {
		p.API.LogError("can't open the sign-up form", "error", err.Error())
		return ephemeral("Sorry, I couldn't open the sign-up form.")
	}
	events, err := p.signupDB().OwnedEvents(args.UserId, time.Now())
	if err != nil {
		return failed(err)
	}
	if len(events) == 0 {
		return ephemeral("You have no upcoming event without a sheet. Make one on the web calendar, or with `/family poll`, then try again.")
	}
	user, appErr := p.API.GetUser(args.UserId)
	if appErr != nil {
		return failed(appErr)
	}
	loc := p.GetUserLocation(user)
	options := make([]*model.PostActionOptions, len(events))
	for i, event := range events {
		options[i] = &model.PostActionOptions{Text: event.Start.In(loc).Format("Jan 2") + " — " + event.Title, Value: event.Id}
	}
	if err := p.openForm(args.UserId, args.TriggerId, args.ChannelId, formSheet, sheetDialog(formSheet, options)); err != nil {
		return failed(err)
	}
	return &model.CommandResponse{}
}

// managePolls sends the person the organizer cards for their open polls here again.
func (p *Plugin) managePolls(userID, channelID string) *model.CommandResponse {
	ids, err := p.pollDB().OpenByCreator(userID, channelID)
	if err == nil && len(ids) == 0 {
		return ephemeral("You have no open poll in this channel.")
	}
	for _, id := range ids {
		var poll *Poll
		if poll, err = p.pollDB().Get(id); err != nil {
			break
		}
		if err = p.postPrivateCard(userID, pollOrgCardKind, id, p.pollOrganizerContent(poll)); err != nil {
			break
		}
	}
	return p.managed(err)
}

func (p *Plugin) manageSheets(userID, channelID string) *model.CommandResponse {
	ids, err := p.signupDB().SheetsByCreator(userID, channelID)
	if err == nil && len(ids) == 0 {
		return ephemeral("You have no upcoming sign-up sheet in this channel.")
	}
	for _, id := range ids {
		var sheet *Sheet
		if sheet, err = p.signupDB().Get(id); err != nil {
			break
		}
		if err = p.postPrivateCard(userID, sheetOrgCardKind, id, p.sheetOrganizerContent(sheet)); err != nil {
			break
		}
	}
	return p.managed(err)
}

func (p *Plugin) managed(err error) *model.CommandResponse {
	if err != nil {
		p.API.LogError("can't post an organizer card", "error", err.Error())
		return ephemeral("Sorry, that didn't work. Please try again.")
	}
	return ephemeral("I've sent it to your direct message with the calendar bot.")
}
