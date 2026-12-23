package main

import (
	"database/sql"
	"errors"
	"time"

	sq "github.com/Masterminds/squirrel"
)

// signupStore keeps sheets. Tests replace it with one in memory.
type signupStore interface {
	CreateSheet(sheet *Sheet) error
	Get(sheetID string) (*Sheet, error)
	// SheetForEvent returns "" if that occurrence has no sheet.
	SheetForEvent(eventID, occurrence string) (string, error)
	SheetsForEvent(eventID string) ([]string, error)
	// MoveSheet puts a sheet on another date of its series.
	MoveSheet(sheetID, occurrence string) error
	SheetsByCreator(userID, channelID string) ([]string, error)
	// Event returns EventNotFound if there is none.
	Event(eventID string) (*Event, error)
	// OwnedEvents lists someone's repeating events and those starting after the given time.
	OwnedEvents(userID string, after time.Time) ([]Event, error)
	InsertClaim(claim *Claim) error
	UpdateClaim(claim *Claim) error
	DeleteClaim(claimID string) error
	// SheetsToRemind lists sheets with confirmed claims that haven't been reminded.
	SheetsToRemind() ([]string, error)
	// MarkReminded says whether this call was the one that marked the claim.
	MarkReminded(claimID string) (bool, error)
	CreateSwap(swap *Swap) error
	GetSwap(swapID string) (*Swap, error)
	// ResolveSwap says whether the swap was still pending.
	ResolveSwap(swapID, status string) (bool, error)
}

func (p *Plugin) signupDB() signupStore {
	if p.signups != nil {
		return p.signups
	}
	return &sqlSignupStore{p}
}

type sqlSignupStore struct{ p *Plugin }

func (s *sqlSignupStore) builder() sq.StatementBuilderType {
	return sq.StatementBuilder.PlaceholderFormat(s.p.GetDBPlaceholderFormat())
}

func (s *sqlSignupStore) exec(query sq.Sqlizer) (bool, error) {
	text, args, err := query.ToSql()
	if err != nil {
		return false, err
	}
	result, err := s.p.DB.Exec(text, args...)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n > 0, err
}

func (s *sqlSignupStore) list(dest interface{}, query sq.Sqlizer) error {
	text, args, err := query.ToSql()
	if err != nil {
		return err
	}
	return s.p.DB.Select(dest, text, args...)
}

func (s *sqlSignupStore) CreateSheet(sheet *Sheet) error {
	if _, err := s.exec(s.builder().Insert("family_signup_sheets").
		Columns("id", "event_id", "occurrence_date", "channel_id", "created_by", "questions", "reminder_hours", "created_at").
		Values(sheet.ID, sheet.EventID, sheet.Occurrence, sheet.ChannelID, sheet.CreatedBy, "[]", sheet.ReminderHours, sheet.CreatedAt)); err != nil {
		return err
	}
	insert := s.builder().Insert("family_signup_slots").
		Columns("id", "sheet_id", "category", "label", "qty_needed", "sort")
	for _, slot := range sheet.Slots {
		insert = insert.Values(slot.ID, sheet.ID, slot.Category, slot.Label, slot.Needed, slot.Sort)
	}
	_, err := s.exec(insert)
	return err
}

