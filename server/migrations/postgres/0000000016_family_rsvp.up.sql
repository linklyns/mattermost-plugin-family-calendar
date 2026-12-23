ALTER TABLE calendar_members ADD COLUMN status VARCHAR(10) NOT NULL DEFAULT '';
UPDATE calendar_members SET status = 'going' WHERE accepted;
ALTER TABLE calendar_members DROP COLUMN accepted;

ALTER TABLE family_signup_sheets ADD COLUMN occurrence_date VARCHAR(10) NOT NULL DEFAULT '';
ALTER TABLE family_signup_sheets DROP CONSTRAINT IF EXISTS family_signup_sheets_event_id_key;
CREATE UNIQUE INDEX family_signup_sheets_occurrence ON family_signup_sheets (event_id, occurrence_date);
ALTER TABLE family_signup_claims ADD COLUMN late BOOLEAN NOT NULL DEFAULT FALSE;
