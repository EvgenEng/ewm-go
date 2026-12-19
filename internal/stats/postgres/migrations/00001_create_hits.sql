-- +goose Up
CREATE TABLE hits (
    id  bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    app varchar(100) NOT NULL,
    uri varchar(300) NOT NULL,
    ip  inet         NOT NULL,
    ts  timestamptz  NOT NULL
);

CREATE INDEX hits_ts_idx ON hits (ts);
CREATE INDEX hits_uri_ts_idx ON hits (uri, ts);

-- +goose Down
DROP TABLE hits;
