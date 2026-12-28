-- +goose Up
-- Extend project auto-pickup with full workflow column transitions and an
-- optional reviewer agent loop (To do -> In progress -> In review -> Done, or
-- back to In progress for rework until approved or max_review_rounds is hit).
ALTER TABLE project_agent_auto_pickup
    ADD COLUMN in_progress_column_id uuid,
    ADD COLUMN review_column_id uuid,
    ADD COLUMN done_column_id uuid,
    ADD COLUMN reviewer_agent_id uuid,
    ADD COLUMN max_review_rounds integer NOT NULL DEFAULT 3 CHECK (max_review_rounds BETWEEN 1 AND 10),
    ADD COLUMN merge_on_approve boolean NOT NULL DEFAULT false;

ALTER TABLE project_agent_auto_pickup
    ADD CONSTRAINT project_agent_auto_pickup_in_progress_column_fkey
        FOREIGN KEY (project_id, in_progress_column_id) REFERENCES columns (project_id, id),
    ADD CONSTRAINT project_agent_auto_pickup_review_column_fkey
        FOREIGN KEY (project_id, review_column_id) REFERENCES columns (project_id, id),
    ADD CONSTRAINT project_agent_auto_pickup_done_column_fkey
        FOREIGN KEY (project_id, done_column_id) REFERENCES columns (project_id, id),
    ADD CONSTRAINT project_agent_auto_pickup_reviewer_agent_fkey
        FOREIGN KEY (workspace_id, reviewer_agent_id) REFERENCES agent_profiles (workspace_id, id),
    ADD CONSTRAINT project_agent_auto_pickup_reviewer_columns_check
        CHECK (reviewer_agent_id IS NULL OR (in_progress_column_id IS NOT NULL AND review_column_id IS NOT NULL AND done_column_id IS NOT NULL)),
    ADD CONSTRAINT project_agent_auto_pickup_distinct_review_column_check
        CHECK (review_column_id IS NULL OR (
            (column_id IS NULL OR review_column_id <> column_id)
            AND (in_progress_column_id IS NULL OR review_column_id <> in_progress_column_id)
        ));

-- Distinguish worker vs review sessions and record review verdicts/rounds.
ALTER TABLE agent_sessions
    ADD COLUMN role text NOT NULL DEFAULT 'worker' CHECK (role IN ('worker', 'review')),
    ADD COLUMN review_verdict text CHECK (review_verdict IS NULL OR review_verdict IN ('approved', 'changes_requested')),
    ADD COLUMN review_round integer NOT NULL DEFAULT 0 CHECK (review_round >= 0);

-- Keep auto-pickup column references consistent when columns are deleted or
-- change done/non-done category.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION release_auto_pickup_column() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        UPDATE project_agent_auto_pickup
        SET enabled = CASE WHEN column_id = OLD.id THEN false ELSE enabled END,
            column_id = CASE WHEN column_id = OLD.id THEN NULL ELSE column_id END,
            in_progress_column_id = CASE WHEN in_progress_column_id = OLD.id THEN NULL ELSE in_progress_column_id END,
            review_column_id = CASE WHEN review_column_id = OLD.id THEN NULL ELSE review_column_id END,
            done_column_id = CASE WHEN done_column_id = OLD.id THEN NULL ELSE done_column_id END,
            reviewer_agent_id = CASE
                WHEN in_progress_column_id = OLD.id OR review_column_id = OLD.id OR done_column_id = OLD.id THEN NULL
                ELSE reviewer_agent_id
            END,
            updated_at = statement_timestamp()
        WHERE project_id = OLD.project_id
          AND (column_id = OLD.id OR in_progress_column_id = OLD.id OR review_column_id = OLD.id OR done_column_id = OLD.id);
        RETURN OLD;
    END IF;

    IF NEW.category = 'done' AND OLD.category <> 'done' THEN
        UPDATE project_agent_auto_pickup
        SET enabled = CASE WHEN column_id = OLD.id THEN false ELSE enabled END,
            column_id = CASE WHEN column_id = OLD.id THEN NULL ELSE column_id END,
            in_progress_column_id = CASE WHEN in_progress_column_id = OLD.id THEN NULL ELSE in_progress_column_id END,
            review_column_id = CASE WHEN review_column_id = OLD.id THEN NULL ELSE review_column_id END,
            reviewer_agent_id = CASE
                WHEN in_progress_column_id = OLD.id OR review_column_id = OLD.id THEN NULL
                ELSE reviewer_agent_id
            END,
            updated_at = statement_timestamp()
        WHERE project_id = OLD.project_id
          AND (column_id = OLD.id OR in_progress_column_id = OLD.id OR review_column_id = OLD.id);
    ELSIF NEW.category <> 'done' AND OLD.category = 'done' THEN
        UPDATE project_agent_auto_pickup
        SET done_column_id = NULL,
            reviewer_agent_id = NULL,
            updated_at = statement_timestamp()
        WHERE project_id = OLD.project_id AND done_column_id = OLD.id;
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd

DROP TRIGGER auto_pickup_column_done ON columns;
CREATE TRIGGER auto_pickup_column_category AFTER UPDATE OF category ON columns
    FOR EACH ROW WHEN ((NEW.category = 'done') <> (OLD.category = 'done'))
    EXECUTE FUNCTION release_auto_pickup_column();

-- +goose Down
DROP TRIGGER auto_pickup_column_category ON columns;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION release_auto_pickup_column() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE project_agent_auto_pickup SET enabled = false, column_id = NULL, updated_at = statement_timestamp()
    WHERE project_id = OLD.project_id AND column_id = OLD.id;
    IF TG_OP = 'DELETE' THEN
        RETURN OLD;
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER auto_pickup_column_done AFTER UPDATE OF category ON columns
    FOR EACH ROW WHEN (NEW.category = 'done' AND OLD.category <> 'done')
    EXECUTE FUNCTION release_auto_pickup_column();

ALTER TABLE agent_sessions
    DROP COLUMN review_round,
    DROP COLUMN review_verdict,
    DROP COLUMN role;

ALTER TABLE project_agent_auto_pickup
    DROP CONSTRAINT project_agent_auto_pickup_distinct_review_column_check,
    DROP CONSTRAINT project_agent_auto_pickup_reviewer_columns_check,
    DROP CONSTRAINT project_agent_auto_pickup_reviewer_agent_fkey,
    DROP CONSTRAINT project_agent_auto_pickup_done_column_fkey,
    DROP CONSTRAINT project_agent_auto_pickup_review_column_fkey,
    DROP CONSTRAINT project_agent_auto_pickup_in_progress_column_fkey,
    DROP COLUMN merge_on_approve,
    DROP COLUMN max_review_rounds,
    DROP COLUMN reviewer_agent_id,
    DROP COLUMN done_column_id,
    DROP COLUMN review_column_id,
    DROP COLUMN in_progress_column_id;
