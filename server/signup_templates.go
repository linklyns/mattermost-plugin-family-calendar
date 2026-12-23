package main

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

const (
	templateNone = "none"
	maxSlots     = 30
	otherSlots   = "Other"
)

type sheetTemplate struct {
	ID    string
	Name  string
	Slots string // in the same form people type them
}

var sheetTemplates = []sheetTemplate{
	{"thanksgiving", "Thanksgiving", `Mains: Turkey
Mains: Ham
Sides: Mashed potatoes
Sides: Stuffing
Sides: Cranberry sauce
Sides: Vegetables x2
Desserts: Pie x3
Drinks: Drinks x2
Paper goods: Plates, cups and napkins
Jobs: Set the table x2
Jobs: Clean up x3`},
	{"sunday", "Sunday dinner", `Mains: Main dish
Sides: Side dish x2
Sides: Salad
Desserts: Dessert
Drinks: Drinks
Jobs: Dishes x2`},
	{"birthday", "Birthday party", `Desserts: Cake
Desserts: Ice cream
Mains: Food x2
Drinks: Drinks x2
Paper goods: Plates, cups and napkins
Jobs: Decorations
Jobs: Games`},
	{"camp", "Camp trip", `Mains: Dinner x2
Mains: Breakfast x2
Sides: Snacks x3
Drinks: Water jugs x3
Jobs: Tents x3
Jobs: Camp stove
Jobs: Firewood x2
Jobs: First aid kit
Paper goods: Paper towels and trash bags`},
}

var slotQty = regexp.MustCompile(`(?i)\s*[x×]\s*(\d+)\s*$`)

// parseSlots reads lines like "Sides: Salad x2". The category and quantity are optional.
func parseSlots(text string) ([]*Slot, error) {
	slots := []*Slot{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		slot := &Slot{Category: otherSlots, Needed: 1}
		if category, rest, found := strings.Cut(line, ":"); found {
			slot.Category, line = strings.TrimSpace(category), strings.TrimSpace(rest)
		}
		if m := slotQty.FindStringSubmatchIndex(line); m != nil {
			qty, err := strconv.Atoi(line[m[2]:m[3]])
			if err != nil || qty < 1 || qty > maxClaimQty {
				return nil, fmt.Errorf("%q needs a quantity from 1 to 99", line)
			}
			slot.Needed, line = qty, strings.TrimSpace(line[:m[0]])
		}
		slot.Label = line
		if slot.Category == "" {
			slot.Category = otherSlots
		}
		if slot.Label == "" || len([]rune(slot.Label)) > 100 || len([]rune(slot.Category)) > 40 {
			return nil, fmt.Errorf("a slot needs a short name, like \"Sides: Salad x2\"")
		}
		slots = append(slots, slot)
	}
	return slots, nil
}

// buildSlots joins a template's slots with any the person added.
func buildSlots(templateID, extra string) ([]*Slot, error) {
	text := extra
	for _, t := range sheetTemplates {
		if t.ID == templateID {
			text = t.Slots + "\n" + extra
		}
	}
	slots, err := parseSlots(text)
	if err != nil {
		return nil, err
	}
	if len(slots) == 0 {
		return nil, fmt.Errorf("pick a template or list at least one slot")
	}
	if len(slots) > maxSlots {
		return nil, fmt.Errorf("a sheet can have at most %d slots", maxSlots)
	}
	for i, slot := range slots {
		slot.Sort = i
	}
	return slots, nil
}
