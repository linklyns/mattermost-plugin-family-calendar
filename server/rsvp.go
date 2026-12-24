package main

// Event cards: Going / Maybe / Can't, with head counts per household.

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
)

const (
	eventCardKind = "event"
	formEvent     = "event"
	formHousehold = "household"

	actionGoing = "going"
	actionMaybe = "maybe"
	actionCant  = "cant"
	actionCount = "count"

	fieldAdults  = "adults"
	fieldKids    = "kids"
	fieldName    = "name"
	fieldMembers = "members"

	colorEvent      = "#1e88e5"
	maxDescription  = 300
	maxHouseholdLen = 40
)

var rsvpActions = map[string]string{actionGoing: rsvpGoing, actionMaybe: rsvpMaybe, actionCant: rsvpNo}

func householdWith(all []*Household, userID string) *Household {
	for _, h := range all {
		if slices.Contains(h.Members, userID) {
			return h
		}
	}
	return nil
}

func people(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

func countText(adults, kids int) string {
	text := people(adults, "adult", "adults")
	if kids > 0 {
		text += ", " + people(kids, "kid", "kids")
	}
	return text
}

// postEventCard asks a channel who is coming to one occurrence of an event.
func (p *Plugin) postEventCard(userID, channelID string, event *Event, occurrence string) (*Card, error) {
	card := &EventCard{
		ID: model.NewId(), EventID: event.Id, Occurrence: occurrence,
		ChannelID: channelID, CreatedBy: userID, Title: event.Title,
	}
	if err := p.rsvpDB().CreateEventCard(card); err != nil {
		return nil, err
	}
	content, err := p.eventContent(card, "")
	if err != nil {
		return nil, err
	}
	return p.CreateCard(channelID, eventCardKind, card.ID, content)
}

// shareEvent posts the card for someone's own event.
func (p *Plugin) shareEvent(userID, channelID, eventID, occurrence string) error {
	if !p.canStartPoll(userID, channelID) {
		return ruleError("You can't post in that channel.")
	}
	event, err := p.signupDB().Event(eventID)
	if errors.Is(err, EventNotFound) || (err == nil && event.Owner != userID) {
		return ruleError("Only the person who made the event can post it.")
	}
	if err != nil {
		return err
	}
	if _, ok := occurrenceStart(event.Start, event.Recurrence, p.userLocation(event.Owner), occurrence); !ok {
		return ruleError("The event doesn't happen on that date.")
	}
	_, err = p.postEventCard(userID, channelID, event, occurrence)
	return err
}

// eventContent draws the card. removedTitle is set when the event has just been deleted.
func (p *Plugin) eventContent(card *EventCard, removedTitle string) (CardContent, error) {
	o, err := p.occurrenceOf(card.EventID, card.Occurrence)
	if err != nil {
		return CardContent{}, err
	}
	title := card.Title
	if removedTitle != "" {
		title, o.Cancelled = removedTitle, true
	} else if o.Event != nil {
		title = o.Event.Title
	}
	if o.Cancelled {
		return CardContent{Title: "Cancelled: " + safeText(title), Text: "**Cancelled**", Color: colorPlain}, nil
	}
	// A card opened from the agenda is its opener's own copy.
	if !p.canViewEvent(card.CreatedBy, o.Event) {
		return CardContent{Title: "This event is no longer shared with you", Color: colorPlain}, nil
	}

	when := o.Start.Format("Mon, Jan 2")
	if !allDay(o.Start, o.End) {
		when += " · " + o.Start.Format("3:04 PM") + " – " + o.End.Format("3:04 PM") + "\n_" + timesIn(o.Location) + "_"
	}
	lines := []string{when}
	if d := []rune(o.Event.Description); len(d) > 0 {
		if len(d) > maxDescription {
			d = append(d[:maxDescription], '…')
		}
		lines = append(lines, safeText(string(d)))
	}

	rsvps, err := p.rsvpDB().RSVPs(card.EventID, card.Occurrence)
	if err != nil {
		return CardContent{}, err
	}
	households, err := p.rsvpDB().Households()
	if err != nil {
		return CardContent{}, err
	}
	householdOf, names := map[string]string{}, map[string]string{}
	for _, h := range households {
		names[householdParty+h.ID] = safeText(h.Name)
		for _, userID := range h.Members {
			householdOf[userID] = h.ID
		}
	}
	count := headcount(rsvps, householdOf)
	cache := map[string]string{}
	name := func(r RSVP) string {
		if n := names[r.Party]; n != "" {
			return n
		}
		return p.names(cache, []string{r.UserID})
	}
	list := func(heading string, answers []RSVP, counts bool) {
		if len(answers) == 0 {
			return
		}
		lines = append(lines, heading)
		for _, r := range answers {
			line := "- " + name(r)
			if counts {
				line += " — " + countText(r.Adults, r.Kids)
			}
			lines = append(lines, line)
		}
	}
	going := fmt.Sprintf("**Going: %d**", count.Total())
	if count.Total() > 0 {
		going += " (" + countText(count.Adults, count.Kids) + ")"
		list(going, count.Going, true)
	} else {
		lines = append(lines, going)
	}
	list(fmt.Sprintf("**Maybe: %d**", count.MaybeTotal()), count.Maybe, true)
	list("**Can't:**", count.No, false)

	if links := p.calendarLinks(card.ID, o); links != "" {
		lines = append(lines, "", links)
	}
	return CardContent{
		Title: ":calendar: " + safeText(title),
		Text:  strings.Join(lines, "\n"),
		Color: colorEvent,
		Buttons: []CardButton{
			{ID: actionGoing, Label: "Going", Style: "success"},
			{ID: actionMaybe, Label: "Maybe"},
			{ID: actionCant, Label: "Can't"},
			{ID: actionCount, Label: "How many?"},
		},
	}, nil
}

// redrawEventCards updates every card for one occurrence, or all of an event's when
// all is true.
func (p *Plugin) redrawEventCards(eventID, occurrence string, all bool, removedTitle string) {
	cards, err := p.rsvpDB().EventCards(eventID)
	if err != nil {
		p.API.LogError("can't find event cards", "error", err.Error())
		return
	}
	for _, card := range cards {
		if !all && card.Occurrence != occurrence {
			continue
		}
		content, err := p.eventContent(card, removedTitle)
		if err != nil {
			p.API.LogError("can't draw an event card", "error", err.Error())
			continue
		}
		p.redrawCard(eventCardKind, card.ID, content)
	}
}

func (p *Plugin) syncEventCards(eventID string, removed *Event) {
	p.cardLock.Lock()
	defer p.cardLock.Unlock()
	title := ""
	if removed != nil {
		title = removed.Title
	}
	p.redrawEventCards(eventID, "", true, title)
}

// partyFor is who a person answers for, and what to count if they haven't said.
func (p *Plugin) partyFor(userID string) (party string, adults int, err error) {
	household, err := p.rsvpDB().HouseholdOf(userID)
	if err != nil {
		return "", 0, err
	}
	if household == nil {
		return personParty + userID, 1, nil
	}
	return householdParty + household.ID, len(household.Members), nil
}

// currentRSVP is the party's answer for the occurrence, or a fresh one with the counts
// they gave last time.
func (p *Plugin) currentRSVP(userID string, card *EventCard) (RSVP, error) {
	party, adults, err := p.partyFor(userID)
	if err != nil {
		return RSVP{}, err
	}
	rsvps, err := p.rsvpDB().RSVPs(card.EventID, card.Occurrence)
	if err != nil {
		return RSVP{}, err
	}
	for _, r := range rsvps {
		if r.Party == party {
			return r, nil
		}
	}
	r := RSVP{Party: party, Adults: adults}
	last, err := p.rsvpDB().LastRSVP(party)
	if err != nil {
		return RSVP{}, err
	}
	if last != nil {
		r.Adults, r.Kids = last.Adults, last.Kids
	}
	return r, nil
}

// answer records an RSVP. change edits the party's current one.
func (p *Plugin) answer(userID string, card *EventCard, change func(*RSVP)) (RSVP, error) {
	p.cardLock.Lock()
	defer p.cardLock.Unlock()

	if !p.canStartPoll(userID, card.ChannelID) {
		return RSVP{}, ruleError("You can't answer in this channel.")
	}
	o, err := p.occurrenceOf(card.EventID, card.Occurrence)
	if err != nil {
		return RSVP{}, err
	}
	if o.Cancelled {
		return RSVP{}, ruleError("This event has been cancelled.")
	}
	if !p.canViewEvent(card.CreatedBy, o.Event) {
		return RSVP{}, ruleError("This event is no longer shared with you.")
	}
	r, err := p.currentRSVP(userID, card)
	if err != nil {
		return RSVP{}, err
	}
	change(&r)
	r.UserID, r.Updated = userID, time.Now().UnixMilli()
	if err := p.rsvpDB().SaveRSVP(card.EventID, card.Occurrence, r); err != nil {
		return RSVP{}, err
	}
	// Attendees are per event, so only an event that happens once records it there.
	if o.Event.Recurrence == "" {
		if err := p.rsvpDB().SetMemberStatus(card.EventID, userID, r.Status); err != nil {
			return RSVP{}, err
		}
	}
	p.redrawEventCards(card.EventID, card.Occurrence, false, "")
	return r, nil
}

type rsvpCard struct{ p *Plugin }

func (c *rsvpCard) card(ref string) (*EventCard, error) {
	card, err := c.p.rsvpDB().EventCard(ref)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ruleError("This event card is no longer in use.")
	}
	return card, err
}

