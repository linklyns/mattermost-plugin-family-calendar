package main

// The shared sheet card, the organizer's private card, the swap request and their dialogs.

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
)

const (
	sheetCardKind    = "sheet"
	sheetOrgCardKind = "sheetorg"
	swapCardKind     = "sheetswap"
	formSheet        = "sheet"

	actionClaim   = "claim"
	actionMine    = "mine"
	actionSwap    = "swap"
	actionMessage = "message"
	actionExport  = "export"
	actionNext    = "nextsheet"
	actionAccept  = "accept"
	actionDecline = "decline"

	fieldEvent    = "event"
	fieldTemplate = "template"
	fieldSlots    = "slots"
	fieldSlot     = "slot"
	fieldQty      = "qty"
	fieldNote     = "note"
	fieldFor      = "for"
	fieldClaim    = "claim"
	fieldDo       = "do"
	fieldTheirs   = "theirs"
	fieldMessage  = "message"
	fieldIfShort  = "ifshort"

	doChange = "change"
	doDrop   = "drop"

	colorSheet = "#7c4dff"
)

// sheetLocation is the time zone a sheet's times are shown in: its maker's.
func (p *Plugin) sheetLocation(sheet *Sheet) *time.Location {
	user, appErr := p.API.GetUser(sheet.CreatedBy)
	if appErr != nil {
		return time.UTC
	}
	return p.GetUserLocation(user)
}

func (p *Plugin) sheetWhen(sheet *Sheet) string {
	if sheet.Cancelled {
		return "**Cancelled**"
	}
	loc := p.sheetLocation(sheet)
	start := sheet.EventStart.In(loc)
	if start.Hour() == 0 && start.Minute() == 0 {
		return start.Format("Mon, Jan 2")
	}
	return start.Format("Mon, Jan 2 · 3:04 PM") + "\n_" + timesIn(loc) + "_"
}

// claimant names who is bringing something, and for whom.
func (p *Plugin) claimant(cache map[string]string, claim *Claim) string {
	name := p.names(cache, []string{claim.UserID})
	if claim.OnBehalf != "" {
		return safeText(claim.OnBehalf) + " (via " + name + ")"
	}
	return name
}

// describeClaim is "Pie ×2", with the note if there is one.
func describeClaim(sheet *Sheet, claim *Claim) string {
	slot := sheet.slot(claim.SlotID)
	if slot == nil {
		return "a slot"
	}
	text := fmt.Sprintf("%s ×%d", safeText(slot.Label), claim.Qty)
	if claim.Note != "" {
		text += " (" + safeText(claim.Note) + ")"
	}
	return text
}

// sheetBody lists the slots by category, in the order the categories first appear.
func (p *Plugin) sheetBody(sheet *Sheet, cache map[string]string) []CardContent {
	sections := []CardContent{}
	index := map[string]int{}
	for _, slot := range sheet.Slots {
		i, ok := index[slot.Category]
		if !ok {
			i = len(sections)
			index[slot.Category] = i
			sections = append(sections, CardContent{Title: safeText(slot.Category), Color: colorSheet})
		}
		line := fmt.Sprintf("**%s** — %d/%d", safeText(slot.Label), slot.taken(), slot.Needed)
		if slot.open() == 0 {
			line += " :white_check_mark:"
		}
		waiting := []string{}
		for _, claim := range slot.Claims {
			entry := p.claimant(cache, claim) + " ×" + strconv.Itoa(claim.Qty)
			if claim.Note != "" {
				entry += " — " + safeText(claim.Note)
			}
			if claim.Waitlisted {
				waiting = append(waiting, entry)
			} else {
				line += "\n- " + entry
			}
		}
		if len(waiting) > 0 {
			line += "\n_Waitlist: " + strings.Join(waiting, "; ") + "_"
		}
		if sections[i].Text != "" {
			sections[i].Text += "\n\n"
		}
		sections[i].Text += line
	}
	return sections
}

