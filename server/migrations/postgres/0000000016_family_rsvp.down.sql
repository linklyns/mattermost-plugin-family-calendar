ALTER TABLE family_signup_claims DROP COLUMN late;
DROP INDEX IF EXISTS family_signup_sheets_occurrence;
ALTER TABLE family_signup_sheets DROP COLUMN occurrence_date;

ALTER TABLE calendar_members ADD COLUMN accepted BOOLEAN NOT NULL DEFAULT FALSE;
UPDATE calendar_members SET accepted = TRUE WHERE status = 'going';
ALTER TABLE calendar_members DROP COLUMN status;
