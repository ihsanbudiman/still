-- +goose Up
ALTER TABLE workspaces
    ADD COLUMN version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    ADD COLUMN timezone text NOT NULL DEFAULT 'Asia/Jakarta' CHECK (length(timezone) BETWEEN 1 AND 80),
    ADD COLUMN week_start text NOT NULL DEFAULT 'monday' CHECK (week_start IN ('monday','sunday')),
    ADD COLUMN require_totp boolean NOT NULL DEFAULT false,
    ADD COLUMN join_domain text NOT NULL DEFAULT '' CHECK (length(join_domain) <= 253 AND join_domain=lower(btrim(join_domain)));

ALTER TABLE memberships
    ADD COLUMN version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    ADD COLUMN auth_version bigint NOT NULL DEFAULT 1 CHECK (auth_version > 0),
    ADD COLUMN last_active_at timestamptz;
ALTER TABLE sessions
    ADD COLUMN auth_version bigint NOT NULL DEFAULT 1 CHECK (auth_version > 0),
    ADD COLUMN second_factor boolean NOT NULL DEFAULT false;

INSERT INTO role_permissions(role,permission) VALUES
    ('admin','project.manage'),('admin','csv.import'),('admin','csv.export'),('member','csv.export');

-- An invitation never grants access until redeemed. Resets also match
-- the original membership and its authorization generation.
CREATE TABLE account_handoffs (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL REFERENCES workspaces,
    kind text NOT NULL CHECK (kind IN ('invite','reset')),
    email text NOT NULL CHECK (email=lower(btrim(email)) AND length(email) BETWEEN 3 AND 254),
    role text CHECK (role IN ('admin','member','viewer')),
    user_id uuid,
    auth_version bigint,
    token_hash bytea NOT NULL UNIQUE CHECK (octet_length(token_hash)=32),
    issued_by uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    expires_at timestamptz NOT NULL CHECK (expires_at > created_at),
    revoked_at timestamptz,
    used_at timestamptz,
    CHECK (used_at IS NULL OR revoked_at IS NULL),
    CHECK ((kind='invite' AND user_id IS NULL AND role IS NOT NULL AND auth_version IS NULL)
        OR (kind='reset' AND user_id IS NOT NULL AND role IS NULL AND auth_version IS NOT NULL)),
    FOREIGN KEY (workspace_id,issued_by) REFERENCES memberships,
    FOREIGN KEY (workspace_id,user_id) REFERENCES memberships
);
CREATE UNIQUE INDEX handoff_open ON account_handoffs(workspace_id,kind,email) WHERE used_at IS NULL AND revoked_at IS NULL;

CREATE TABLE account_requests (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL REFERENCES workspaces,
    kind text NOT NULL CHECK (kind IN ('join','reset')),
    email text NOT NULL CHECK (email=lower(btrim(email)) AND length(email) BETWEEN 3 AND 254),
    requested_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    UNIQUE(workspace_id,kind,email)
);

CREATE TABLE totp_factors (
    workspace_id uuid NOT NULL,
    user_id uuid NOT NULL,
    secret_ciphertext bytea NOT NULL CHECK(octet_length(secret_ciphertext)>28),
    key_version integer NOT NULL DEFAULT 1 CHECK(key_version>0),
    last_step bigint NOT NULL CHECK(last_step>=0),
    enabled_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    PRIMARY KEY (workspace_id,user_id),
    FOREIGN KEY (workspace_id,user_id) REFERENCES memberships
);
CREATE TABLE recovery_codes (
    workspace_id uuid NOT NULL,
    user_id uuid NOT NULL,
    code_hash bytea NOT NULL CHECK(octet_length(code_hash)=32),
    PRIMARY KEY (workspace_id,user_id,code_hash),
    FOREIGN KEY (workspace_id,user_id) REFERENCES totp_factors ON DELETE CASCADE
);
CREATE TABLE totp_setups (
    session_hash bytea PRIMARY KEY REFERENCES sessions(token_hash) ON DELETE CASCADE,
    secret_ciphertext bytea NOT NULL CHECK(octet_length(secret_ciphertext)>28),
    key_version integer NOT NULL DEFAULT 1 CHECK(key_version>0),
    expires_at timestamptz NOT NULL,
    attempts integer NOT NULL DEFAULT 0 CHECK(attempts>=0)
);
CREATE TABLE login_challenges (
    token_hash bytea PRIMARY KEY CHECK(octet_length(token_hash)=32),
    workspace_id uuid NOT NULL,
    user_id uuid NOT NULL,
    auth_version bigint NOT NULL,
    enrollment_ciphertext bytea CHECK(octet_length(enrollment_ciphertext)>28),
    key_version integer NOT NULL DEFAULT 1 CHECK(key_version>0),
    expires_at timestamptz NOT NULL,
    attempts integer NOT NULL DEFAULT 0 CHECK(attempts>=0),
    FOREIGN KEY (workspace_id,user_id) REFERENCES memberships
);
CREATE INDEX login_challenge_expiry ON login_challenges(expires_at);
CREATE INDEX login_challenge_account ON login_challenges(workspace_id,user_id);

-- Preserve the existing project activity stream. Only workspace events
-- have no project. Never store credentials, tokens or raw payloads here.
ALTER TABLE audit_log
    ALTER COLUMN project_id DROP NOT NULL,
    ADD COLUMN category text NOT NULL DEFAULT 'project' CHECK (category IN ('workspace','people','security','project','transfer')),
    ADD COLUMN subject text NOT NULL DEFAULT '' CHECK(length(subject)<=300),
    ADD COLUMN detail text NOT NULL DEFAULT '' CHECK(length(detail)<=500);
CREATE INDEX audit_timeline ON audit_log(workspace_id,created_at DESC,id DESC);
-- +goose StatementBegin
CREATE FUNCTION reject_audit_change() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'Audit entries are append only';
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER preserve_audit BEFORE UPDATE OR DELETE ON audit_log
    FOR EACH ROW EXECUTE FUNCTION reject_audit_change();

-- +goose Down
-- Downgrades must not silently remove an enrolled second factor, a policy
-- or workspace history. Restore a pre-upgrade backup for a used deployment.
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT FROM totp_factors) OR EXISTS (SELECT FROM workspaces WHERE require_totp)
       OR EXISTS (SELECT FROM audit_log WHERE project_id IS NULL OR category <> 'project' OR subject<>'' OR detail<>'')
       OR EXISTS (SELECT FROM account_handoffs) OR EXISTS (SELECT FROM account_requests) THEN
        RAISE EXCEPTION 'Restore the pre-upgrade backup to downgrade an active M7 workspace';
    END IF;
END;
$$;
-- +goose StatementEnd
DROP TRIGGER preserve_audit ON audit_log;
DROP FUNCTION reject_audit_change();
DROP INDEX audit_timeline;
ALTER TABLE audit_log ALTER COLUMN project_id SET NOT NULL, DROP COLUMN category, DROP COLUMN subject, DROP COLUMN detail;
DROP TABLE login_challenges, totp_setups, recovery_codes, totp_factors, account_requests, account_handoffs;
DELETE FROM role_permissions WHERE permission IN ('project.manage','csv.import','csv.export');
ALTER TABLE sessions DROP COLUMN auth_version, DROP COLUMN second_factor;
ALTER TABLE memberships DROP COLUMN version, DROP COLUMN auth_version, DROP COLUMN last_active_at;
ALTER TABLE workspaces DROP COLUMN version, DROP COLUMN timezone, DROP COLUMN week_start, DROP COLUMN require_totp, DROP COLUMN join_domain;