func filled(sheet *Sheet) (taken, needed int) {
	for _, slot := range sheet.Slots {
		taken += min(slot.taken(), slot.Needed)
		needed += slot.Needed
	}
	return taken, needed
}

// sheetTitle names the date, which tells apart the sheets of a repeating event.
func (p *Plugin) sheetTitle(sheet *Sheet) string {
	if sheet.Cancelled {
		return "Cancelled: " + safeText(sheet.EventTitle)
	}
	return "Sign up: " + safeText(sheet.EventTitle) + " — " + sheet.EventStart.In(p.sheetLocation(sheet)).Format("Mon, Jan 2")
}

func (p *Plugin) sheetContent(sheet *Sheet) CardContent {
	taken, needed := filled(sheet)
	content := CardContent{
		Title:    ":memo: " + p.sheetTitle(sheet),
		Text:     fmt.Sprintf("%s\n%d of %d spots filled", p.sheetWhen(sheet), taken, needed),
		Color:    colorSheet,
		Sections: p.sheetBody(sheet, map[string]string{}),
	}
	if !sheet.Cancelled {
		content.Buttons = []CardButton{
			{ID: actionClaim, Label: "Claim", Style: "primary"},
			{ID: actionMine, Label: "My claims"},
			{ID: actionSwap, Label: "Swap"},
		}
	}
	return content
}

func (p *Plugin) sheetOrganizerContent(sheet *Sheet) CardContent {
	taken, needed := filled(sheet)
	lines := []string{"Only you can see this.", p.sheetWhen(sheet), fmt.Sprintf("**%d of %d spots filled**", taken, needed)}
	open := []string{}
	for _, slot := range sheet.Slots {
		if n := slot.open(); n > 0 {
			open = append(open, fmt.Sprintf("%s (%d)", safeText(slot.Label), n))
		}
	}
	if len(open) > 0 {
		lines = append(lines, "Still open: "+strings.Join(open, ", "))
	}
	content := CardContent{
		Title: "Your sign-up sheet: " + safeText(sheet.EventTitle),
		Text:  strings.Join(lines, "\n"),
		Color: colorSheet,
	}
	if sheet.Cancelled {
		content.Title, content.Text = "Cancelled: "+safeText(sheet.EventTitle), "**Cancelled**"
		return content
	}
	content.Buttons = []CardButton{
		{ID: actionMessage, Label: "Message everyone", Style: "primary"},
		{ID: actionExport, Label: "Export CSV"},
	}
	if sheet.Recurrence != "" {
		content.Buttons = append(content.Buttons, CardButton{ID: actionNext, Label: "Add sign-up sheet for next occurrence"})
	}
	return content
}

// swapContent is the request on the other person's card. outcome is set once answered.
func (p *Plugin) swapContent(sheet *Sheet, swap *Swap, outcome string) CardContent {
	content := CardContent{Title: "Swap request: " + safeText(sheet.EventTitle), Color: colorSheet}
	if outcome != "" {
		content.Text = outcome
		return content
	}
	_, offered := sheet.claim(swap.FromClaim)
	_, wanted := sheet.claim(swap.ToClaim)
	if offered == nil || wanted == nil {
		content.Text = "This swap is off."
		return content
	}
	content.Text = fmt.Sprintf("%s would like to trade with you.\nYou'd give up: **%s**\nYou'd take on: **%s**",
		safeText(p.displayName(swap.FromUser)), describeClaim(sheet, wanted), describeClaim(sheet, offered))
	content.Buttons = []CardButton{
		{ID: actionAccept, Label: "Accept", Style: "success"},
		{ID: actionDecline, Label: "Decline"},
	}
	return content
}

func textElement(name, label, value, placeholder, help string) model.DialogElement {
	return model.DialogElement{
		Name: name, DisplayName: label, Type: "text", Default: value,
		Placeholder: placeholder, HelpText: help, Optional: true, MaxLength: 150,
	}
}

