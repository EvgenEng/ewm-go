-- +goose Up
CREATE TABLE requests (
    id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    event_id     bigint      NOT NULL,
    requester_id bigint      NOT NULL,
    created      timestamptz NOT NULL,
    status       varchar(10) NOT NULL CHECK (status IN ('PENDING', 'CONFIRMED', 'REJECTED', 'CANCELED')),
    CONSTRAINT requests_event_fk     FOREIGN KEY (event_id)     REFERENCES events (id),
    CONSTRAINT requests_requester_fk FOREIGN KEY (requester_id) REFERENCES users (id)
);

-- One live request per person and event. A canceled one does not count, so
-- changing one's mind is possible; a rejected one does, so a refusal stands.
CREATE UNIQUE INDEX requests_live_unique ON requests (event_id, requester_id) WHERE status <> 'CANCELED';
CREATE INDEX requests_requester_idx ON requests (requester_id);
CREATE INDEX requests_event_status_idx ON requests (event_id, status);

-- +goose Down
DROP TABLE requests;
