-- +goose Up
-- A public tag lets a browser check that a one-time kit still belongs to
-- this login. It cannot identify the cookie or authenticate a request.
ALTER TABLE sessions
    ADD COLUMN session_tag uuid NOT NULL DEFAULT gen_random_uuid() UNIQUE,
    ADD COLUMN recovery_verified_at timestamptz,
    ADD CONSTRAINT recovery_requires_second_factor CHECK (recovery_verified_at IS NULL OR second_factor);
ALTER TABLE totp_setups ADD COLUMN replacing boolean NOT NULL DEFAULT false;

-- +goose Down
-- Do not reinterpret a pending replacement as a first enrollment.
DELETE FROM totp_setups WHERE replacing;
ALTER TABLE totp_setups DROP COLUMN replacing;
ALTER TABLE sessions DROP CONSTRAINT recovery_requires_second_factor,
    DROP COLUMN recovery_verified_at, DROP COLUMN session_tag;