func selectElement(name, label, value string, options []*model.PostActionOptions) model.DialogElement {
	return model.DialogElement{Name: name, DisplayName: label, Type: "select", Default: value, Options: options}
}

// sheetDialog asks what a new sheet should hold. events is nil when the event is
// already known.
func sheetDialog(callbackID string, events []*model.PostActionOptions) model.Dialog {
	templates := []*model.PostActionOptions{}
	for _, t := range sheetTemplates {
		templates = append(templates, &model.PostActionOptions{Text: t.Name, Value: t.ID})
	}
	templates = append(templates, &model.PostActionOptions{Text: "Blank", Value: templateNone})

	elements := []model.DialogElement{}
	if events != nil {
		elements = append(elements, selectElement(fieldEvent, "Event", "", events))
	}
	elements = append(elements,
		selectElement(fieldTemplate, "Start from", sheetTemplates[1].ID, templates),
		model.DialogElement{
			Name: fieldSlots, DisplayName: "Add slots", Type: "textarea", Optional: true, MaxLength: 2000,
			Placeholder: "Sides: Salad x2\nJobs: Bring chairs",
			HelpText:    "One per line. Category and quantity are optional.",
		})
	return model.Dialog{CallbackId: callbackID, Title: "New sign-up sheet", SubmitLabel: "Post sheet", Elements: elements}
}

func dialogText(submission map[string]interface{}, name string) string {
	switch v := submission[name].(type) {
	case string:
		return v
	case float64:
		return strconv.Itoa(int(v))
	}
	return ""
}

// refused turns a rule's refusal into a message on the open form.
func refused(err error) (map[string]string, error) {
	var rule ruleError
	if errors.As(err, &rule) {
		return nil, dialogMessage(rule)
	}
	return nil, err
}

// refusedReply does the same for a button tap.
func refusedReply(err error) (string, error) {
	var rule ruleError
	if errors.As(err, &rule) {
		return string(rule), nil
	}
	return "", err
}

func (p *Plugin) submitSheet(userID, channelID, eventID string, submission map[string]interface{}) (map[string]string, error) {
	if eventID == "" {
		return map[string]string{fieldEvent: "Pick an event."}, nil
	}
	eventID, date, _ := strings.Cut(eventID, "|")
	_, err := p.createSheet(userID, channelID, eventID, date, dialogText(submission, fieldTemplate), dialogText(submission, fieldSlots))
	return refused(err)
}

// parseQty reads a typed quantity. Empty gives the fallback.
func parseQty(text string, fallback int) (int, bool) {
	if strings.TrimSpace(text) == "" {
		return fallback, true
	}
	n, err := strconv.Atoi(strings.TrimSpace(text))
	return n, err == nil && n >= 1 && n <= maxClaimQty
}

type sheetCard struct{ p *Plugin }

