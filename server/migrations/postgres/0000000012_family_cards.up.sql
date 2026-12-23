CREATE TABLE IF NOT EXISTS family_cards (
    id         VARCHAR(26) PRIMARY KEY,
    post_id    VARCHAR(26) NOT NULL UNIQUE,
    channel_id VARCHAR(26) NOT NULL,
    kind       VARCHAR(32) NOT NULL,
    ref_id     VARCHAR(64) NOT NULL,
    created_at BIGINT      NOT NULL,
    updated_at BIGINT      NOT NULL
);
CREATE INDEX IF NOT EXISTS family_cards_ref ON family_cards (kind, ref_id);
