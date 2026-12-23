package main

// A day before a poll's deadline, nudge the people who haven't voted.

import (
	"fmt"
	"strings"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
)

const membersPerPage = 100

func (p *Plugin) sendPollReminders(now time.Time) {
	defer p.recoverPanic("poll reminders", nil)

	ids, err := p.pollDB().DueReminders(now.UnixMilli(), now.Add(reminderLead).UnixMilli())
	if err != nil {
		p.API.LogError("can't look for polls to remind about", "error", err.Error())
		return
	}
	for _, id := range ids {
		// Marked first: a failure part way must not send everyone the message again.
		mine, err := p.pollDB().MarkReminded(id)
		if err != nil || !mine {
			continue
		}
		if err := p.remindPoll(id); err != nil {
			p.API.LogError("can't send poll reminders", "poll", id, "error", err.Error())
		}
	}
}

func (p *Plugin) remindPoll(pollID string) error {
	poll, err := p.pollDB().Get(pollID)
	if err != nil {
		return err
	}
	card, err := p.cardByRef(pollCardKind, poll.ID)
	if err != nil {
		return err
	}

	link := ""
	if site := p.API.GetConfig().ServiceSettings.SiteURL; site != nil && *site != "" {
		link = fmt.Sprintf("\n[Open the poll](%s/_redirect/pl/%s)", strings.TrimRight(*site, "/"), card.PostID)
	}
	message := fmt.Sprintf("Voting on **%s** closes %s, and you haven't voted yet.%s", safeText(poll.Title),
		time.UnixMilli(poll.Deadline).In(poll.location()).Format("Mon, Jan 2 at 3:04 PM MST"), link)

	for page := 0; ; page++ {
		members, appErr := p.API.GetChannelMembers(poll.ChannelID, page, membersPerPage)
		if appErr != nil {
			return appErr
		}
		for _, member := range members {
			if member.UserId == p.BotId || poll.hasVoted(member.UserId) {
				continue
			}
			user, appErr := p.API.GetUser(member.UserId)
			if appErr != nil || user.IsBot || user.DeleteAt != 0 {
				continue
			}
			dm, appErr := p.API.GetDirectChannel(member.UserId, p.BotId)
			if appErr != nil {
				p.API.LogError("can't open a direct message", "error", appErr.Error())
				continue
			}
			if _, appErr := p.API.CreatePost(&model.Post{UserId: p.BotId, ChannelId: dm.Id, Message: message}); appErr != nil {
				p.API.LogError("can't send a reminder", "error", appErr.Error())
			}
		}
		if len(members) < membersPerPage {
			return nil
		}
	}
}
