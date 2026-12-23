package main

import (
	"database/sql"
	"errors"

	sq "github.com/Masterminds/squirrel"
)

// loadEvent reads one event and its attendees, with no permission check.
func (p *Plugin) loadEvent(eventID string) (*Event, error) {
	querySql, args, err := sq.Select(
		"id", "title", "description", "dt_start", "dt_end",
		"created", "updated", "owner", "channel", "recurrent", "recurrence",
		"color", "team", "visibility", "alert", "alert_time",
	).
		From("calendar_events").
		Where(sq.Eq{"id": eventID}).
		PlaceholderFormat(p.GetDBPlaceholderFormat()).
		ToSql()
	if err != nil {
		return nil, err
	}

	var event Event
	if err = p.DB.Get(&event, querySql, args...); err != nil {
		return nil, err
	}

	querySql, args, err = sq.Select("member").
		From("calendar_members").
		Where(sq.Eq{"event": eventID}).
		PlaceholderFormat(p.GetDBPlaceholderFormat()).
		ToSql()
	if err != nil {
		return nil, err
	}
	if err = p.DB.Select(&event.Attendees, querySql, args...); err != nil {
		return nil, err
	}

	return &event, nil
}

// canViewEvent applies the visibility rules. The owner and anyone listed as an attendee
// always see an event, so people can be invited to it from outside its channel or team.
// Otherwise channel and team events are for current members, and private ones for nobody else.
func (p *Plugin) canViewEvent(userID string, event *Event) bool {
	if event.Owner == userID || contains(event.Attendees, userID) {
		return true
	}

	switch event.Visibility {
	case VisibilityChannel:
		if event.Channel == nil {
			return false
		}
		channels, err := p.GetUserChannels(userID)
		return err == nil && contains(channels, *event.Channel)
	case VisibilityTeam:
		teams, err := p.GetUserTeams(userID)
		return err == nil && contains(teams, event.Team)
	default:
		return false
	}
}

// listFilter applies the same rules to the events a list query found. Those queries
// don't load attendees, so it reads the user's invitations once, when first needed.
type listFilter struct {
	p        *Plugin
	userID   string
	teams    []string
	channels []string
	invited  map[string]bool
}

func (p *Plugin) newListFilter(userID string) *listFilter {
	teams, _ := p.GetUserTeams(userID)
	channels, _ := p.GetUserChannels(userID)
	return &listFilter{p: p, userID: userID, teams: teams, channels: channels}
}

func (f *listFilter) canView(event *Event) bool {
	if event.Owner == f.userID {
		return true
	}

	switch event.Visibility {
	case VisibilityChannel:
		if event.Channel != nil && contains(f.channels, *event.Channel) {
			return true
		}
	case VisibilityTeam:
		if contains(f.teams, event.Team) {
			return true
		}
	default:
		// The list queries only return private events the user owns or attends.
		return true
	}

	return f.isInvited(event.Id)
}

func (f *listFilter) isInvited(eventID string) bool {
	if f.invited == nil {
		f.invited = map[string]bool{}

		querySql, args, err := sq.Select("event").
			From("calendar_members").
			Where(sq.Eq{"member": f.userID}).
			PlaceholderFormat(f.p.GetDBPlaceholderFormat()).
			ToSql()
		ids := []string{}
		if err == nil {
			err = f.p.DB.Select(&ids, querySql, args...)
		}
		if err != nil {
			f.p.API.LogError("can't load invitations", "error", err.Error())
		}
		for _, id := range ids {
			f.invited[id] = true
		}
	}
	return f.invited[eventID]
}

// eventForUser returns an event the user may read. An event they may not see is
// reported as missing, so that ids reveal nothing.
func (p *Plugin) eventForUser(eventID, userID string) (*Event, error) {
	event, err := p.loadEvent(eventID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, EventNotFound
	}
	if err != nil {
		p.API.LogError("can't load event", "error", err.Error())
		return nil, SomethingWentWrong
	}
	if !p.canViewEvent(userID, event) {
		return nil, EventNotFound
	}
	return event, nil
}

// resolveTeam picks a team for an event saved without one: the channel's team, then
// the user's only team, then the team of the channel they viewed last. The server has
// no notion of a "current team", so the last one is the closest to it.
// It returns "" if the user has no team.
func (p *Plugin) resolveTeam(userID string, channelID *string) (string, error) {
	if channelID != nil {
		channel, appErr := p.API.GetChannel(*channelID)
		if appErr != nil {
			return "", appErr
		}
		// Direct and group messages belong to no team.
		if channel.TeamId != "" {
			return channel.TeamId, nil
		}
	}

	teams, appErr := p.GetUserTeams(userID)
	if appErr != nil {
		return "", appErr
	}
	switch len(teams) {
	case 0:
		return "", nil
	case 1:
		return teams[0], nil
	}

	querySql, args, err := sq.Select("c.TeamId").
		From("ChannelMembers cm").
		Join("Channels c ON c.Id = cm.ChannelId").
		Where(sq.And{sq.Eq{"cm.UserId": userID}, sq.NotEq{"c.TeamId": ""}}).
		OrderBy("cm.LastViewedAt DESC").
		Limit(1).
		PlaceholderFormat(p.GetDBPlaceholderFormat()).
		ToSql()
	if err != nil {
		return "", err
	}

	var team string
	if err = p.DB.Get(&team, querySql, args...); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	if contains(teams, team) {
		return team, nil
	}
	return teams[0], nil
}

// placeEvent validates where an event is being saved and fills in a blank team.
// previous is nil for a new event. A channel or team is only checked when it changes,
// so an owner who has since left can still edit their event.
func (p *Plugin) placeEvent(userID string, event, previous *Event) error {
	if event.Channel != nil && *event.Channel == "" {
		event.Channel = nil
	}
	if event.Visibility == "" {
		event.Visibility = VisibilityPrivate
	}
	if event.Visibility == VisibilityChannel && event.Channel == nil {
		return ChannelRequired
	}

	// Reminders are posted to the event's channel whatever its visibility.
	if event.Channel != nil && (previous == nil || previous.Channel == nil || *previous.Channel != *event.Channel) {
		channels, appErr := p.GetUserChannels(userID)
		if appErr != nil {
			return appErr
		}
		if !contains(channels, *event.Channel) {
			return Forbidden
		}
	}

	if event.Team != "" && (previous == nil || previous.Team != event.Team) {
		teams, appErr := p.GetUserTeams(userID)
		if appErr != nil {
			return appErr
		}
		if !contains(teams, event.Team) {
			return Forbidden
		}
	}

	if event.Team == "" && previous != nil && event.Channel == nil {
		event.Team = previous.Team
	}
	if event.Team == "" {
		team, err := p.resolveTeam(userID, event.Channel)
		if err != nil {
			p.API.LogError("can't find a team for the event", "error", err.Error())
			return SomethingWentWrong
		}
		event.Team = team
	}
	if event.Team == "" && previous != nil {
		event.Team = previous.Team
	}

	if event.Visibility == VisibilityTeam && event.Team == "" {
		return TeamRequired
	}
	return nil
}