func (c *sheetCard) HandleAction(userID string, card *Card, action, triggerID string) (string, error) {
	p := c.p
	sheet, err := p.sheetFor(userID, card.RefID)
	if err != nil {
		return refusedReply(err)
	}
	cache := map[string]string{}
	option := func(claim *Claim, who string) *model.PostActionOptions {
		text := describeClaim(sheet, claim)
		if who != "" {
			text = who + " — " + text
		}
		if claim.Waitlisted {
			text += " (waitlist)"
		}
		return &model.PostActionOptions{Text: text, Value: claim.ID}
	}
	mine := sheet.claimsBy(userID)

	switch action {
	case actionClaim:
		slots := []*model.PostActionOptions{}
		for _, slot := range sheet.Slots {
			state := fmt.Sprintf("%d open", slot.open())
			if slot.open() == 0 {
				state = "full, joins waitlist"
			}
			slots = append(slots, &model.PostActionOptions{
				Text: fmt.Sprintf("%s: %s (%s)", slot.Category, slot.Label, state), Value: slot.ID,
			})
		}
		return "", p.openDialog(userID, triggerID, card, model.Dialog{
			CallbackId: actionClaim, Title: "Sign up", SubmitLabel: "Sign up",
			Elements: []model.DialogElement{
				selectElement(fieldSlot, "What", "", slots),
				textElement(fieldQty, "How many", "1", "1", ""),
				textElement(fieldNote, "Note", "", "Grandma's rolls", ""),
				textElement(fieldFor, "For someone else", "", "Their name", "Leave empty if it's you."),
				{
					Name: fieldIfShort, DisplayName: "If there isn't enough left", Type: "select", Optional: true,
					HelpText: "Only needed if you ask for more than is open.",
					Options: []*model.PostActionOptions{
						{Text: "Take what's left", Value: shortTake}, {Text: "Join the waitlist", Value: shortWait},
					},
				},
			},
		})

	case actionMine:
		if len(mine) == 0 {
			return "You haven't signed up for anything on this sheet.", nil
		}
		claims := []*model.PostActionOptions{}
		for _, claim := range mine {
			claims = append(claims, option(claim, ""))
		}
		// With one claim the fields start with what it has now.
		current := &Claim{}
		selected := ""
		qty := ""
		if len(mine) == 1 {
			current, selected, qty = mine[0], mine[0].ID, strconv.Itoa(mine[0].Qty)
		}
		return "", p.openDialog(userID, triggerID, card, model.Dialog{
			CallbackId: actionMine, Title: "My claims", SubmitLabel: "Save",
			Elements: []model.DialogElement{
				selectElement(fieldClaim, "Which", selected, claims),
				selectElement(fieldDo, "Do what", doChange, []*model.PostActionOptions{
					{Text: "Change it", Value: doChange}, {Text: "Drop it", Value: doDrop},
				}),
				textElement(fieldQty, "How many", qty, "", "Empty keeps it as it is."),
				textElement(fieldNote, "Note", current.Note, "", "Empty keeps it, - clears it."),
				textElement(fieldFor, "For someone else", current.OnBehalf, "", "Empty keeps it, - clears it."),
			},
		})

	case actionSwap:
		offers, others := []*model.PostActionOptions{}, []*model.PostActionOptions{}
		for _, claim := range mine {
			if !claim.Waitlisted {
				offers = append(offers, option(claim, ""))
			}
		}
		for _, slot := range sheet.Slots {
			for _, claim := range slot.Claims {
				if claim.UserID != userID && !claim.Waitlisted {
					others = append(others, option(claim, p.claimant(cache, claim)))
				}
			}
		}
		if len(offers) == 0 {
			return "You need a spot of your own before you can swap.", nil
		}
		if len(others) == 0 {
			return "Nobody else has signed up yet.", nil
		}
		return "", p.openDialog(userID, triggerID, card, model.Dialog{
			CallbackId: actionSwap, Title: "Swap", SubmitLabel: "Ask them",
			Elements: []model.DialogElement{
				selectElement(fieldClaim, "Give up", "", offers),
				selectElement(fieldTheirs, "In exchange for", "", others),
			},
		})
	}
	return "", fmt.Errorf("unknown sheet action %q", action)
}