func (s *sqlSignupStore) Get(sheetID string) (*Sheet, error) {
	sheets := []struct {
		ID            string     `db:"id"`
		EventID       string     `db:"event_id"`
		ChannelID     string     `db:"channel_id"`
		CreatedBy     string     `db:"created_by"`
		ReminderHours int        `db:"reminder_hours"`
		CreatedAt     int64      `db:"created_at"`
		Title         *string    `db:"title"`
		Start         *time.Time `db:"dt_start"`
		Occurrence    string     `db:"occurrence_date"`
		Recurrence    *string    `db:"recurrence"`
	}{}
	if err := s.list(&sheets, s.builder().
		Select("s.id", "s.event_id", "s.channel_id", "s.created_by", "s.reminder_hours", "s.created_at", "e.title", "e.dt_start", "s.occurrence_date", "e.recurrence").
		From("family_signup_sheets s").
		LeftJoin("calendar_events e ON e.id = s.event_id").
		Where(sq.Eq{"s.id": sheetID})); err != nil {
		return nil, err
	}
	if len(sheets) == 0 {
		return nil, sql.ErrNoRows
	}
	row := sheets[0]
	sheet := &Sheet{
		ID: row.ID, EventID: row.EventID, ChannelID: row.ChannelID, CreatedBy: row.CreatedBy,
		ReminderHours: row.ReminderHours, CreatedAt: row.CreatedAt, Occurrence: row.Occurrence,
	}
	if row.Title != nil && row.Start != nil {
		sheet.EventTitle, sheet.EventStart = *row.Title, row.Start.UTC()
		sheet.SeriesStart = sheet.EventStart
		if row.Recurrence != nil {
			sheet.Recurrence = *row.Recurrence
		}
	}

	slots := []struct {
		ID       string `db:"id"`
		Category string `db:"category"`
		Label    string `db:"label"`
		Needed   int    `db:"qty_needed"`
		Sort     int    `db:"sort"`
	}{}
	if err := s.list(&slots, s.builder().Select("id", "category", "label", "qty_needed", "sort").
		From("family_signup_slots").Where(sq.Eq{"sheet_id": sheetID}).OrderBy("sort")); err != nil {
		return nil, err
	}
	for _, r := range slots {
		sheet.Slots = append(sheet.Slots, &Slot{ID: r.ID, Category: r.Category, Label: r.Label, Needed: r.Needed, Sort: r.Sort})
	}

	claims := []struct {
		ID         string  `db:"id"`
		SlotID     string  `db:"slot_id"`
		UserID     string  `db:"user_id"`
		OnBehalf   *string `db:"on_behalf_of"`
		Note       string  `db:"note"`
		Qty        int     `db:"qty"`
		Waitlisted bool    `db:"waitlisted"`
		Reminded   bool    `db:"reminded"`
		Late       bool    `db:"late"`
		Created    int64   `db:"created"`
	}{}
	if err := s.list(&claims, s.builder().
		Select("c.id", "c.slot_id", "c.user_id", "c.on_behalf_of", "c.note", "c.qty", "c.waitlisted", "c.reminded", "c.created", "c.late").
		From("family_signup_claims c").
		Join("family_signup_slots sl ON sl.id = c.slot_id").
		Where(sq.Eq{"sl.sheet_id": sheetID}).OrderBy("c.created", "c.id")); err != nil {
		return nil, err
	}
	for _, r := range claims {
		claim := &Claim{
			ID: r.ID, SlotID: r.SlotID, UserID: r.UserID, Note: r.Note, Qty: r.Qty,
			Waitlisted: r.Waitlisted, Reminded: r.Reminded, Created: r.Created, Late: r.Late,
		}
		if r.OnBehalf != nil {
			claim.OnBehalf = *r.OnBehalf
		}
		if slot := sheet.slot(r.SlotID); slot != nil {
			slot.Claims = append(slot.Claims, claim)
		}
	}
	return sheet, nil
}

func (s *sqlSignupStore) MoveSheet(sheetID, occurrence string) error {
	_, err := s.exec(s.builder().Update("family_signup_sheets").Set("occurrence_date", occurrence).
		Where(sq.Eq{"id": sheetID}))
	return err
}

func (s *sqlSignupStore) SheetsForEvent(eventID string) ([]string, error) {
	ids := []string{}
	err := s.list(&ids, s.builder().Select("id").From("family_signup_sheets").Where(sq.Eq{"event_id": eventID}))
	return ids, err
}

func (s *sqlSignupStore) SheetForEvent(eventID, occurrence string) (string, error) {
	ids := []string{}
	err := s.list(&ids, s.builder().Select("id").From("family_signup_sheets").
		Where(sq.Eq{"event_id": eventID, "occurrence_date": occurrence}))
	if err != nil || len(ids) == 0 {
		return "", err
	}
	return ids[0], nil
}

func (s *sqlSignupStore) SheetsByCreator(userID, channelID string) ([]string, error) {
	ids := []string{}
	err := s.list(&ids, s.builder().Select("s.id").From("family_signup_sheets s").
		Join("calendar_events e ON e.id = s.event_id").
		Where(sq.And{
			sq.Eq{"s.created_by": userID}, sq.Eq{"s.channel_id": channelID},
			sq.Or{sq.Eq{"e.recurrent": true}, sq.Gt{"e.dt_start": time.Now().UTC()}},
		}).
		OrderBy("e.dt_start"))
	return ids, err
}

