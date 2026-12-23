package main

import (
	"fmt"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
	"sort"
	"strings"
	"time"
)

const (
	calCommand = "cal"
	calHelp    = "#### Family Calendar\n" +
		"- `/cal` — today's events\n" +
		"- `/cal week` — this week's events, Sunday to Saturday\n" +
		"- `/cal help` — this help\n\n" +
		"The calendar bot sends the lists to you in a direct message. Times are in your time zone."
	listTimeLayout = "Mon Jan 2, 3:04 PM"
)

func (p *Plugin) createCalCommand() (*model.Command, error) {
	return &model.Command{
		Trigger:          calCommand,
		AutoComplete:     true,
		AutoCompleteDesc: "Get calendar events.",
		AutoCompleteHint: "[command]",
	}, nil
}

func (p *Plugin) ExecuteCommand(c *plugin.Context, args *model.CommandArgs) (response *model.CommandResponse, appErr *model.AppError) {
	defer p.recoverPanic("slash command", func() { response, appErr = nil, SomethingWentWrong })

	split := strings.Fields(args.Command)
	command := split[0]
	action := ""
	if len(split) > 1 {
		action = split[1]
	}

	if command == "/"+familyCommand {
		option := ""
		if len(split) > 2 {
			option = split[2]
		}
		return p.executeFamilyCommand(args, action, option)
	}
	if command != "/"+calCommand {
		return &model.CommandResponse{}, nil
	}

	switch action {
	case "help":
		return &model.CommandResponse{
			ResponseType: model.CommandResponseTypeEphemeral,
			Text:         calHelp,
		}, nil
	case "week":
		return p.executeWeekCommand(c, args)
	default:
		return p.executeTodayCommand(c, args)
	}
}

func (p *Plugin) executeTodayCommand(
	c *plugin.Context,
	args *model.CommandArgs,
) (*model.CommandResponse, *model.AppError) {
	user, appErr := p.API.GetUser(args.UserId)
	if appErr != nil {
		return nil, NotAuthorizedError
	}

	userLoc := p.GetUserLocation(user)

	now := time.Now().UTC().In(userLoc)

	start := time.Date(
		now.Year(),
		now.Month(),
		now.Day(),
		0,
		0,
		0,
		0,
		userLoc,
	)

	end := start.Add(time.Hour * 24)

	events, eventsError := p.GetUserEventsUTC(user.Id, userLoc, start.In(time.UTC), end.In(time.UTC))

	if eventsError != nil {
		p.API.LogError(eventsError.Error())
		return nil, eventsError
	}

	for ind, event := range events {
		events[ind].Start = event.Start.In(userLoc)
		events[ind].End = event.End.In(userLoc)
	}

	message := p.eventTable(events)

	dChannel, dChannelErr := p.API.GetDirectChannel(user.Id, p.BotId)
	if dChannelErr != nil {
		p.API.LogError(dChannelErr.Error())
		return nil, SomethingWentWrong
	}

	_, postCreateError := p.API.CreatePost(&model.Post{
		UserId:    p.BotId,
		Message:   message,
		ChannelId: dChannel.Id,
	})
	if postCreateError != nil {
		return nil, postCreateError
	}
	return &model.CommandResponse{}, nil
}

func (p *Plugin) executeWeekCommand(
	c *plugin.Context,
	args *model.CommandArgs,
) (*model.CommandResponse, *model.AppError) {
	user, appErr := p.API.GetUser(args.UserId)
	if appErr != nil {
		return nil, NotAuthorizedError
	}

	userLoc := p.GetUserLocation(user)

	now := time.Now().UTC().In(userLoc)

	today := time.Date(
		now.Year(),
		now.Month(),
		now.Day(),
		0,
		0,
		0,
		0,
		userLoc,
	)

	start := today.Add(-time.Hour * 24 * time.Duration(today.Weekday()))

	end := start.Add(time.Hour * 24 * 7)

	events, eventsError := p.GetUserEventsUTC(user.Id, userLoc, start.In(time.UTC), end.In(time.UTC))

	if eventsError != nil {
		p.API.LogError(eventsError.Error())
		return nil, eventsError
	}

	for ind, event := range events {
		events[ind].Start = event.Start.In(userLoc)
		events[ind].End = event.End.In(userLoc)
	}

	message := p.eventTable(events)

	dChannel, dChannelErr := p.API.GetDirectChannel(user.Id, p.BotId)
	if dChannelErr != nil {
		p.API.LogError(dChannelErr.Error())
		return nil, SomethingWentWrong
	}

	_, postCreateError := p.API.CreatePost(&model.Post{
		UserId:    p.BotId,
		Message:   message,
		ChannelId: dChannel.Id,
	})
	if postCreateError != nil {
		return nil, postCreateError
	}
	return &model.CommandResponse{}, nil
}

// eventTable lists events, soonest first. Their times must already be in the reader's zone.
func (p *Plugin) eventTable(events []Event) string {
	sort.Slice(events, func(i, j int) bool {
		return events[i].Start.Before(events[j].Start)
	})

	cell := strings.NewReplacer("|", "\\|", "\n", " ")
	message := "| time | title | channel |\n| -----| ------| ------- |\n"
	for _, event := range events {
		channelName := "-"
		if event.Channel != nil {
			channel, err := p.API.GetChannel(*event.Channel)
			if err != nil {
				p.API.LogError(err.Error())
			} else if channel.DisplayName != "" {
				channelName = channel.DisplayName
			}
		}
		message += fmt.Sprintf("| %s | %s | %s |\n", event.Start.Format(listTimeLayout), cell.Replace(event.Title), cell.Replace(channelName))
	}
	return message
}
