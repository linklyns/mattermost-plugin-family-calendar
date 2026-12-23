ALTER TABLE calendar_members ADD COLUMN status VARCHAR(10) NOT NULL DEFAULT '';
UPDATE calendar_members SET status = 'going' WHERE accepted = TRUE;
ALTER TABLE calendar_members DROP COLUMN accepted;

ALTER TABLE family_signup_sheets ADD COLUMN occurrence_date VARCHAR(10) NOT NULL DEFAULT '';
ALTER TABLE family_signup_sheets DROP INDEX event_id;
CREATE UNIQUE INDEX family_signup_sheets_occurrence ON family_signup_sheets (event_id, occurrence_date);
ALTER TABLE family_signup_claims ADD COLUMN late BOOLEAN NOT NULL DEFAULT FALSE;
