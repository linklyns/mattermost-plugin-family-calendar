package main

import (
	"strings"
	"time"
)

var zoneNames = map[string]string{
	"America/New_York":    "Eastern Time",
	"America/Detroit":     "Eastern Time",
	"America/Chicago":     "Central Time",
	"America/Denver":      "Mountain Time",
	"America/Boise":       "Mountain Time",
	"America/Phoenix":     "Arizona Time",
	"America/Los_Angeles": "Pacific Time",
	"America/Anchorage":   "Alaska Time",
	"Pacific/Honolulu":    "Hawaii Time",
	"America/Halifax":     "Atlantic Time",
	"UTC":                 "UTC",
}

// timesIn tells readers in other places which clock a card's times are on.
func timesIn(loc *time.Location) string {
	if name, ok := zoneNames[loc.String()]; ok {
		return "Times in " + name
	}
	parts := strings.Split(loc.String(), "/")
	return "Times in " + strings.ReplaceAll(parts[len(parts)-1], "_", " ") + " time"
}
