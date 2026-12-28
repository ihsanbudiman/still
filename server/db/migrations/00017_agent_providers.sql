-- +goose Up
-- Where agents find their AI models. Administrators add any service that speaks
-- one of these two protocols, so no company is built into Still.
CREATE TABLE agent_providers (
    workspace_id uuid NOT NULL REFERENCES workspaces,
    -- What agent_profiles.provider holds. It stays the same when the name changes.
    id text NOT NULL CHECK (id ~ '^[a-z0-9][a-z0-9-]{0,39}$'),
    name text NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    protocol text NOT NULL CHECK (protocol IN ('openai-completions','anthropic-messages')),
    base_url text NOT NULL CHECK (length(base_url) <= 500 AND base_url ~ '^https://'),
    bearer_auth boolean NOT NULL DEFAULT false,
    -- Model names with their prices in dollars for a million tokens.
    models jsonb NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(models) = 'array'),
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    created_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    updated_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    PRIMARY KEY (workspace_id, id)
);
CREATE UNIQUE INDEX agent_providers_name ON agent_providers (workspace_id, lower(name));

-- Every workspace starts with these three. They are ordinary rows: Still never
-- looks for them by name, and administrators can change or remove them. The
-- prices are those that pi 1.11.0 lists. Claude Haiku 5.5 costs less for short
-- requests; its higher price is used, so the cost limit always holds. Fireworks
-- names its thinking levels differently for each model, so its own default is used.
-- +goose StatementBegin
CREATE FUNCTION seed_agent_providers(workspace uuid) RETURNS void LANGUAGE sql AS $$
    INSERT INTO agent_providers (workspace_id, id, name, protocol, base_url, models) VALUES
    (workspace, 'anthropic', 'Anthropic', 'anthropic-messages', 'https://api.anthropic.com', '[
        {"id":"claude-opus-5-6","inputPrice":4,"outputPrice":20,"cacheReadPrice":0.2,"cacheWritePrice":5,"contextWindow":1000000,"maxTokens":128000,"thinking":true,"images":true},
        {"id":"claude-sonnet-5-6","inputPrice":2,"outputPrice":10,"cacheReadPrice":0.1,"cacheWritePrice":2.5,"contextWindow":1000000,"maxTokens":128000,"thinking":true,"images":true},
        {"id":"claude-fable-5-2","inputPrice":8,"outputPrice":40,"cacheReadPrice":0.2,"cacheWritePrice":10,"contextWindow":1000000,"maxTokens":128000,"thinking":true,"images":true},
        {"id":"claude-haiku-5-5","inputPrice":0.5,"outputPrice":2.5,"cacheReadPrice":0.05,"cacheWritePrice":0.625,"contextWindow":1000000,"maxTokens":128000,"thinking":true,"images":true}
    ]'),
    (workspace, 'coralbricks', 'Coralbricks', 'openai-completions', 'https://inference.coralbricks.ai/v1', '[
        {"id":"deepseek-v4.1-flash-abliterated-value","inputPrice":0.0938,"outputPrice":0.375,"cacheReadPrice":0.003,"cacheWritePrice":0,"contextWindow":1048576,"maxTokens":131072,"thinking":true,"images":true},
        {"id":"deepseek-v4.1-flash-value","inputPrice":0.005,"outputPrice":0.22,"cacheReadPrice":0.00225,"cacheWritePrice":0,"contextWindow":1048576,"maxTokens":131072,"thinking":true,"images":true}
    ]'),
    (workspace, 'fireworks', 'Fireworks', 'openai-completions', 'https://api.fireworks.ai/inference/v1', '[
        {"id":"accounts/fireworks/models/deepseek-v4p1-flash","inputPrice":0.3,"outputPrice":1.2,"cacheReadPrice":0.006,"cacheWritePrice":0,"contextWindow":1048576,"maxTokens":384000,"thinking":false,"images":true},
        {"id":"accounts/fireworks/models/deepseek-v4p1-flash-1017","inputPrice":0.3,"outputPrice":1.2,"cacheReadPrice":0.006,"cacheWritePrice":0,"contextWindow":1048576,"maxTokens":384000,"thinking":false,"images":true},
        {"id":"accounts/fireworks/models/deepseek-v4p1-flash-1214","inputPrice":0.15,"outputPrice":0.6,"cacheReadPrice":0.003,"cacheWritePrice":0,"contextWindow":1048576,"maxTokens":384000,"thinking":false,"images":true},
        {"id":"accounts/fireworks/models/ember-1","inputPrice":3,"outputPrice":15,"cacheReadPrice":0.3,"cacheWritePrice":0,"contextWindow":1048576,"maxTokens":131072,"thinking":false,"images":true},
        {"id":"accounts/fireworks/models/glm-5p3","inputPrice":1.4,"outputPrice":4.4,"cacheReadPrice":0.26,"cacheWritePrice":0,"contextWindow":1048573,"maxTokens":262144,"thinking":false,"images":false},
        {"id":"accounts/fireworks/models/glm-5p3-flash","inputPrice":0.15,"outputPrice":0.5,"cacheReadPrice":0.03,"cacheWritePrice":0,"contextWindow":1048573,"maxTokens":131072,"thinking":false,"images":true},
        {"id":"accounts/fireworks/models/hy4-flash","inputPrice":0.07,"outputPrice":0.281,"cacheReadPrice":0.003,"cacheWritePrice":0,"contextWindow":524288,"maxTokens":65536,"thinking":false,"images":true},
        {"id":"accounts/fireworks/models/inkling-2-mini","inputPrice":0.15,"outputPrice":0.5,"cacheReadPrice":0.015,"cacheWritePrice":0,"contextWindow":1048576,"maxTokens":65536,"thinking":false,"images":true},
        {"id":"accounts/fireworks/models/inkling-2-small","inputPrice":0.3,"outputPrice":1,"cacheReadPrice":0.03,"cacheWritePrice":0,"contextWindow":1048576,"maxTokens":262144,"thinking":false,"images":true},
        {"id":"accounts/fireworks/models/kimi-k3","inputPrice":3,"outputPrice":15,"cacheReadPrice":0.3,"cacheWritePrice":0,"contextWindow":1048576,"maxTokens":1048576,"thinking":false,"images":true},
        {"id":"accounts/fireworks/models/kimi-k3p1-pro","inputPrice":2,"outputPrice":10,"cacheReadPrice":0.2,"cacheWritePrice":0,"contextWindow":1048576,"maxTokens":1048576,"thinking":false,"images":true},
        {"id":"accounts/fireworks/models/minimax-m3","inputPrice":0.3,"outputPrice":1.2,"cacheReadPrice":0.06,"cacheWritePrice":0,"contextWindow":512000,"maxTokens":512000,"thinking":false,"images":true},
        {"id":"accounts/fireworks/models/minimax-m3p1-flash","inputPrice":0.15,"outputPrice":0.6,"cacheReadPrice":0.015,"cacheWritePrice":0,"contextWindow":1048576,"maxTokens":524288,"thinking":false,"images":true},
        {"id":"accounts/fireworks/models/minimax-m4","inputPrice":0.8,"outputPrice":3.1,"cacheReadPrice":0.05,"cacheWritePrice":0,"contextWindow":1048576,"maxTokens":262144,"thinking":false,"images":true},
        {"id":"accounts/fireworks/models/muse-spark-open","inputPrice":1.25,"outputPrice":4.25,"cacheReadPrice":0.15,"cacheWritePrice":0,"contextWindow":1048576,"maxTokens":131072,"thinking":false,"images":true},
        {"id":"accounts/fireworks/models/nemotron-3-ultra-nvfp4","inputPrice":0.6,"outputPrice":2.4,"cacheReadPrice":0.12,"cacheWritePrice":0,"contextWindow":262144,"maxTokens":128000,"thinking":false,"images":false},
        {"id":"accounts/fireworks/models/nemotron-lightning-3p5-30b-a3b","inputPrice":0.05,"outputPrice":0.2,"cacheReadPrice":0.01,"cacheWritePrice":0,"contextWindow":262144,"maxTokens":262144,"thinking":false,"images":false},
        {"id":"accounts/fireworks/models/qwen3p8-2p4t-a95b","inputPrice":2,"outputPrice":6,"cacheReadPrice":0.25,"cacheWritePrice":0,"contextWindow":262144,"maxTokens":131072,"thinking":false,"images":false},
        {"id":"accounts/fireworks/models/qwen3p8-max","inputPrice":2,"outputPrice":6,"cacheReadPrice":0.25,"cacheWritePrice":0,"contextWindow":262144,"maxTokens":131072,"thinking":false,"images":true},
        {"id":"accounts/fireworks/models/qwen4-max","inputPrice":1.5,"outputPrice":4.5,"cacheReadPrice":0.075,"cacheWritePrice":0,"contextWindow":262144,"maxTokens":262144,"thinking":false,"images":true},
        {"id":"accounts/fireworks/models/ultramarine-1-flash","inputPrice":0.15,"outputPrice":0.5,"cacheReadPrice":0.03,"cacheWritePrice":0,"contextWindow":1048576,"maxTokens":131072,"thinking":false,"images":true},
        {"id":"accounts/fireworks/models/ultramarine-1-flash-us","inputPrice":0.15,"outputPrice":0.5,"cacheReadPrice":0.03,"cacheWritePrice":0,"contextWindow":1048576,"maxTokens":131072,"thinking":false,"images":true},
        {"id":"accounts/fireworks/routers/deepseek-flash-latest","inputPrice":0.3,"outputPrice":1.2,"cacheReadPrice":0.006,"cacheWritePrice":0,"contextWindow":1000000,"maxTokens":384000,"thinking":false,"images":true},
        {"id":"accounts/fireworks/routers/deepseek-v4p1-flash-1017-flex","inputPrice":0.15,"outputPrice":0.6,"cacheReadPrice":0.003,"cacheWritePrice":0,"contextWindow":1048576,"maxTokens":384000,"thinking":false,"images":true},
        {"id":"accounts/fireworks/routers/deepseek-v4p1-flash-1017-flex-spot","inputPrice":0.075,"outputPrice":0.3,"cacheReadPrice":0.0015,"cacheWritePrice":0,"contextWindow":1048576,"maxTokens":384000,"thinking":false,"images":true},
        {"id":"accounts/fireworks/routers/deepseek-v4p1-flash-1017-spot","inputPrice":0.15,"outputPrice":0.6,"cacheReadPrice":0.003,"cacheWritePrice":0,"contextWindow":1000000,"maxTokens":384000,"thinking":false,"images":true},
        {"id":"accounts/fireworks/routers/deepseek-v4p1-flash-1017-ultrafast","inputPrice":1.2,"outputPrice":4.8,"cacheReadPrice":0.024,"cacheWritePrice":0,"contextWindow":1000000,"maxTokens":384000,"thinking":false,"images":true},
        {"id":"accounts/fireworks/routers/deepseek-v4p1-flash-1017-us","inputPrice":0.45,"outputPrice":1.8,"cacheReadPrice":0.009,"cacheWritePrice":0,"contextWindow":1048576,"maxTokens":384000,"thinking":false,"images":true},
        {"id":"accounts/fireworks/routers/deepseek-v4p1-flash-1017-us-spot","inputPrice":0.225,"outputPrice":0.9,"cacheReadPrice":0.0045,"cacheWritePrice":0,"contextWindow":1048576,"maxTokens":384000,"thinking":false,"images":true},
        {"id":"accounts/fireworks/routers/deepseek-v4p1-flash-1214-flex","inputPrice":0.075,"outputPrice":0.6,"cacheReadPrice":0,"cacheWritePrice":0,"contextWindow":1048576,"maxTokens":384000,"thinking":false,"images":true},
        {"id":"accounts/fireworks/routers/deepseek-v4p1-flash-1214-flex-spot","inputPrice":0.0375,"outputPrice":0.3,"cacheReadPrice":0,"cacheWritePrice":0,"contextWindow":1048576,"maxTokens":384000,"thinking":false,"images":true},
        {"id":"accounts/fireworks/routers/deepseek-v4p1-flash-1214-spot","inputPrice":0.075,"outputPrice":0.3,"cacheReadPrice":0.0015,"cacheWritePrice":0,"contextWindow":1048576,"maxTokens":384000,"thinking":false,"images":true},
        {"id":"accounts/fireworks/routers/deepseek-v4p1-flash-1214-ultrafast","inputPrice":0.375,"outputPrice":1.5,"cacheReadPrice":0.0075,"cacheWritePrice":0,"contextWindow":1048576,"maxTokens":384000,"thinking":false,"images":true},
        {"id":"accounts/fireworks/routers/deepseek-v4p1-flash-1214-us","inputPrice":0.1875,"outputPrice":0.75,"cacheReadPrice":0.00375,"cacheWritePrice":0,"contextWindow":1048576,"maxTokens":384000,"thinking":false,"images":true},
        {"id":"accounts/fireworks/routers/deepseek-v4p1-flash-1214-us-spot","inputPrice":0.09375,"outputPrice":0.375,"cacheReadPrice":0.001875,"cacheWritePrice":0,"contextWindow":1048576,"maxTokens":384000,"thinking":false,"images":true},
        {"id":"accounts/fireworks/routers/deepseek-v4p1-flash-spot","inputPrice":0.15,"outputPrice":0.6,"cacheReadPrice":0.003,"cacheWritePrice":0,"contextWindow":1000000,"maxTokens":384000,"thinking":false,"images":true},
        {"id":"accounts/fireworks/routers/deepseek-v4p1-flash-us","inputPrice":0.45,"outputPrice":1.8,"cacheReadPrice":0.009,"cacheWritePrice":0,"contextWindow":1048576,"maxTokens":384000,"thinking":false,"images":true},
        {"id":"accounts/fireworks/routers/deepseek-v4p1-flash-us-spot","inputPrice":0.225,"outputPrice":0.9,"cacheReadPrice":0.0045,"cacheWritePrice":0,"contextWindow":1048576,"maxTokens":384000,"thinking":false,"images":true},
        {"id":"accounts/fireworks/routers/ember-1-spot","inputPrice":1.5,"outputPrice":7.5,"cacheReadPrice":0.15,"cacheWritePrice":0,"contextWindow":1048576,"maxTokens":131072,"thinking":false,"images":true},
        {"id":"accounts/fireworks/routers/glm-5p3-fast","inputPrice":2.1,"outputPrice":6.6,"cacheReadPrice":0.39,"cacheWritePrice":0,"contextWindow":1048572,"maxTokens":262144,"thinking":false,"images":false},
        {"id":"accounts/fireworks/routers/glm-5p3-flash-flex","inputPrice":0.075,"outputPrice":0.25,"cacheReadPrice":0.015,"cacheWritePrice":0,"contextWindow":1048573,"maxTokens":131072,"thinking":false,"images":true},
        {"id":"accounts/fireworks/routers/glm-5p3-flash-flex-spot","inputPrice":0.0375,"outputPrice":0.125,"cacheReadPrice":0.0075,"cacheWritePrice":0,"contextWindow":1048573,"maxTokens":131072,"thinking":false,"images":true},
        {"id":"accounts/fireworks/routers/glm-5p3-flash-spot","inputPrice":0.075,"outputPrice":0.25,"cacheReadPrice":0.015,"cacheWritePrice":0,"contextWindow":1048573,"maxTokens":131072,"thinking":false,"images":true},
        {"id":"accounts/fireworks/routers/glm-5p3-flash-ultrafast","inputPrice":0.15,"outputPrice":0.5,"cacheReadPrice":0.03,"cacheWritePrice":0,"contextWindow":1048576,"maxTokens":131072,"thinking":false,"images":true},
        {"id":"accounts/fireworks/routers/glm-5p3-flash-us","inputPrice":0.225,"outputPrice":0.75,"cacheReadPrice":0.045,"cacheWritePrice":0,"contextWindow":1048573,"maxTokens":131072,"thinking":false,"images":true},
        {"id":"accounts/fireworks/routers/glm-5p3-flash-us-spot","inputPrice":0.1125,"outputPrice":0.375,"cacheReadPrice":0.0225,"cacheWritePrice":0,"contextWindow":1048573,"maxTokens":131072,"thinking":false,"images":true},
        {"id":"accounts/fireworks/routers/glm-5p3-flex","inputPrice":0.7,"outputPrice":2.2,"cacheReadPrice":0.13,"cacheWritePrice":0,"contextWindow":1048573,"maxTokens":262144,"thinking":false,"images":false},
        {"id":"accounts/fireworks/routers/glm-5p3-flex-spot","inputPrice":0.35,"outputPrice":1.1,"cacheReadPrice":0.065,"cacheWritePrice":0,"contextWindow":1048573,"maxTokens":262144,"thinking":false,"images":false},
        {"id":"accounts/fireworks/routers/glm-5p3-spot","inputPrice":0.7,"outputPrice":2.2,"cacheReadPrice":0.13,"cacheWritePrice":0,"contextWindow":1048573,"maxTokens":262144,"thinking":false,"images":false},
        {"id":"accounts/fireworks/routers/glm-5p3-us","inputPrice":2.1,"outputPrice":6.6,"cacheReadPrice":0.39,"cacheWritePrice":0,"contextWindow":1048573,"maxTokens":262144,"thinking":false,"images":false},
        {"id":"accounts/fireworks/routers/glm-5p3-us-spot","inputPrice":1.05,"outputPrice":3.3,"cacheReadPrice":0.195,"cacheWritePrice":0,"contextWindow":1048573,"maxTokens":262144,"thinking":false,"images":false},
        {"id":"accounts/fireworks/routers/glm-fast-latest","inputPrice":2.1,"outputPrice":6.6,"cacheReadPrice":0.39,"cacheWritePrice":0,"contextWindow":1048572,"maxTokens":262144,"thinking":false,"images":false},
        {"id":"accounts/fireworks/routers/glm-flash-latest","inputPrice":0.15,"outputPrice":0.5,"cacheReadPrice":0.03,"cacheWritePrice":0,"contextWindow":1048573,"maxTokens":131072,"thinking":false,"images":true},
        {"id":"accounts/fireworks/routers/glm-latest","inputPrice":1.4,"outputPrice":4.4,"cacheReadPrice":0.26,"cacheWritePrice":0,"contextWindow":1048573,"maxTokens":262144,"thinking":false,"images":false},
        {"id":"accounts/fireworks/routers/hy4-flash-spot","inputPrice":0.035,"outputPrice":0.1405,"cacheReadPrice":0.0015,"cacheWritePrice":0,"contextWindow":524288,"maxTokens":65536,"thinking":false,"images":true},
        {"id":"accounts/fireworks/routers/inkling-2-mini-spot","inputPrice":0.075,"outputPrice":0.25,"cacheReadPrice":0.0075,"cacheWritePrice":0,"contextWindow":1048576,"maxTokens":65536,"thinking":false,"images":true},
        {"id":"accounts/fireworks/routers/kimi-fast-latest","inputPrice":4.5,"outputPrice":22.5,"cacheReadPrice":0.45,"cacheWritePrice":0,"contextWindow":1048576,"maxTokens":1048576,"thinking":false,"images":true},
        {"id":"accounts/fireworks/routers/kimi-k3-fast","inputPrice":4.5,"outputPrice":22.5,"cacheReadPrice":0.45,"cacheWritePrice":0,"contextWindow":1048576,"maxTokens":1048576,"thinking":false,"images":true},
        {"id":"accounts/fireworks/routers/kimi-k3-spot","inputPrice":1.5,"outputPrice":7.5,"cacheReadPrice":0.15,"cacheWritePrice":0,"contextWindow":1048576,"maxTokens":1048576,"thinking":false,"images":true},
        {"id":"accounts/fireworks/routers/kimi-k3-us","inputPrice":4.5,"outputPrice":22.5,"cacheReadPrice":0.45,"cacheWritePrice":0,"contextWindow":1048576,"maxTokens":1048576,"thinking":false,"images":true},
        {"id":"accounts/fireworks/routers/kimi-k3-us-spot","inputPrice":2.25,"outputPrice":11.25,"cacheReadPrice":0.225,"cacheWritePrice":0,"contextWindow":1048576,"maxTokens":1048576,"thinking":false,"images":true},
        {"id":"accounts/fireworks/routers/kimi-k3p1-pro-spot","inputPrice":1,"outputPrice":5,"cacheReadPrice":0.1,"cacheWritePrice":0,"contextWindow":1048576,"maxTokens":1048576,"thinking":false,"images":true},
        {"id":"accounts/fireworks/routers/kimi-k3p1-pro-ultrafast","inputPrice":5,"outputPrice":25,"cacheReadPrice":0.5,"cacheWritePrice":0,"contextWindow":1048576,"maxTokens":1048576,"thinking":false,"images":true},
        {"id":"accounts/fireworks/routers/kimi-k3p1-pro-us","inputPrice":2.5,"outputPrice":12.5,"cacheReadPrice":0.25,"cacheWritePrice":0,"contextWindow":1048576,"maxTokens":1048576,"thinking":false,"images":true},
        {"id":"accounts/fireworks/routers/kimi-k3p1-pro-us-spot","inputPrice":1.25,"outputPrice":6.25,"cacheReadPrice":0.125,"cacheWritePrice":0,"contextWindow":1048576,"maxTokens":1048576,"thinking":false,"images":true},
        {"id":"accounts/fireworks/routers/kimi-latest","inputPrice":2,"outputPrice":10,"cacheReadPrice":0.2,"cacheWritePrice":0,"contextWindow":1048576,"maxTokens":1048576,"thinking":false,"images":true},
        {"id":"accounts/fireworks/routers/minimax-latest","inputPrice":0.3,"outputPrice":1.2,"cacheReadPrice":0.06,"cacheWritePrice":0,"contextWindow":512000,"maxTokens":512000,"thinking":false,"images":true},
        {"id":"accounts/fireworks/routers/minimax-m3p1-flash-spot","inputPrice":0.075,"outputPrice":0.3,"cacheReadPrice":0.0075,"cacheWritePrice":0,"contextWindow":1048576,"maxTokens":524288,"thinking":false,"images":true},
        {"id":"accounts/fireworks/routers/muse-spark-open-spot","inputPrice":0.625,"outputPrice":2.125,"cacheReadPrice":0.075,"cacheWritePrice":0,"contextWindow":1048576,"maxTokens":131072,"thinking":false,"images":true},
        {"id":"accounts/fireworks/routers/nemotron-3-ultra-nvfp4-spot","inputPrice":0.3,"outputPrice":1.2,"cacheReadPrice":0.06,"cacheWritePrice":0,"contextWindow":262144,"maxTokens":128000,"thinking":false,"images":false},
        {"id":"accounts/fireworks/routers/nemotron-lightning-3p5-30b-a3b-spot","inputPrice":0.025,"outputPrice":0.1,"cacheReadPrice":0.005,"cacheWritePrice":0,"contextWindow":262144,"maxTokens":262144,"thinking":false,"images":false},
        {"id":"accounts/fireworks/routers/qwen-max-latest","inputPrice":2,"outputPrice":6,"cacheReadPrice":0.25,"cacheWritePrice":0,"contextWindow":262144,"maxTokens":131072,"thinking":false,"images":true},
        {"id":"accounts/fireworks/routers/qwen4-max-spot","inputPrice":0.75,"outputPrice":2.25,"cacheReadPrice":0.0375,"cacheWritePrice":0,"contextWindow":262144,"maxTokens":262144,"thinking":false,"images":true}
    ]');