func (c *rsvpCard) HandleAction(userID string, posted *Card, action, triggerID string) (string, error) {
	p := c.p
	card, err := c.card(posted.RefID)
	if err != nil {
		return refusedReply(err)
	}
	if action == actionCount {
		r, err := p.currentRSVP(userID, card)
		if err != nil {
			return "", err
		}
		return "", p.openDialog(userID, triggerID, posted, countDialog(r))
	}
	status, ok := rsvpActions[action]
	if !ok {
		return "", fmt.Errorf("unknown RSVP action %q", action)
	}
	r, err := p.answer(userID, card, func(r *RSVP) { r.Status = status })
	if err != nil {
		return refusedReply(err)
	}
	if status == rsvpNo {
		return "Noted: you can't make it.", nil
	}
	return "Counted " + countText(r.Adults, r.Kids) + ". Tap **How many?** to change that.", nil
}

func (c *rsvpCard) HandleDialog(userID string, posted *Card, _ string, submission map[string]interface{}) (map[string]string, error) {
	card, err := c.card(posted.RefID)
	if err != nil {
		return refused(err)
	}
	problems := map[string]string{}
	number := func(field string) int {
		text := strings.TrimSpace(dialogText(submission, field))
		if text == "" {
			return 0
		}
		n, err := strconv.Atoi(text)
		if err != nil || n < 0 || n > maxPerHousehold {
			problems[field] = "Enter a number from 0 to 30."
		}
		return n
	}
	adults, kids := number(fieldAdults), number(fieldKids)
	if len(problems) == 0 && adults+kids == 0 {
		problems[fieldAdults] = "Count at least one person, or tap Can't."
	}
	if len(problems) > 0 {
		return problems, nil
	}
	_, err = c.p.answer(userID, card, func(r *RSVP) {
		r.Adults, r.Kids = adults, kids
		if r.Status != rsvpMaybe {
			r.Status = rsvpGoing
		}
	})
	return refused(err)
}

