package main

// Reminders, "Message everyone" and the CSV export.

import (
	"bytes"
	"encoding/csv"
	"strconv"
	"strings"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
)

// sendSignupReminders tells people what they're bringing, a while before the event.
func (p *Plugin) sendSignupReminders(now time.Time) {
	defer p.recoverPanic("sign-up reminders", nil)

	ids, err := p.signupDB().SheetsToRemind()
	if err != nil {
		p.API.LogError("can't look for sign-up reminders", "error", err.Error())
		return
	}
	for _, id := range ids {
		if err := p.remindSheet(id, now); err != nil {
			p.API.LogError("can't send sign-up reminders", "sheet", id, "error", err.Error())
		}
	}
}

func (p *Plugin) remindSheet(sheetID string, now time.Time) error {
	sheet, err := p.loadSheet(sheetID)
	if err != nil {
		return err
	}
	if sheet.Cancelled || !now.Before(sheet.EventStart) {
		return nil
	}
	loc := p.userLocation(sheet.CreatedBy)
	users := []string{}
	bringing := map[string][]string{}
	for _, slot := range sheet.Slots {
		for _, claim := range slot.Claims {
			if claim.Waitlisted || claim.Reminded || now.Before(sheet.reminderDue(claim, loc)) {
				continue
			}
			// Marked first, so a failure can't send the same reminder over and over.
			mine, err := p.signupDB().MarkReminded(claim.ID)
			if err != nil {
				return err
			}
			if !mine {
				continue
			}
			line := "- " + describeClaim(sheet, claim)
			if claim.OnBehalf != "" {
				line += " — for " + safeText(claim.OnBehalf)
			}
			if bringing[claim.UserID] == nil {
				users = append(users, claim.UserID)
			}
			bringing[claim.UserID] = append(bringing[claim.UserID], line)
		}
	}
	for _, userID := range users {
		p.sendDM(userID, "Reminder: **"+safeText(sheet.EventTitle)+"** — "+p.sheetWhen(sheet)+
			"\n\nYou signed up for:\n"+strings.Join(bringing[userID], "\n"))
	}
	return nil
}

// messageEveryone sends the organizer's words to each person on the sheet, once.
func (p *Plugin) messageEveryone(sheet *Sheet, message string) {
	// Defused so a message can't ping a whole channel from the bot.
	quoted := "> " + strings.ReplaceAll(strings.ReplaceAll(message, "@", "@\u200b"), "\n", "\n> ")
	text := safeText(p.displayName(sheet.CreatedBy)) + " about **" + safeText(sheet.EventTitle) + "**:\n" + quoted
	seen := map[string]bool{}
	for _, slot := range sheet.Slots {
		for _, claim := range slot.Claims {
			if !seen[claim.UserID] {
				seen[claim.UserID] = true
				p.sendDM(claim.UserID, text)
			}
		}
	}
}

// cell stops a spreadsheet from running typed text as a formula.
func cell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

func (p *Plugin) sheetCSV(sheet *Sheet) ([]byte, error) {
	var out bytes.Buffer
	w := csv.NewWriter(&out)
	rows := [][]string{{"Category", "Slot", "Needed", "Name", "For", "Quantity", "Note", "Status"}}
	for _, slot := range sheet.Slots {
		needed := strconv.Itoa(slot.Needed)
		if len(slot.Claims) == 0 {
			rows = append(rows, []string{cell(slot.Category), cell(slot.Label), needed, "", "", "", "", "open"})
		}
		for _, claim := range slot.Claims {
			status := "signed up"
			if claim.Waitlisted {
				status = "waitlist"
			}
			rows = append(rows, []string{
				cell(slot.Category), cell(slot.Label), needed, cell(p.displayName(claim.UserID)),
				cell(claim.OnBehalf), strconv.Itoa(claim.Qty), cell(claim.Note), status,
			})
		}
	}
	if err := w.WriteAll(rows); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// exportSheet posts the CSV in the organizer's direct message with the bot.
func (p *Plugin) exportSheet(userID string, sheet *Sheet) error {
	data, err := p.sheetCSV(sheet)
	if err != nil {
		return err
	}
	dm, appErr := p.API.GetDirectChannel(userID, p.BotId)
	if appErr != nil {
		return appErr
	}
	file, appErr := p.API.UploadFile(data, dm.Id, "sign-up-sheet.csv")
	if appErr != nil {
		return appErr
	}
	if _, appErr := p.API.CreatePost(&model.Post{
		UserId: p.BotId, ChannelId: dm.Id, FileIds: []string{file.Id},
		Message: "Sign-ups for **" + safeText(sheet.EventTitle) + "**",
	}); appErr != nil {
		return appErr
	}
	return nil
}
