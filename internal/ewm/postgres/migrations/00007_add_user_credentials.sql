-- +goose Up
-- What a user needs to log in. A user without a password (made before logins
-- existed, or by an administrator) has an empty hash and cannot log in.
ALTER TABLE users
    ADD COLUMN password_hash text NOT NULL DEFAULT '',
    ADD COLUMN role text NOT NULL DEFAULT 'USER' CONSTRAINT users_role_check CHECK (role IN ('USER', 'ADMIN'));

-- +goose Down
ALTER TABLE users
    DROP COLUMN role,
    DROP COLUMN password_hash;