func (c *sheetCard) HandleDialog(userID string, card *Card, callbackID string, submission map[string]interface{}) (map[string]string, error) {
	p := c.p
	now := time.Now()
	text := func(name string) string { return dialogText(submission, name) }
	badQty := map[string]string{fieldQty: "Enter a number from 1 to 99."}
	tell := func(message string) {
		p.API.SendEphemeralPost(userID, &model.Post{UserId: p.BotId, ChannelId: card.ChannelID, Message: message})
	}

	switch callbackID {
	case actionClaim:
		qty, ok := parseQty(text(fieldQty), 1)
		if !ok {
			return badQty, nil
		}
		claim, err := p.claimSlot(userID, card.RefID, claimInput{
			SlotID: text(fieldSlot), Qty: qty, Note: text(fieldNote), OnBehalf: text(fieldFor), IfShort: text(fieldIfShort),
		}, now)
		var short *shortError
		if errors.As(err, &short) {
			return map[string]string{fieldIfShort: short.Error() + " Choose here, then submit again."}, nil
		}
		if err != nil {
			return refused(err)
		}
		if claim.Waitlisted {
			tell("That slot is full, so you're on the waitlist. I'll message you if a spot opens.")
		}
		return nil, nil

	case actionMine:
		if text(fieldDo) == doDrop {
			return refused(p.dropClaim(userID, card.RefID, text(fieldClaim), now))
		}
		qty, ok := parseQty(text(fieldQty), 0)
		if !ok {
			return badQty, nil
		}
		return refused(p.changeClaim(userID, card.RefID, text(fieldClaim),
			claimInput{Qty: qty, Note: text(fieldNote), OnBehalf: text(fieldFor)}, now))

	case actionSwap:
		if err := p.requestSwap(userID, card.RefID, text(fieldClaim), text(fieldTheirs)); err != nil {
			return refused(err)
		}
		tell("I've asked them. You'll get a message with their answer.")
		return nil, nil
	}
	return nil, fmt.Errorf("unknown sheet form %q", callbackID)
}

type sheetOrganizerCard struct{ p *Plugin }

func (c *sheetOrganizerCard) sheet(userID, sheetID string) (*Sheet, error) {
	sheet, err := c.p.loadSheet(sheetID)
	if err != nil {
		return nil, err
	}
	if sheet.CreatedBy != userID {
		return nil, ruleError("Only the person who made the sheet can do that.")
	}
	return sheet, nil
}

func (c *sheetOrganizerCard) HandleAction(userID string, card *Card, action, triggerID string) (string, error) {
	sheet, err := c.sheet(userID, card.RefID)
	if err != nil {
		return refusedReply(err)
	}
	if sheet.Cancelled {
		return "This event has been cancelled.", nil
	}
	switch action {
	case actionNext:
		next, err := c.p.nextSheet(userID, sheet)
		if err != nil {
			return refusedReply(err)
		}
		return "Posted the sheet for " + next.EventStart.Format("Mon, Jan 2") + ".", nil
	case actionMessage:
		return "", c.p.openDialog(userID, triggerID, card, model.Dialog{
			CallbackId: actionMessage, Title: "Message everyone", SubmitLabel: "Send",
			Elements: []model.DialogElement{{
				Name: fieldMessage, DisplayName: "Message", Type: "textarea", MaxLength: 2000,
				HelpText: "Sent to everyone signed up or waitlisted, from the calendar bot.",
			}},
		})
	case actionExport:
		return "", c.p.exportSheet(userID, sheet)
	}
	return "", fmt.Errorf("unknown organizer action %q", action)
}

func (c *sheetOrganizerCard) HandleDialog(userID string, card *Card, callbackID string, submission map[string]interface{}) (map[string]string, error) {
	sheet, err := c.sheet(userID, card.RefID)
	if err != nil {
		return refused(err)
	}
	if callbackID != actionMessage {
		return nil, fmt.Errorf("unknown organizer form %q", callbackID)
	}
	message := strings.TrimSpace(dialogText(submission, fieldMessage))
	if message == "" {
		return map[string]string{fieldMessage: "Write a message."}, nil
	}
	c.p.messageEveryone(sheet, message)
	return nil, nil
}

type swapCard struct{ p *Plugin }

func (c *swapCard) HandleAction(userID string, card *Card, action, _ string) (string, error) {
	if action != actionAccept && action != actionDecline {
		return "", fmt.Errorf("unknown swap action %q", action)
	}
	sheet, swap, outcome, err := c.p.answerSwap(userID, card.RefID, action == actionAccept, time.Now())
	if err != nil {
		return refusedReply(err)
	}
	return "", c.p.UpdateCard(card, c.p.swapContent(sheet, swap, outcome))
}

func (c *swapCard) HandleDialog(string, *Card, string, map[string]interface{}) (map[string]string, error) {
	return nil, errors.New("the swap card has no dialog")
}
