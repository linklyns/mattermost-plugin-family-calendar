CREATE TABLE IF NOT EXISTS family_signup_sheets (
    id VARCHAR(36) NOT NULL PRIMARY KEY,
    event_id VARCHAR(36) NOT NULL UNIQUE,
    channel_id VARCHAR(26) NOT NULL,
    created_by VARCHAR(26) NOT NULL,
    questions TEXT NOT NULL,
    reminder_hours INT NOT NULL DEFAULT 48,
    created_at BIGINT NOT NULL
);

CREATE TABLE IF NOT EXISTS family_signup_slots (
    id VARCHAR(36) NOT NULL PRIMARY KEY,
    sheet_id VARCHAR(36) NOT NULL,
    category VARCHAR(64) NOT NULL,
    label VARCHAR(128) NOT NULL,
    qty_needed INT NOT NULL,
    sort INT NOT NULL
);

CREATE TABLE IF NOT EXISTS family_signup_claims (
    id VARCHAR(36) NOT NULL PRIMARY KEY,
    slot_id VARCHAR(36) NOT NULL,
    user_id VARCHAR(26) NOT NULL,
    on_behalf_of TEXT,
    note TEXT NOT NULL,
    qty INT NOT NULL,
    waitlisted BOOLEAN NOT NULL,
    reminded BOOLEAN NOT NULL,
    created BIGINT NOT NULL
);

CREATE TABLE IF NOT EXISTS family_signup_swaps (
    id VARCHAR(36) NOT NULL PRIMARY KEY,
    sheet_id VARCHAR(36) NOT NULL,
    from_claim VARCHAR(36) NOT NULL,
    to_claim VARCHAR(36) NOT NULL,
    from_user VARCHAR(26) NOT NULL,
    to_user VARCHAR(26) NOT NULL,
    from_qty INT NOT NULL,
    to_qty INT NOT NULL,
    status VARCHAR(16) NOT NULL
);
