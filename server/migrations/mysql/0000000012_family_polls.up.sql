CREATE TABLE IF NOT EXISTS family_polls (
    id            VARCHAR(26)  PRIMARY KEY,
    channel_id    VARCHAR(26)  NOT NULL,
    creator_id    VARCHAR(26)  NOT NULL,
    title         VARCHAR(150) NOT NULL,
    description   TEXT         NOT NULL,
    timezone      VARCHAR(64)  NOT NULL,
    deadline      BIGINT       NOT NULL,
    must_attend   TEXT         NOT NULL,
    status        VARCHAR(16)  NOT NULL,
    locked_option VARCHAR(26)  NOT NULL,
    reminded      BOOLEAN      NOT NULL,
    created_at    BIGINT       NOT NULL
);
CREATE TABLE IF NOT EXISTS family_poll_options (
    id           VARCHAR(26) PRIMARY KEY,
    poll_id      VARCHAR(26) NOT NULL,
    start_at     BIGINT      NOT NULL,
    end_at       BIGINT      NOT NULL,
    all_day_date VARCHAR(10) NOT NULL,
    sort         INT         NOT NULL
);
CREATE TABLE IF NOT EXISTS family_poll_votes (
    option_id  VARCHAR(26) NOT NULL,
    user_id    VARCHAR(26) NOT NULL,
    answer     VARCHAR(8)  NOT NULL,
    updated_at BIGINT      NOT NULL,
    PRIMARY KEY (option_id, user_id)
);
