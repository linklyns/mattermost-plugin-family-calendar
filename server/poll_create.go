package main

// Making a poll, from the /family poll dialog or the web form.

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mattermost/mattermost/server/public/model"
)

const (
	pollCardKind = "poll"

	formPoll = "poll"

	fieldTitle       = "title"
	fieldDescription = "description"
	fieldOptions     = "options"
	fieldDeadline    = "deadline"
	fieldMustAttend  = "must_attend"

	maxPollTitle       = 150
	maxPollDescription = 1000
	reminderLead       = 24 * time.Hour
)

type pollInput struct {
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Options     string   `json:"options"` // one per line
	Deadline    string   `json:"deadline"`
	MustAttend  []string `json:"must_attend"`
}

// canStartPoll says whether the user belongs to the channel and may post in it.
func (p *Plugin) canStartPoll(userID, channelID string) bool {
	if _, appErr := p.API.GetChannelMember(channelID, userID); appErr != nil {
		return false
	}
	return p.API.HasPermissionToChannel(userID, channelID, model.PermissionCreatePost)
}

// createPoll checks the input and posts the poll's card. Problems with what was typed
// come back by field; the caller has already checked canStartPoll.
func (p *Plugin) createPoll(userID, channelID string, input pollInput, now time.Time) (*Poll, map[string]string, error) {
	user, appErr := p.API.GetUser(userID)
	if appErr != nil {
		return nil, nil, appErr
	}
	loc := p.GetUserLocation(user)
	problems := map[string]string{}

	poll := &Poll{
		ID: model.NewId(), ChannelID: channelID, CreatorID: userID,
		Title:       strings.TrimSpace(input.Title),
		Description: strings.TrimSpace(input.Description),
		Timezone:    loc.String(),
		MustAttend:  []string{},
		Status:      pollOpen,
		CreatedAt:   now.UnixMilli(),
	}
	if poll.Title == "" || utf8.RuneCountInString(poll.Title) > maxPollTitle {
		problems[fieldTitle] = fmt.Sprintf("Write a title of up to %d characters.", maxPollTitle)
	}
	if utf8.RuneCountInString(poll.Description) > maxPollDescription {
		problems[fieldDescription] = fmt.Sprintf("Keep this under %d characters.", maxPollDescription)
	}

	seen := map[when]bool{}
	for _, line := range strings.Split(input.Options, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		w, err := parseWhen(line, now, loc)
		if err != nil {
			problems[fieldOptions] = fmt.Sprintf("%q: %s.", line, err)
			break
		}
		if seen[w] {
			continue
		}
		seen[w] = true
		option := &PollOption{ID: model.NewId(), Sort: len(poll.Options), Votes: map[string]string{}}
		if w.AllDay {
			option.Date = w.Start.Format(time.DateOnly)
		} else {
			option.Start, option.End = w.Start.UnixMilli(), w.End.UnixMilli()
		}
		poll.Options = append(poll.Options, option)
	}
	if problems[fieldOptions] == "" && (len(poll.Options) == 0 || len(poll.Options) > maxPollOptions) {
		problems[fieldOptions] = fmt.Sprintf("Give between 1 and %d dates, one per line.", maxPollOptions)
	}

	if text := strings.TrimSpace(input.Deadline); text != "" {
		deadline, err := parseDeadline(text, now, loc)
		switch {
		case err != nil:
			problems[fieldDeadline] = fmt.Sprintf("%s.", err)
		case !deadline.After(now):
			problems[fieldDeadline] = "Pick a time that hasn't passed."
		default:
			poll.Deadline = deadline.UnixMilli()
			// With less than a day to go, everyone has just seen the poll.
			poll.Reminded = deadline.Sub(now) <= reminderLead
		}
	}

	for _, id := range input.MustAttend {
		if id == "" || slices.Contains(poll.MustAttend, id) {
			continue
		}
		if _, appErr := p.API.GetChannelMember(channelID, id); appErr != nil {
			problems[fieldMustAttend] = safeText(p.displayName(id)) + " isn't in this channel."
			continue
		}
		poll.MustAttend = append(poll.MustAttend, id)
	}

	if len(problems) > 0 {
		return nil, problems, nil
	}
	if err := p.pollDB().Create(poll); err != nil {
		return nil, nil, fmt.Errorf("can't save the poll: %w", err)
	}
	if _, err := p.CreateCard(channelID, pollCardKind, poll.ID, p.pollContent(poll)); err != nil {
		return nil, nil, err
	}
	// The poll is up, so a missing organizer card can be re-posted later.
	if err := p.postPrivateCard(userID, pollOrgCardKind, poll.ID, p.pollOrganizerContent(poll)); err != nil {
		p.API.LogError("can't post the organizer card", "error", err.Error())
	}
	return poll, nil, nil
}

func pollDialog() model.Dialog {
	return model.Dialog{
		CallbackId:  formPoll,
		Title:       "When works for you?",
		SubmitLabel: "Post poll",
		Elements: []model.DialogElement{
			{DisplayName: "Title", Name: fieldTitle, Type: "text", MaxLength: maxPollTitle, Placeholder: "Sunday dinner"},
			{DisplayName: "Details", Name: fieldDescription, Type: "textarea", Optional: true, MaxLength: maxPollDescription},
			{
				DisplayName: "Dates, one per line", Name: fieldOptions, Type: "textarea", MaxLength: 1000,
				Placeholder: "Sat Jan 9\nJan 10 5pm-8pm",
				HelpText:    fmt.Sprintf("Up to %d. A date alone means all day.", maxPollOptions),
			},
			{
				DisplayName: "Vote by", Name: fieldDeadline, Type: "text", Optional: true, MaxLength: 50,
				Placeholder: "Jan 6 8pm",
				HelpText:    "People who haven't voted get a reminder a day before.",
			},
			{
				DisplayName: "Must attend", Name: fieldMustAttend, Type: "select", DataSource: "users",
				MultiSelect: true, Optional: true,
				HelpText: "Dates these people can't make rank last.",
			},
		},
	}
}

// stringList reads a multiple choice, which arrives as a list or comma-separated.
func stringList(value interface{}) []string {
	switch v := value.(type) {
	case string:
		if v == "" {
			return nil
		}
		return strings.Split(v, ",")
	case []interface{}:
		list := []string{}
		for _, item := range v {
			if s, ok := item.(string); ok {
				list = append(list, s)
			}
		}
		return list
	}
	return nil
}
