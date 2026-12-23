package main

import (
	"encoding/json"

	sq "github.com/Masterminds/squirrel"
	"github.com/mattermost/mattermost/server/public/model"
)

// pollStore keeps polls. Tests replace the database one with one in memory.
type pollStore interface {
	Create(poll *Poll) error
	// Get returns the poll with its options and votes, or sql.ErrNoRows.
	Get(id string) (*Poll, error)
	SetVote(optionID, userID, answer string) error
	// Transition changes the status only if it is still from, and says whether it did.
	Transition(id, from, to string) (bool, error)
	SetLocked(id, optionID, eventID string) error
	// Close ends voting at the given time and records that the cards show it.
	Close(id string, at int64) error
	// DueClosures lists open polls past their deadline whose cards don't say so yet.
	DueClosures(now int64) ([]string, error)
	// MarkClosedShown says whether this call was the one that marked it.
	MarkClosedShown(id string) (bool, error)
	// ByEvent lists the polls that were locked into an event.
	ByEvent(eventID string) ([]string, error)
	// OpenByCreator lists someone's unlocked polls in a channel.
	OpenByCreator(userID, channelID string) ([]string, error)
	// DueReminders lists open, unreminded polls whose deadline is in (now, until].
	DueReminders(now, until int64) ([]string, error)
	// MarkReminded says whether this call was the one that marked it.
	MarkReminded(id string) (bool, error)
}

func (p *Plugin) pollDB() pollStore {
	if p.polls != nil {
		return p.polls
	}
	return &sqlPollStore{p}
}

type sqlPollStore struct{ p *Plugin }

func (s *sqlPollStore) builder() sq.StatementBuilderType {
	return sq.StatementBuilder.PlaceholderFormat(s.p.GetDBPlaceholderFormat())
}

func (s *sqlPollStore) Create(poll *Poll) error {
	must, err := json.Marshal(poll.MustAttend)
	if err != nil {
		return err
	}
	tx, err := s.p.DB.Beginx()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }() // does nothing after Commit

	query, args, err := s.builder().Insert("family_polls").
		Columns("id", "channel_id", "creator_id", "title", "description", "timezone", "deadline",
			"must_attend", "status", "locked_option", "reminded", "created_at").
		Values(poll.ID, poll.ChannelID, poll.CreatorID, poll.Title, poll.Description, poll.Timezone, poll.Deadline,
			string(must), poll.Status, poll.LockedOption, poll.Reminded, poll.CreatedAt).
		ToSql()
	if err != nil {
		return err
	}
	if _, err = tx.Exec(query, args...); err != nil {
		return err
	}

	insert := s.builder().Insert("family_poll_options").
		Columns("id", "poll_id", "start_at", "end_at", "all_day_date", "sort")
	for _, o := range poll.Options {
		insert = insert.Values(o.ID, poll.ID, o.Start, o.End, o.Date, o.Sort)
	}
	if query, args, err = insert.ToSql(); err != nil {
		return err
	}
	if _, err = tx.Exec(query, args...); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *sqlPollStore) Get(id string) (*Poll, error) {
	query, args, err := s.builder().Select("id", "channel_id", "creator_id", "title", "description", "timezone",
		"deadline", "must_attend", "status", "locked_option", "reminded", "created_at", "closed_shown", "event_id").
		From("family_polls").Where(sq.Eq{"id": id}).ToSql()
	if err != nil {
		return nil, err
	}
	var row struct {
		ID           string `db:"id"`
		ChannelID    string `db:"channel_id"`
		CreatorID    string `db:"creator_id"`
		Title        string `db:"title"`
		Description  string `db:"description"`
		Timezone     string `db:"timezone"`
		Deadline     int64  `db:"deadline"`
		MustAttend   string `db:"must_attend"`
		Status       string `db:"status"`
		LockedOption string `db:"locked_option"`
		Reminded     bool   `db:"reminded"`
		CreatedAt    int64  `db:"created_at"`
		ClosedShown  bool   `db:"closed_shown"`
		EventID      string `db:"event_id"`
	}
	if err = s.p.DB.Get(&row, query, args...); err != nil {
		return nil, err
	}
	poll := &Poll{
		ID: row.ID, ChannelID: row.ChannelID, CreatorID: row.CreatorID, Title: row.Title,
		Description: row.Description, Timezone: row.Timezone, Deadline: row.Deadline, Status: row.Status,
		LockedOption: row.LockedOption, Reminded: row.Reminded, CreatedAt: row.CreatedAt,
		ClosedShown: row.ClosedShown, EventID: row.EventID,
	}
	if err = json.Unmarshal([]byte(row.MustAttend), &poll.MustAttend); err != nil {
		return nil, err
	}

	query, args, err = s.builder().Select("id", "start_at", "end_at", "all_day_date", "sort").
		From("family_poll_options").Where(sq.Eq{"poll_id": id}).OrderBy("sort").ToSql()
	if err != nil {
		return nil, err
	}
	var options []struct {
		ID    string `db:"id"`
		Start int64  `db:"start_at"`
		End   int64  `db:"end_at"`
		Date  string `db:"all_day_date"`
		Sort  int    `db:"sort"`
	}
	if err = s.p.DB.Select(&options, query, args...); err != nil {
		return nil, err
	}
	ids := []string{}
	for _, o := range options {
		ids = append(ids, o.ID)
		poll.Options = append(poll.Options, &PollOption{
			ID: o.ID, Start: o.Start, End: o.End, Date: o.Date, Sort: o.Sort, Votes: map[string]string{},
		})
	}

	query, args, err = s.builder().Select("option_id", "user_id", "answer").
		From("family_poll_votes").Where(sq.Eq{"option_id": ids}).ToSql()
	if err != nil {
		return nil, err
	}
	var votes []struct {
		OptionID string `db:"option_id"`
		UserID   string `db:"user_id"`
		Answer   string `db:"answer"`
	}
	if err = s.p.DB.Select(&votes, query, args...); err != nil {
		return nil, err
	}
	for _, v := range votes {
		if o := poll.option(v.OptionID); o != nil {
			o.Votes[v.UserID] = v.Answer
		}
	}
	return poll, nil
}

