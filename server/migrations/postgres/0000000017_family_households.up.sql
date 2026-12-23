CREATE TABLE IF NOT EXISTS family_households (
    id VARCHAR(36) NOT NULL PRIMARY KEY,
    name VARCHAR(64) NOT NULL
);

CREATE TABLE IF NOT EXISTS family_household_members (
    household_id VARCHAR(36) NOT NULL,
    user_id VARCHAR(26) NOT NULL PRIMARY KEY
);

CREATE TABLE IF NOT EXISTS family_rsvps (
    event_id VARCHAR(36) NOT NULL,
    occurrence_date VARCHAR(10) NOT NULL,
    party VARCHAR(40) NOT NULL,
    user_id VARCHAR(26) NOT NULL,
    status VARCHAR(10) NOT NULL,
    adults INT NOT NULL,
    kids INT NOT NULL,
    updated_at BIGINT NOT NULL,
    PRIMARY KEY (event_id, occurrence_date, party)
);

CREATE TABLE IF NOT EXISTS family_event_cards (
    id VARCHAR(26) NOT NULL PRIMARY KEY,
    event_id VARCHAR(36) NOT NULL,
    occurrence_date VARCHAR(10) NOT NULL,
    channel_id VARCHAR(26) NOT NULL,
    created_by VARCHAR(26) NOT NULL,
    title TEXT NOT NULL
);
