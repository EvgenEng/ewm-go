-- +goose Up
CREATE TABLE users (
    id        bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name      varchar(250) NOT NULL,
    email     varchar(254) NOT NULL,
    -- email in the form that decides whether two addresses are the same
    email_key varchar(254) NOT NULL,
    CONSTRAINT users_email_unique UNIQUE (email_key)
);

CREATE TABLE categories (
    id       bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name     varchar(50) NOT NULL,
    -- name in the form that decides whether two names are the same
    name_key varchar(50) NOT NULL,
    CONSTRAINT categories_name_unique UNIQUE (name_key)
);

-- +goose Down
DROP TABLE categories;
DROP TABLE users;
