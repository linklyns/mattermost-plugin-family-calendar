package main

import (
	"database/sql"

	sq "github.com/Masterminds/squirrel"
)

type Household struct {
	ID      string
	Name    string
	Members []string
}

// EventCard is a posted card asking who is coming to one occurrence of an event.
type EventCard struct {
	ID         string `db:"id"`
	EventID    string `db:"event_id"`
	Occurrence string `db:"occurrence_date"`
	ChannelID  string `db:"channel_id"`
	CreatedBy  string `db:"created_by"`
	Title      string `db:"title"` // for when the event is gone
}

// rsvpStore keeps households, answers and event cards. Tests use one in memory.
type rsvpStore interface {
	// HouseholdOf returns nil for someone who isn't in one.
	HouseholdOf(userID string) (*Household, error)
	// Households lists all of them.
	Households() ([]*Household, error)
	// SaveHousehold replaces the name and members. One with no members is deleted,
	// along with its answers.
	SaveHousehold(h *Household) error
	RSVPs(eventID, occurrence string) ([]RSVP, error)
	SaveRSVP(eventID, occurrence string, r RSVP) error
	// LastRSVP is the party's most recent answer to anything, or nil.
	LastRSVP(party string) (*RSVP, error)
	// SetMemberStatus records an attendee's answer. It only adds an attendee for
	// someone who may come.
	SetMemberStatus(eventID, userID, status string) error
	// MoveOccurrence takes an event's cards and answers from one date to another.
	MoveOccurrence(eventID, from, to string) error
	CreateEventCard(card *EventCard) error
	EventCard(id string) (*EventCard, error)
	EventCards(eventID string) ([]*EventCard, error)
}

func (p *Plugin) rsvpDB() rsvpStore {
	if p.rsvps != nil {
		return p.rsvps
	}
	return &sqlRSVPStore{sqlSignupStore{p}}
}

// sqlRSVPStore borrows the query helpers of the sign-up store.
type sqlRSVPStore struct{ sqlSignupStore }

func (s *sqlRSVPStore) Households() ([]*Household, error) {
	rows := []struct {
		ID     string `db:"id"`
		Name   string `db:"name"`
		UserID string `db:"user_id"`
	}{}
	if err := s.list(&rows, s.builder().Select("h.id", "h.name", "m.user_id").From("family_households h").
		Join("family_household_members m ON m.household_id = h.id").OrderBy("h.name", "h.id", "m.user_id")); err != nil {
		return nil, err
	}
	all := []*Household{}
	for _, r := range rows {
		if len(all) == 0 || all[len(all)-1].ID != r.ID {
			all = append(all, &Household{ID: r.ID, Name: r.Name})
		}
		all[len(all)-1].Members = append(all[len(all)-1].Members, r.UserID)
	}
	return all, nil
}

func (s *sqlRSVPStore) HouseholdOf(userID string) (*Household, error) {
	all, err := s.Households()
	if err != nil {
		return nil, err
	}
	return householdWith(all, userID), nil
}

func (s *sqlRSVPStore) SaveHousehold(h *Household) error {
	if _, err := s.exec(s.builder().Delete("family_household_members").Where(sq.Eq{"household_id": h.ID})); err != nil {
		return err
	}
	if _, err := s.exec(s.builder().Delete("family_households").Where(sq.Eq{"id": h.ID})); err != nil {
		return err
	}
	if len(h.Members) == 0 {
		_, err := s.exec(s.builder().Delete("family_rsvps").Where(sq.Eq{"party": householdParty + h.ID}))
		return err
	}
	if _, err := s.exec(s.builder().Insert("family_households").Columns("id", "name").Values(h.ID, h.Name)); err != nil {
		return err
	}
	insert := s.builder().Insert("family_household_members").Columns("household_id", "user_id")
	for _, userID := range h.Members {
		insert = insert.Values(h.ID, userID)
	}
	_, err := s.exec(insert)
	return err
}

func (s *sqlRSVPStore) rsvpQuery() sq.SelectBuilder {
	return s.builder().Select("party", "user_id", "status", "adults", "kids", "updated_at").From("family_rsvps")
}

func (s *sqlRSVPStore) RSVPs(eventID, occurrence string) ([]RSVP, error) {
	rsvps := []RSVP{}
	err := s.list(&rsvps, s.rsvpQuery().Where(sq.Eq{"event_id": eventID, "occurrence_date": occurrence}))
	return rsvps, err
}

func (s *sqlRSVPStore) SaveRSVP(eventID, occurrence string, r RSVP) error {
	if _, err := s.exec(s.builder().Delete("family_rsvps").
		Where(sq.Eq{"event_id": eventID, "occurrence_date": occurrence, "party": r.Party})); err != nil {
		return err
	}
	_, err := s.exec(s.builder().Insert("family_rsvps").
		Columns("event_id", "occurrence_date", "party", "user_id", "status", "adults", "kids", "updated_at").
		Values(eventID, occurrence, r.Party, r.UserID, r.Status, r.Adults, r.Kids, r.Updated))
	return err
}

func (s *sqlRSVPStore) LastRSVP(party string) (*RSVP, error) {
	rsvps := []RSVP{}
	err := s.list(&rsvps, s.rsvpQuery().Where(sq.Eq{"party": party}).OrderBy("updated_at DESC").Limit(1))
	if err != nil || len(rsvps) == 0 {
		return nil, err
	}
	return &rsvps[0], nil
}

func (s *sqlRSVPStore) SetMemberStatus(eventID, userID, status string) error {
	updated, err := s.exec(s.builder().Update("calendar_members").Set("status", status).
		Where(sq.Eq{"event": eventID, "member": userID}))
	if err != nil || updated || status == rsvpNo {
		return err
	}
	_, err = s.exec(s.builder().Insert("calendar_members").Columns("event", "member", "status").
		Values(eventID, userID, status))
	return err
}

func (s *sqlRSVPStore) MoveOccurrence(eventID, from, to string) error {
	for _, table := range []string{"family_rsvps", "family_event_cards"} {
		if _, err := s.exec(s.builder().Update(table).Set("occurrence_date", to).
			Where(sq.Eq{"event_id": eventID, "occurrence_date": from})); err != nil {
			return err
		}
	}
	return nil
}

func (s *sqlRSVPStore) CreateEventCard(c *EventCard) error {
	_, err := s.exec(s.builder().Insert("family_event_cards").
		Columns("id", "event_id", "occurrence_date", "channel_id", "created_by", "title").
		Values(c.ID, c.EventID, c.Occurrence, c.ChannelID, c.CreatedBy, c.Title))
	return err
}

func (s *sqlRSVPStore) eventCards(where sq.Eq) ([]*EventCard, error) {
	cards := []*EventCard{}
	err := s.list(&cards, s.builder().Select("id", "event_id", "occurrence_date", "channel_id", "created_by", "title").
		From("family_event_cards").Where(where))
	return cards, err
}

func (s *sqlRSVPStore) EventCard(id string) (*EventCard, error) {
	cards, err := s.eventCards(sq.Eq{"id": id})
	if err == nil && len(cards) == 0 {
		err = sql.ErrNoRows
	}
	if err != nil {
		return nil, err
	}
	return cards[0], nil
}

func (s *sqlRSVPStore) EventCards(eventID string) ([]*EventCard, error) {
	return s.eventCards(sq.Eq{"event_id": eventID})
}
