-- +goose Up
ALTER TABLE ai_settings
    ADD COLUMN provider text NOT NULL DEFAULT '' CHECK (provider IN ('', 'anthropic', 'openai')),
    ADD COLUMN base_url text NOT NULL DEFAULT '' CHECK (length(base_url) <= 500),
    ADD COLUMN api_key_ciphertext bytea,
    ADD COLUMN models text[] NOT NULL DEFAULT ARRAY[]::text[] CHECK (
        cardinality(models) <= 50
        AND array_position(models, NULL) IS NULL
    ),
    ADD CONSTRAINT ai_settings_provider_shape CHECK (
        (provider = '' AND base_url = '' AND api_key_ciphertext IS NULL AND cardinality(models) = 0)
        OR (provider IN ('anthropic', 'openai') AND cardinality(models) BETWEEN 1 AND 50)
    );

-- +goose Down
ALTER TABLE ai_settings
    DROP CONSTRAINT ai_settings_provider_shape,
    DROP COLUMN models,
    DROP COLUMN api_key_ciphertext,
    DROP COLUMN base_url,
    DROP COLUMN provider;
