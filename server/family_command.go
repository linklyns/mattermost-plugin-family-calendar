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
		"- `/family calendar [week|month]` — the coming days, with RSVP counts and sign-ups\n" +
		"- `/family poll` — ask when works\n" +
		"- `/family poll manage` — get your organizer card again\n" +
		"- `/family signup` — add a sign-up sheet to one of your events\n" +
		"- `/family signup manage` — get your organizer card again\n" +
		"- `/family event` — ask a channel who's coming to one of your events\n" +
		"- `/family household` — say who is in your household, for head counts\n" +
		"- `/family mine` — what you signed up for (coming soon)\n" +
		"- `/family demo` — post a test card with buttons\n" +
		"- `/family help` — this help"
)

var familySubcommands = []struct{ name, description string }{
	{"help", "What /family can do"},
	{"upcoming", "Your events for the next 14 days"},
	{"calendar", "The coming week or month"},
	{"poll", "Ask when works"},
	{"signup", "Add a sign-up sheet to your event"},
	{"event", "Ask who's coming to your event"},
	{"household", "Who is in your household"},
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
		if sub.name == "calendar" {
			data.AddCommand(model.NewAutocompleteData(agendaWeek, "", "The next 7 days"))
			data.AddCommand(model.NewAutocompleteData(agendaMonth, "", "The next 31 days"))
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
	case "calendar":
		return p.executeAgenda(args, option, time.Now()), nil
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
	case "event":
		return p.startEventCard(args), nil
	case "household":
		return p.startHousehold(args), nil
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
	options, err := p.occurrenceChoices(args.UserId, time.Now(), func(eventID, date string) (bool, error) {
		id, err := p.signupDB().SheetForEvent(eventID, date)
		return id == "", err
	})
	if err != nil {
		return failed(err)
	}
	if len(options) == 0 {
		return ephemeral("You have no upcoming event without a sheet. Make one on the web calendar, or with `/family poll`, then try again.")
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
		if sheet, err = p.loadSheet(id); err != nil {
			break
		}
		if sheet.Cancelled || sheet.EventStart.Before(time.Now()) {
			continue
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

const (
	choicesPerSeries = 4
	maxChoices       = 40
)

// occurrenceChoices lists a person's coming event dates for a form, valued "event|date".
func (p *Plugin) occurrenceChoices(userID string, now time.Time, keep func(eventID, date string) (bool, error)) ([]*model.PostActionOptions, error) {
	events, err := p.signupDB().OwnedEvents(userID, now)
	if err != nil {
		return nil, err
	}
	loc := p.userLocation(userID)
	type choice struct {
		start  time.Time
		option *model.PostActionOptions
	}
	choices := []choice{}
	for _, event := range events {
		for _, start := range nextOccurrences(event.Start, event.Recurrence, loc, now, choicesPerSeries) {
			date := ""
			if event.Recurrence != "" {
				date = start.Format(dateKey)
			}
			ok, err := keep(event.Id, date)
			if err != nil {
				return nil, err
			}
			if ok {
				choices = append(choices, choice{start, &model.PostActionOptions{
					Text: start.Format("Mon, Jan 2") + " — " + event.Title, Value: event.Id + "|" + date,
				}})
			}
		}
	}
	sort.SliceStable(choices, func(i, j int) bool { return choices[i].start.Before(choices[j].start) })
	options := []*model.PostActionOptions{}
	for _, c := range choices[:min(len(choices), maxChoices)] {
		options = append(options, c.option)
	}
	return options, nil
}

// startEventCard opens the form for posting one of the person's events.
func (p *Plugin) startEventCard(args *model.CommandArgs) *model.CommandResponse {
	if !p.canStartPoll(args.UserId, args.ChannelId) {
		return ephemeral("You can't post here.")
	}
	choices, err := p.occurrenceChoices(args.UserId, time.Now(), func(string, string) (bool, error) { return true, nil })
	if err == nil && len(choices) == 0 {
		return ephemeral("You have no upcoming event. Make one on the web calendar, or with `/family poll`.")
	}
	if err == nil {
		err = p.openForm(args.UserId, args.TriggerId, args.ChannelId, formEvent, eventDialog(choices))
	}
	return p.formOpened(err)
}

func (p *Plugin) startHousehold(args *model.CommandArgs) *model.CommandResponse {
	if !p.canStartPoll(args.UserId, args.ChannelId) {
		return ephemeral("Run this in a channel you can post in.")
	}
	household, err := p.rsvpDB().HouseholdOf(args.UserId)
	if err == nil {
		if household == nil {
			household = &Household{Members: []string{args.UserId}}
		}
		err = p.openForm(args.UserId, args.TriggerId, args.ChannelId, formHousehold,
			householdDialog(household.Name, household.Members))
	}
	return p.formOpened(err)
}

func (p *Plugin) formOpened(err error) *model.CommandResponse {
	if err != nil {
		p.API.LogError("can't open a form", "error", err.Error())
		return ephemeral("Sorry, I couldn't open the form.")
	}
	return &model.CommandResponse{}
}