func (s *sqlSignupStore) Event(eventID string) (*Event, error) {
	event, err := s.p.loadEvent(eventID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, EventNotFound
	}
	return event, err
}

func (s *sqlSignupStore) OwnedEvents(userID string, after time.Time) ([]Event, error) {
	events := []Event{}
	err := s.list(&events, s.builder().Select("id", "title", "dt_start", "dt_end", "owner", "recurrence").
		From("calendar_events").
		Where(sq.And{sq.Eq{"owner": userID}, sq.Or{sq.Eq{"recurrent": true}, sq.Gt{"dt_start": after.UTC()}}}).
		OrderBy("dt_start").Limit(50))
	return events, err
}

func (s *sqlSignupStore) InsertClaim(c *Claim) error {
	_, err := s.exec(s.builder().Insert("family_signup_claims").
		Columns("id", "slot_id", "user_id", "on_behalf_of", "note", "qty", "waitlisted", "reminded", "created", "late").
		Values(c.ID, c.SlotID, c.UserID, nullable(c.OnBehalf), c.Note, c.Qty, c.Waitlisted, c.Reminded, c.Created, c.Late))
	return err
}

func nullable(s string) interface{} {
	if s == "" {
		return nil
	}
	return s
}

func (s *sqlSignupStore) UpdateClaim(c *Claim) error {
	_, err := s.exec(s.builder().Update("family_signup_claims").
		SetMap(map[string]interface{}{
			"user_id": c.UserID, "on_behalf_of": nullable(c.OnBehalf), "note": c.Note,
			"qty": c.Qty, "waitlisted": c.Waitlisted, "reminded": c.Reminded, "late": c.Late,
		}).
		Where(sq.Eq{"id": c.ID}))
	return err
}

func (s *sqlSignupStore) DeleteClaim(claimID string) error {
	_, err := s.exec(s.builder().Delete("family_signup_claims").Where(sq.Eq{"id": claimID}))
	return err
}

func (s *sqlSignupStore) SheetsToRemind() ([]string, error) {
	ids := []string{}
	err := s.list(&ids, s.builder().Select("sl.sheet_id").Distinct().From("family_signup_claims c").
		Join("family_signup_slots sl ON sl.id = c.slot_id").
		Where(sq.Eq{"c.reminded": false, "c.waitlisted": false}))
	return ids, err
}

func (s *sqlSignupStore) MarkReminded(claimID string) (bool, error) {
	return s.exec(s.builder().Update("family_signup_claims").Set("reminded", true).
		Where(sq.Eq{"id": claimID, "reminded": false}))
}

func (s *sqlSignupStore) CreateSwap(w *Swap) error {
	_, err := s.exec(s.builder().Insert("family_signup_swaps").
		Columns("id", "sheet_id", "from_claim", "to_claim", "from_user", "to_user", "from_qty", "to_qty", "status").
		Values(w.ID, w.SheetID, w.FromClaim, w.ToClaim, w.FromUser, w.ToUser, w.FromQty, w.ToQty, w.Status))
	return err
}

func (s *sqlSignupStore) GetSwap(swapID string) (*Swap, error) {
	rows := []struct {
		ID        string `db:"id"`
		SheetID   string `db:"sheet_id"`
		FromClaim string `db:"from_claim"`
		ToClaim   string `db:"to_claim"`
		FromUser  string `db:"from_user"`
		ToUser    string `db:"to_user"`
		FromQty   int    `db:"from_qty"`
		ToQty     int    `db:"to_qty"`
		Status    string `db:"status"`
	}{}
	if err := s.list(&rows, s.builder().
		Select("id", "sheet_id", "from_claim", "to_claim", "from_user", "to_user", "from_qty", "to_qty", "status").
		From("family_signup_swaps").Where(sq.Eq{"id": swapID})); err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, sql.ErrNoRows
	}
	swap := Swap(rows[0])
	return &swap, nil
}

func (s *sqlSignupStore) ResolveSwap(swapID, status string) (bool, error) {
	return s.exec(s.builder().Update("family_signup_swaps").Set("status", status).
		Where(sq.Eq{"id": swapID, "status": swapPending}))
}
