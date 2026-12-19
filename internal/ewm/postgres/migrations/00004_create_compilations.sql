-- +goose Up
CREATE TABLE compilations (
    id        bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    title     varchar(50) NOT NULL,
    title_key varchar(200) NOT NULL,
    pinned    boolean     NOT NULL,
    CONSTRAINT compilations_title_unique UNIQUE (title_key)
);

CREATE TABLE compilation_events (
    compilation_id bigint NOT NULL,
    event_id       bigint NOT NULL,
    PRIMARY KEY (compilation_id, event_id),
    CONSTRAINT compilation_events_compilation_fk FOREIGN KEY (compilation_id) REFERENCES compilations (id) ON DELETE CASCADE,
    CONSTRAINT compilation_events_event_fk       FOREIGN KEY (event_id)       REFERENCES events (id)
);

CREATE INDEX compilation_events_event_idx ON compilation_events (event_id);

-- +goose Down
DROP TABLE compilation_events;
DROP TABLE compilations;
