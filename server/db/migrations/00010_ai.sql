-- +goose Up
CREATE TABLE ai_settings (
    workspace_id uuid PRIMARY KEY REFERENCES workspaces,
    enabled boolean NOT NULL DEFAULT false,
    model text NOT NULL DEFAULT '' CHECK (length(model) <= 200),
    -- The latest passed check, and the one the live model was enabled with.
    -- Testing another model must not switch the live one off.
    checked_fingerprint text,
    enabled_fingerprint text,
    checked_at timestamptz,
    daily_messages_per_user integer NOT NULL DEFAULT 100 CHECK (daily_messages_per_user > 0),
    monthly_tokens bigint NOT NULL DEFAULT 5000000 CHECK (monthly_tokens > 0),
    token_max_days integer NOT NULL DEFAULT 90 CHECK (token_max_days BETWEEN 1 AND 365),
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    updated_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    CHECK ((checked_fingerprint IS NULL) = (checked_at IS NULL))
);

CREATE TABLE ai_conversations (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL REFERENCES workspaces,
    user_id uuid NOT NULL,
    title text NOT NULL CHECK (title = btrim(title) AND length(title) BETWEEN 1 AND 200 AND title !~ '[[:cntrl:]]'),
    provider text NOT NULL CHECK (provider IN ('anthropic','openai')),
    model text NOT NULL CHECK (model = btrim(model) AND length(model) BETWEEN 1 AND 200),
    running_until timestamptz, -- One run at a time; expires by itself after a crash.
    created_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    updated_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    UNIQUE (workspace_id, id),
    FOREIGN KEY (workspace_id, user_id) REFERENCES memberships (workspace_id, user_id)
);
CREATE INDEX ai_conversations_owner ON ai_conversations (workspace_id, user_id, updated_at DESC, id DESC);

CREATE TABLE ai_messages (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    conversation_id uuid NOT NULL,
    seq integer NOT NULL CHECK (seq > 0),
    content jsonb NOT NULL CHECK (jsonb_typeof(content) = 'object'),
    context jsonb CHECK (context IS NULL OR jsonb_typeof(context) = 'object'),
    created_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    UNIQUE (conversation_id, seq),
    UNIQUE (conversation_id, id),
    FOREIGN KEY (workspace_id, conversation_id) REFERENCES ai_conversations (workspace_id, id) ON DELETE CASCADE
);

CREATE TABLE ai_actions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    conversation_id uuid NOT NULL,
    message_id uuid NOT NULL,
    call_id text NOT NULL CHECK (call_id = btrim(call_id) AND length(call_id) BETWEEN 1 AND 200),
    tool text NOT NULL CHECK (length(tool) BETWEEN 1 AND 80),
    arguments jsonb NOT NULL CHECK (jsonb_typeof(arguments) = 'object'),
    risk text NOT NULL CHECK (risk IN ('write','high')),
    preview jsonb NOT NULL CHECK (jsonb_typeof(preview) = 'object'),
    status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','running','done','partial','failed','rejected')),
    result jsonb CHECK (result IS NULL OR jsonb_typeof(result) = 'object'),
    created_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    decided_at timestamptz,
    UNIQUE (message_id, call_id),
    CHECK ((decided_at IS NULL) = (status IN ('pending','running'))),
    FOREIGN KEY (workspace_id, conversation_id) REFERENCES ai_conversations (workspace_id, id) ON DELETE CASCADE,
    FOREIGN KEY (conversation_id, message_id) REFERENCES ai_messages (conversation_id, id) ON DELETE CASCADE
);
CREATE INDEX ai_actions_conversation ON ai_actions (conversation_id, created_at, id);

-- Usage survives conversation deletion and never stores content or conversation IDs.
-- messages counts user turns against the daily limit; reserve inserts them atomically.
CREATE TABLE ai_usage (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL REFERENCES workspaces,
    user_id uuid NOT NULL,
    provider text NOT NULL DEFAULT '',
    model text NOT NULL DEFAULT '',
    input_tokens bigint NOT NULL DEFAULT 0 CHECK (input_tokens >= 0),
    output_tokens bigint NOT NULL DEFAULT 0 CHECK (output_tokens >= 0),
    messages integer NOT NULL DEFAULT 0 CHECK (messages >= 0),
    created_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    FOREIGN KEY (workspace_id, user_id) REFERENCES memberships (workspace_id, user_id)
);
CREATE INDEX ai_usage_workspace_time ON ai_usage (workspace_id, created_at, user_id);
CREATE INDEX ai_usage_member_time ON ai_usage (workspace_id, user_id, created_at);

CREATE TABLE personal_tokens (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL REFERENCES workspaces,
    user_id uuid NOT NULL,
    name text NOT NULL CHECK (name = btrim(name) AND length(name) BETWEEN 1 AND 80 AND name !~ '[[:cntrl:]]'),
    prefix text NOT NULL CHECK (length(prefix) BETWEEN 1 AND 40),
    hash bytea NOT NULL UNIQUE CHECK (octet_length(hash) = 32),
    scopes text[] NOT NULL DEFAULT ARRAY['read']::text[] CHECK (
        cardinality(scopes) BETWEEN 1 AND 3
        AND scopes <@ ARRAY['read','write','admin']::text[]
        AND array_position(scopes, NULL) IS NULL
    ),
    created_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    expires_at timestamptz NOT NULL CHECK (expires_at > created_at),
    last_used_at timestamptz,
    revoked_at timestamptz,
    revoked_by uuid,
    CHECK ((revoked_at IS NULL) = (revoked_by IS NULL)),
    FOREIGN KEY (workspace_id, user_id) REFERENCES memberships (workspace_id, user_id),
    FOREIGN KEY (workspace_id, revoked_by) REFERENCES memberships (workspace_id, user_id)
);
CREATE INDEX personal_tokens_owner ON personal_tokens (workspace_id, user_id, created_at DESC, id DESC);
CREATE INDEX personal_tokens_workspace ON personal_tokens (workspace_id, created_at DESC, id DESC);

-- +goose Down
DROP TABLE personal_tokens, ai_usage, ai_actions, ai_messages, ai_conversations, ai_settings;
