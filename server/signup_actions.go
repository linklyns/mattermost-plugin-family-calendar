package main

// What people can do with a sheet. Each action checks permission, applies the rules,
// saves, redraws the cards and tells whoever is affected.

import (
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
)

const maxNoteRunes = 200

type claimInput struct {
	SlotID   string
	Qty      int
	Note     string
	OnBehalf string
}

func trimmed(s string) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) > maxNoteRunes {
		r = r[:maxNoteRunes]
	}
	return string(r)
}

// sendDM messages someone from the bot. A failure is logged and not passed on: by the
// time anyone is told, the change has been made.
func (p *Plugin) sendDM(userID, message string) {
	dm, appErr := p.API.GetDirectChannel(userID, p.BotId)
	if appErr == nil {
		_, appErr = p.API.CreatePost(&model.Post{UserId: p.BotId, ChannelId: dm.Id, Message: message})
	}
	if appErr != nil {
		p.API.LogError("can't send a direct message", "error", appErr.Error())
	}
}

// createSheet adds a sheet to an event and posts its card. Only the event's owner can.
func (p *Plugin) createSheet(userID, channelID, eventID, templateID, extra string) (*Sheet, error) {
	if !p.canStartPoll(userID, channelID) {
		return nil, ruleError("You can't post a sign-up sheet in that channel.")
	}
	event, err := p.signupDB().Event(eventID)
	if errors.Is(err, EventNotFound) || (err == nil && event.Owner != userID) {
		return nil, ruleError("Only the person who made the event can add a sign-up sheet.")
	}
	if err != nil {
		return nil, err
	}
	slots, err := buildSlots(templateID, extra)
	if err != nil {
		return nil, ruleError(err.Error())
	}

	p.cardLock.Lock()
	defer p.cardLock.Unlock()
	existing, err := p.signupDB().SheetForEvent(eventID)
	if err != nil {
		return nil, err
	}
	if existing != "" {
		return nil, ruleError("That event already has a sign-up sheet.")
	}
	sheet := &Sheet{
		ID: model.NewId(), EventID: eventID, ChannelID: channelID, CreatedBy: userID,
		ReminderHours: defaultReminderHours, CreatedAt: time.Now().UnixMilli(),
		Slots: slots, EventTitle: event.Title, EventStart: event.Start,
	}
	for _, slot := range slots {
		slot.ID = model.NewId()
	}
	if err := p.signupDB().CreateSheet(sheet); err != nil {
		return nil, err
	}
	if _, err := p.CreateCard(channelID, sheetCardKind, sheet.ID, p.sheetContent(sheet)); err != nil {
		return nil, err
	}
	if err := p.postPrivateCard(userID, sheetOrgCardKind, sheet.ID, p.sheetOrganizerContent(sheet)); err != nil {
		p.API.LogError("can't post the organizer card", "error", err.Error())
	}
	return sheet, nil
}

// sheetFor loads a sheet for someone who wants to sign up on it.
func (p *Plugin) sheetFor(userID, sheetID string) (*Sheet, error) {
	sheet, err := p.signupDB().Get(sheetID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ruleError("That sign-up sheet is gone.")
	}
	if err != nil {
		return nil, err
	}
	if !p.canStartPoll(userID, sheet.ChannelID) {
		return nil, ruleError("You can't sign up on this sheet.")
	}
	return sheet, nil
}

func (p *Plugin) redrawSheet(sheet *Sheet) {
	p.redrawCard(sheetCardKind, sheet.ID, p.sheetContent(sheet))
	p.redrawCard(sheetOrgCardKind, sheet.ID, p.sheetOrganizerContent(sheet))
}

// claimSlot signs someone up and says whether they landed on the waitlist.
func (p *Plugin) claimSlot(userID, sheetID string, input claimInput, now time.Time) (*Claim, error) {
	p.cardLock.Lock()
	defer p.cardLock.Unlock()

	sheet, err := p.sheetFor(userID, sheetID)
	if err != nil {
		return nil, err
	}
	claim := &Claim{
		ID: model.NewId(), SlotID: input.SlotID, UserID: userID, Qty: input.Qty,
		Note: trimmed(input.Note), OnBehalf: trimmed(input.OnBehalf),
		Reminded: sheet.tooLateToRemind(now), Created: now.UnixMilli(),
	}
	if err := sheet.addClaim(claim); err != nil {
		return nil, err
	}
	if err := p.signupDB().InsertClaim(claim); err != nil {
		return nil, err
	}
	p.redrawSheet(sheet)
	return claim, nil
}

// savePromoted stores claims that came off the waitlist and tells their owners.
func (p *Plugin) savePromoted(sheet *Sheet, promoted []*Claim, now time.Time) error {
	for _, claim := range promoted {
		// The message below says what they're bringing, so no reminder on top of it.
		claim.Reminded = sheet.tooLateToRemind(now)
		if err := p.signupDB().UpdateClaim(claim); err != nil {
			return err
		}
		p.sendDM(claim.UserID, ":tada: A spot opened up. You're off the waitlist for **"+
			safeText(sheet.EventTitle)+"**: "+describeClaim(sheet, claim)+".")
	}
	return nil
}