// SetVote replaces whatever the user answered before for this option.
func (s *sqlPollStore) SetVote(optionID, userID, answer string) error {
	tx, err := s.p.DB.Beginx()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	query, args, err := s.builder().Delete("family_poll_votes").
		Where(sq.And{sq.Eq{"option_id": optionID}, sq.Eq{"user_id": userID}}).ToSql()
	if err != nil {
		return err
	}
	if _, err = tx.Exec(query, args...); err != nil {
		return err
	}
	query, args, err = s.builder().Insert("family_poll_votes").
		Columns("option_id", "user_id", "answer", "updated_at").
		Values(optionID, userID, answer, model.GetMillis()).ToSql()
	if err != nil {
		return err
	}
	if _, err = tx.Exec(query, args...); err != nil {
		return err
	}
	return tx.Commit()
}

// exec runs a statement and says whether it changed a row.
func (s *sqlPollStore) exec(statement sq.Sqlizer) (bool, error) {
	query, args, err := statement.ToSql()
	if err != nil {
		return false, err
	}
	result, err := s.p.DB.Exec(query, args...)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n > 0, err
}

func (s *sqlPollStore) Transition(id, from, to string) (bool, error) {
	return s.exec(s.builder().Update("family_polls").Set("status", to).
		Where(sq.And{sq.Eq{"id": id}, sq.Eq{"status": from}}))
}

func (s *sqlPollStore) SetLocked(id, optionID, eventID string) error {
	_, err := s.exec(s.builder().Update("family_polls").
		Set("status", pollLocked).Set("locked_option", optionID).Set("event_id", eventID).Where(sq.Eq{"id": id}))
	return err
}

func (s *sqlPollStore) Close(id string, at int64) error {
	_, err := s.exec(s.builder().Update("family_polls").
		Set("deadline", at).Set("closed_shown", true).Where(sq.Eq{"id": id}))
	return err
}

func (s *sqlPollStore) DueClosures(now int64) ([]string, error) {
	query, args, err := s.builder().Select("id").From("family_polls").
		Where(sq.And{
			sq.Eq{"status": pollOpen}, sq.Eq{"closed_shown": false},
			sq.Gt{"deadline": 0}, sq.LtOrEq{"deadline": now},
		}).ToSql()
	if err != nil {
		return nil, err
	}
	ids := []string{}
	err = s.p.DB.Select(&ids, query, args...)
	return ids, err
}

func (s *sqlPollStore) MarkClosedShown(id string) (bool, error) {
	return s.exec(s.builder().Update("family_polls").Set("closed_shown", true).
		Where(sq.And{sq.Eq{"id": id}, sq.Eq{"closed_shown": false}}))
}

func (s *sqlPollStore) OpenByCreator(userID, channelID string) ([]string, error) {
	query, args, err := s.builder().Select("id").From("family_polls").
		Where(sq.And{sq.Eq{"creator_id": userID}, sq.Eq{"channel_id": channelID}, sq.Eq{"status": pollOpen}}).
		OrderBy("created_at").ToSql()
	if err != nil {
		return nil, err
	}
	ids := []string{}
	err = s.p.DB.Select(&ids, query, args...)
	return ids, err
}

func (s *sqlPollStore) DueReminders(now, until int64) ([]string, error) {
	query, args, err := s.builder().Select("id").From("family_polls").
		Where(sq.And{
			sq.Eq{"status": pollOpen}, sq.Eq{"reminded": false},
			sq.Gt{"deadline": now}, sq.LtOrEq{"deadline": until},
		}).ToSql()
	if err != nil {
		return nil, err
	}
	ids := []string{}
	err = s.p.DB.Select(&ids, query, args...)
	return ids, err
}

func (s *sqlPollStore) MarkReminded(id string) (bool, error) {
	return s.exec(s.builder().Update("family_polls").Set("reminded", true).
		Where(sq.And{sq.Eq{"id": id}, sq.Eq{"reminded": false}}))
}

func (s *sqlPollStore) ByEvent(eventID string) ([]string, error) {
	query, args, err := s.builder().Select("id").From("family_polls").Where(sq.Eq{"event_id": eventID}).ToSql()
	if err != nil {
		return nil, err
	}
	ids := []string{}
	err = s.p.DB.Select(&ids, query, args...)
	return ids, err
}