$$;
-- +goose StatementEnd
SELECT seed_agent_providers(id) FROM workspaces;
-- +goose StatementBegin
CREATE FUNCTION seed_workspace() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM seed_agent_providers(NEW.id);
    RETURN NULL;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER agent_providers_seed AFTER INSERT ON workspaces
    FOR EACH ROW EXECUTE FUNCTION seed_workspace();

-- A session keeps a copy of its provider. Those that have not finished get theirs now.
UPDATE agent_sessions s SET settings = s.settings || jsonb_build_object('endpoint', jsonb_strip_nulls(jsonb_build_object(
        'name', p.name, 'protocol', p.protocol, 'baseUrl', p.base_url,
        'model', (SELECT m FROM jsonb_array_elements(p.models) m WHERE m->>'id' = s.settings->>'model'))))
    FROM agent_providers p
    WHERE p.workspace_id = s.workspace_id AND p.id = s.settings->>'provider' AND s.state IN ('queued','working','needs_reply');

-- +goose Down
-- The version before this one knows the three providers above and no others.
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT FROM agent_providers WHERE version > 1 OR id NOT IN ('anthropic','coralbricks','fireworks')) THEN
        RAISE EXCEPTION 'Restore the pre-upgrade backup to downgrade a workspace with its own agent providers';
    END IF;
END;
$$;
-- +goose StatementEnd
UPDATE agent_sessions SET settings = settings - 'endpoint' WHERE settings ? 'endpoint';
DROP TRIGGER agent_providers_seed ON workspaces;
DROP FUNCTION seed_workspace();
DROP FUNCTION seed_agent_providers(uuid);
DROP TABLE agent_providers;
