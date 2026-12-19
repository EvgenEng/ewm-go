-- +goose Up
CREATE TABLE events (
    id                 bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    title              varchar(120)     NOT NULL,
    annotation         varchar(2000)    NOT NULL,
    description        varchar(7000)    NOT NULL,
    category_id        bigint           NOT NULL,
    initiator_id       bigint           NOT NULL,
    lat                double precision NOT NULL,
    lon                double precision NOT NULL,
    event_date         timestamptz      NOT NULL,
    created_on         timestamptz      NOT NULL,
    published_on       timestamptz,
    paid               boolean          NOT NULL,
    participant_limit  integer          NOT NULL CHECK (participant_limit >= 0),
    request_moderation boolean          NOT NULL,
    state              varchar(10)      NOT NULL CHECK (state IN ('PENDING', 'PUBLISHED', 'CANCELED')),
    CONSTRAINT events_category_fk  FOREIGN KEY (category_id)  REFERENCES categories (id),
    CONSTRAINT events_initiator_fk FOREIGN KEY (initiator_id) REFERENCES users (id)
);

CREATE INDEX events_initiator_idx ON events (initiator_id);
CREATE INDEX events_category_idx ON events (category_id);
CREATE INDEX events_state_date_idx ON events (state, event_date);

-- +goose Down
DROP TABLE events;
