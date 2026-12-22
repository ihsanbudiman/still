-- +goose Up
INSERT INTO role_permissions (role,permission) VALUES
    ('admin','sprint.manage'), ('member','sprint.manage');

CREATE TABLE sprints (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    project_id uuid NOT NULL,
    name text NOT NULL CHECK (name = btrim(name) AND length(name) BETWEEN 1 AND 100 AND name !~ '[[:cntrl:]]'),
    goal text NOT NULL DEFAULT '' CHECK (length(goal) <= 2000),
    state text NOT NULL DEFAULT 'planned' CHECK (state IN ('planned','active','completed')),
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    start_date date,
    end_date date,
    timezone text NOT NULL CHECK (length(timezone) BETWEEN 1 AND 100),
    non_working_days integer[] NOT NULL DEFAULT '{6,7}',
    tracking text NOT NULL DEFAULT 'tracked' CHECK (tracking IN ('tracked','untracked')),
    event_seq bigint NOT NULL DEFAULT 0 CHECK (event_seq >= 0),
    started_at timestamptz,
    baseline_at timestamptz,
    completed_at timestamptz,
    UNIQUE (project_id,id),
    FOREIGN KEY (workspace_id,project_id) REFERENCES projects (workspace_id,id),
    CHECK ((start_date IS NULL) = (end_date IS NULL) AND start_date <= end_date),
    CHECK (state = 'planned' OR start_date IS NOT NULL),
    CHECK ((state = 'planned') = (started_at IS NULL)
       AND (state = 'planned') = (baseline_at IS NULL)
       AND (state = 'completed') = (completed_at IS NOT NULL)
       AND started_at <= baseline_at AND baseline_at <= completed_at),
    -- Store the canonical (sorted, distinct) ISO weekday set, including {}.
    CHECK (non_working_days = array_remove(ARRAY[
        CASE WHEN 1 = ANY(non_working_days) THEN 1 END,
        CASE WHEN 2 = ANY(non_working_days) THEN 2 END,
        CASE WHEN 3 = ANY(non_working_days) THEN 3 END,
        CASE WHEN 4 = ANY(non_working_days) THEN 4 END,
        CASE WHEN 5 = ANY(non_working_days) THEN 5 END,
        CASE WHEN 6 = ANY(non_working_days) THEN 6 END,
        CASE WHEN 7 = ANY(non_working_days) THEN 7 END], NULL))
);
CREATE UNIQUE INDEX sprints_name ON sprints (project_id,lower(name));
CREATE UNIQUE INDEX sprints_active ON sprints (project_id) WHERE state='active';

ALTER TABLE issues
    ADD COLUMN sprint_id uuid,
    ADD CONSTRAINT issues_sprint_card CHECK (sprint_id IS NULL OR type IN ('story','task','bug')),
    ADD FOREIGN KEY (project_id,sprint_id) REFERENCES sprints (project_id,id);
CREATE INDEX issues_sprint ON issues (project_id,sprint_id,rank) WHERE deleted_at IS NULL;
CREATE INDEX issues_sprint_deleted ON issues (project_id,sprint_id) WHERE deleted_at IS NOT NULL AND sprint_id IS NOT NULL;

CREATE TABLE sprint_baseline (
    workspace_id uuid NOT NULL,
    project_id uuid NOT NULL,
    sprint_id uuid NOT NULL,
    issue_id uuid NOT NULL,
    actor_id uuid NOT NULL,
    source text NOT NULL,
    action text NOT NULL,
    occurred_at timestamptz NOT NULL,
    state jsonb NOT NULL CHECK (jsonb_typeof(state)='object'),
    PRIMARY KEY (sprint_id,issue_id),
    FOREIGN KEY (workspace_id,project_id) REFERENCES projects (workspace_id,id),
    FOREIGN KEY (project_id,sprint_id) REFERENCES sprints (project_id,id),
    FOREIGN KEY (project_id,issue_id) REFERENCES issues (project_id,id),
    FOREIGN KEY (workspace_id,actor_id) REFERENCES memberships
);

CREATE TABLE sprint_events (
    workspace_id uuid NOT NULL,
    project_id uuid NOT NULL,
    sprint_id uuid NOT NULL,
    seq bigint NOT NULL CHECK (seq > 0),
    issue_id uuid NOT NULL,
    actor_id uuid NOT NULL,
    source text NOT NULL,
    action text NOT NULL CHECK (action IN ('add','remove','estimate','complete','reopen')),
    occurred_at timestamptz NOT NULL,
    before_state jsonb CHECK (jsonb_typeof(before_state)='object'),
    after_state jsonb CHECK (jsonb_typeof(after_state)='object'),
    CHECK ((action='add') = (before_state IS NULL) AND (action='remove') = (after_state IS NULL)),
    PRIMARY KEY (sprint_id,seq),
    FOREIGN KEY (workspace_id,project_id) REFERENCES projects (workspace_id,id),
    FOREIGN KEY (project_id,sprint_id) REFERENCES sprints (project_id,id),
    FOREIGN KEY (project_id,issue_id) REFERENCES issues (project_id,id),
    FOREIGN KEY (workspace_id,actor_id) REFERENCES memberships
);

-- +goose Down
DROP TABLE sprint_events, sprint_baseline;
ALTER TABLE issues DROP COLUMN sprint_id;
DROP TABLE sprints;
DELETE FROM role_permissions WHERE permission='sprint.manage';
