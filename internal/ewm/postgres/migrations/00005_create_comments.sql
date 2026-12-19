-- +goose Up
CREATE TABLE comments (
    id        bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    event_id  bigint        NOT NULL,
    author_id bigint        NOT NULL,
    message   varchar(2000) NOT NULL,
    created   timestamptz   NOT NULL,
    CONSTRAINT comments_event_fk  FOREIGN KEY (event_id)  REFERENCES events (id),
    CONSTRAINT comments_author_fk FOREIGN KEY (author_id) REFERENCES users (id)
);

CREATE INDEX comments_event_created_idx ON comments (event_id, created);
CREATE INDEX comments_author_idx ON comments (author_id);

-- +goose Down
DROP TABLE comments;
