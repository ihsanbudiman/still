-- +goose Up
-- A workspace connects one sandbox service at a time, and Still knows more than
-- one. The row still outlives a disconnect.
ALTER TABLE agent_settings
    DROP CONSTRAINT agent_settings_check,
    DROP CONSTRAINT agent_settings_check1,
    -- Any name of this form, so that another service needs no migration.
    ADD COLUMN provider text CHECK (provider ~ '^[a-z0-9][a-z0-9-]{0,39}$'),
    -- What is not secret, such as a server's address.
    ADD COLUMN config jsonb NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(config) = 'object');
-- What is secret: an encrypted JSON object. An InstaBox key that was saved before
-- is encrypted by itself, in another scope. Still reads both, and writes the
-- new form when the connection is saved again.
ALTER TABLE agent_settings RENAME COLUMN api_key_ciphertext TO credentials_ciphertext;
UPDATE agent_settings SET provider = 'instabox' WHERE credentials_ciphertext IS NOT NULL;
ALTER TABLE agent_settings
    ADD CONSTRAINT agent_settings_connected CHECK (
        (provider IS NULL) = (connected_by IS NULL) AND (provider IS NULL) = (connected_at IS NULL)),
    -- A service may work without credentials, but nothing stays after a disconnect.
    ADD CONSTRAINT agent_settings_disconnected CHECK (
        provider IS NOT NULL OR credentials_ciphertext IS NULL AND config = '{}');

-- Which service the machine of a session is in, or was asked for.
ALTER TABLE agent_sessions ADD COLUMN sandbox_provider text CHECK (sandbox_provider ~ '^[a-z0-9][a-z0-9-]{0,39}$');
UPDATE agent_sessions SET sandbox_provider = 'instabox' WHERE machine_id IS NOT NULL OR create_requested_at IS NOT NULL;

-- For services that need the key from Still. It is never returned.
ALTER TABLE agent_providers ADD COLUMN api_key_ciphertext bytea;

-- Only InstaBox keeps the AI keys itself, so only there an agent has to name one.
ALTER TABLE agent_profiles
    DROP CONSTRAINT agent_profiles_key_name_check,
    ALTER COLUMN key_name SET DEFAULT '',
    ADD CONSTRAINT agent_profiles_key_name_check CHECK (length(key_name) <= 100);

-- +goose Down
-- The version before this one knows InstaBox only, cannot read the new form of
-- its key, and needs a key name for each agent.
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT FROM agent_settings WHERE provider IS NOT NULL)
        OR EXISTS (SELECT FROM agent_providers WHERE api_key_ciphertext IS NOT NULL)
        OR EXISTS (SELECT FROM agent_profiles WHERE key_name = '') THEN
        RAISE EXCEPTION 'Restore the pre-upgrade backup, or first disconnect the sandbox, remove the saved keys of AI providers and give every agent a key name';
    END IF;
END;
$$;
-- +goose StatementEnd
ALTER TABLE agent_profiles
    DROP CONSTRAINT agent_profiles_key_name_check,
    ALTER COLUMN key_name DROP DEFAULT,
    ADD CONSTRAINT agent_profiles_key_name_check CHECK (length(key_name) BETWEEN 1 AND 100);
ALTER TABLE agent_providers DROP COLUMN api_key_ciphertext;
ALTER TABLE agent_sessions DROP COLUMN sandbox_provider;
ALTER TABLE agent_settings
    DROP CONSTRAINT agent_settings_disconnected,
    DROP CONSTRAINT agent_settings_connected,
    DROP COLUMN config,
    DROP COLUMN provider;
ALTER TABLE agent_settings RENAME COLUMN credentials_ciphertext TO api_key_ciphertext;
ALTER TABLE agent_settings
    ADD CONSTRAINT agent_settings_check CHECK ((api_key_ciphertext IS NULL) = (connected_by IS NULL)),
    ADD CONSTRAINT agent_settings_check1 CHECK ((api_key_ciphertext IS NULL) = (connected_at IS NULL));