func countDialog(r RSVP) model.Dialog {
	return model.Dialog{
		CallbackId: actionCount, Title: "How many are coming?", SubmitLabel: "Save",
		Elements: []model.DialogElement{
			textElement(fieldAdults, "Adults", strconv.Itoa(r.Adults), "2", ""),
			textElement(fieldKids, "Kids", strconv.Itoa(r.Kids), "0", ""),
		},
	}
}

func householdDialog(name string, members []string) model.Dialog {
	return model.Dialog{
		CallbackId: formHousehold, Title: "Your household", SubmitLabel: "Save",
		Elements: []model.DialogElement{
			textElement(fieldName, "Name", name, "The Smiths", ""),
			{
				Name: fieldMembers, DisplayName: "Who is in it", Type: "select", DataSource: "users",
				MultiSelect: true, Optional: true, Default: strings.Join(members, ","),
				HelpText: "Include yourself. Take everyone out to delete the household.",
			},
		},
	}
}

func eventDialog(choices []*model.PostActionOptions) model.Dialog {
	return model.Dialog{
		CallbackId: formEvent, Title: "Who's coming?", SubmitLabel: "Post",
		Elements: []model.DialogElement{selectElement(fieldEvent, "Event", "", choices)},
	}
}

// saveHousehold creates or changes the household of the person asking. It reports
// problems by field.
func (p *Plugin) saveHousehold(userID, name string, members []string) (map[string]string, error) {
	p.cardLock.Lock()
	defer p.cardLock.Unlock()

	all, err := p.rsvpDB().Households()
	if err != nil {
		return nil, err
	}
	household := householdWith(all, userID)
	slices.Sort(members)
	members = slices.Compact(members)
	name = strings.TrimSpace(name)

	if household == nil {
		if !slices.Contains(members, userID) {
			return map[string]string{fieldMembers: "Include yourself."}, nil
		}
		household = &Household{ID: model.NewId()}
	}
	if len(members) > 0 && (name == "" || len([]rune(name)) > maxHouseholdLen) {
		return map[string]string{fieldName: "Give it a name of up to 40 letters."}, nil
	}
	for _, id := range members {
		if other := householdWith(all, id); other != nil && other.ID != household.ID {
			return map[string]string{fieldMembers: p.displayName(id) + " is already in " + other.Name + "."}, nil
		}
		if user, appErr := p.API.GetUser(id); appErr != nil || user.IsBot {
			return map[string]string{fieldMembers: "Pick people, not bots."}, nil
		}
	}
	return nil, p.rsvpDB().SaveHousehold(&Household{ID: household.ID, Name: name, Members: members})
}