func (p *Plugin) dropClaim(userID, sheetID, claimID string, now time.Time) error {
	p.cardLock.Lock()
	defer p.cardLock.Unlock()

	sheet, err := p.sheetFor(userID, sheetID)
	if err != nil {
		return err
	}
	promoted, err := sheet.dropClaim(userID, claimID)
	if err != nil {
		return err
	}
	if err := p.signupDB().DeleteClaim(claimID); err != nil {
		return err
	}
	if err := p.savePromoted(sheet, promoted, now); err != nil {
		return err
	}
	p.redrawSheet(sheet)
	return nil
}

// changeClaim edits a claim. A zero quantity or empty text keeps what is there, and "-"
// clears a text.
func (p *Plugin) changeClaim(userID, sheetID, claimID string, input claimInput, now time.Time) error {
	p.cardLock.Lock()
	defer p.cardLock.Unlock()

	sheet, err := p.sheetFor(userID, sheetID)
	if err != nil {
		return err
	}
	_, claim, err := sheet.ownClaim(userID, claimID)
	if err != nil {
		return err
	}
	qty := input.Qty
	if qty == 0 {
		qty = claim.Qty
	}
	keep := func(typed, current string) string {
		switch typed = trimmed(typed); typed {
		case "":
			return current
		case "-":
			return ""
		}
		return typed
	}
	promoted, err := sheet.changeClaim(userID, claimID, qty, keep(input.Note, claim.Note), keep(input.OnBehalf, claim.OnBehalf))
	if err != nil {
		return err
	}
	if err := p.signupDB().UpdateClaim(claim); err != nil {
		return err
	}
	if err := p.savePromoted(sheet, promoted, now); err != nil {
		return err
	}
	p.redrawSheet(sheet)
	return nil
}

// requestSwap asks the other person, in their direct message with the bot.
func (p *Plugin) requestSwap(userID, sheetID, mineID, theirsID string) error {
	sheet, err := p.sheetFor(userID, sheetID)
	if err != nil {
		return err
	}
	mine, theirs, err := sheet.checkSwap(userID, mineID, theirsID)
	if err != nil {
		return err
	}
	swap := &Swap{
		ID: model.NewId(), SheetID: sheet.ID, FromClaim: mine.ID, ToClaim: theirs.ID,
		FromUser: userID, ToUser: theirs.UserID, FromQty: mine.Qty, ToQty: theirs.Qty, Status: swapPending,
	}
	if err := p.signupDB().CreateSwap(swap); err != nil {
		return err
	}
	return p.postPrivateCard(swap.ToUser, swapCardKind, swap.ID, p.swapContent(sheet, swap, ""))
}

// answerSwap is the other person's yes or no. It returns the line to leave on their card.
func (p *Plugin) answerSwap(userID, swapID string, accept bool, now time.Time) (*Sheet, *Swap, string, error) {
	p.cardLock.Lock()
	defer p.cardLock.Unlock()

	swap, err := p.signupDB().GetSwap(swapID)
	if err != nil {
		return nil, nil, "", err
	}
	if swap.ToUser != userID {
		return nil, nil, "", ruleError("This swap isn't yours to answer.")
	}
	if swap.Status != swapPending {
		return nil, nil, "", ruleError("This swap has already been answered.")
	}
	sheet, err := p.sheetFor(userID, swap.SheetID)
	if err != nil {
		return nil, nil, "", err
	}
	title := safeText(sheet.EventTitle)
	them := p.displayName(userID)

	var mine, theirs *Claim
	status, outcome := swapDeclined, "You declined."
	if accept {
		status, outcome = swapAccepted, "Swapped."
		if mine, theirs, err = sheet.applySwap(swap); err != nil {
			status, outcome, accept = swapDeclined, err.Error(), false
		}
	}
	pending, err := p.signupDB().ResolveSwap(swap.ID, status)
	if err != nil {
		return nil, nil, "", err
	}
	if !pending {
		return nil, nil, "", ruleError("This swap has already been answered.")
	}
	if !accept {
		p.sendDM(swap.FromUser, them+" didn't swap with you for **"+title+"**. Nothing changed.")
		return sheet, swap, outcome, nil
	}
	for _, claim := range []*Claim{mine, theirs} {
		claim.Reminded = sheet.tooLateToRemind(now)
		if err := p.signupDB().UpdateClaim(claim); err != nil {
			return nil, nil, "", err
		}
	}
	// theirs now belongs to the person who asked.
	p.sendDM(swap.FromUser, them+" accepted your swap for **"+title+"**. You now have "+describeClaim(sheet, theirs)+".")
	p.redrawSheet(sheet)
	return sheet, swap, outcome + " You now have " + describeClaim(sheet, mine) + ".", nil
}
