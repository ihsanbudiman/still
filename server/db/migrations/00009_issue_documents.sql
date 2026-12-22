-- +goose Up
CREATE TABLE issue_documents (
    project_id uuid NOT NULL,
    issue_id uuid NOT NULL,
    body_version bigint NOT NULL CHECK (body_version > 0),
    body jsonb NOT NULL,
    description text NOT NULL,
    PRIMARY KEY (project_id, issue_id, body_version),
    FOREIGN KEY (project_id, issue_id) REFERENCES issues (project_id, id)
);

-- +goose StatementBegin
CREATE FUNCTION reject_issue_document_change() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'Issue documents are append only';
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER preserve_issue_documents BEFORE UPDATE OR DELETE OR TRUNCATE ON issue_documents
    FOR EACH STATEMENT EXECUTE FUNCTION reject_issue_document_change();

-- +goose StatementBegin
CREATE FUNCTION capture_issue_document() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'UPDATE' AND NEW.body_version <= OLD.body_version THEN
        IF NEW.body_version = OLD.body_version AND NEW.body = OLD.body AND NEW.description = OLD.description THEN
            RETURN NULL;
        END IF;
        RAISE EXCEPTION 'Issue document changes require a newer body version';
    END IF;
    INSERT INTO issue_documents (project_id,issue_id,body_version,body,description)
        VALUES (NEW.project_id,NEW.id,NEW.body_version,NEW.body,NEW.description);
    RETURN NULL;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER capture_issue_document AFTER INSERT OR UPDATE OF body,body_version,description ON issues
    FOR EACH ROW EXECUTE FUNCTION capture_issue_document();

-- Installing the trigger first holds off issue writes through the backfill.
-- Preserve the current version even for restorable issues, not older versions
-- guessed from live data. Pre-upgrade snapshots remain their own authority.
INSERT INTO issue_documents (project_id,issue_id,body_version,body,description)
    SELECT project_id,id,body_version,body,description FROM issues;

-- Only explicit references from Record use the document store. Timeline and
-- placement reads stay on issue_history, without either document join.
CREATE VIEW issue_history_full AS
SELECT h.id,h.workspace_id,h.project_id,h.issue_id,h.actor_id,h.source,h.action,h.issue_key,h.title,
    CASE WHEN prev.issue_id IS NULL THEN h.before_state
         ELSE (h.before_state - '_body_ref') || jsonb_build_object('body',prev.body,'description',prev.description) END AS before_state,
    CASE WHEN curr.issue_id IS NULL THEN h.after_state
         ELSE (h.after_state - '_body_ref') || jsonb_build_object('body',curr.body,'description',curr.description) END AS after_state,
    h.created_at
FROM issue_history h
LEFT JOIN issue_documents prev ON prev.project_id=h.project_id AND prev.issue_id=h.issue_id
    AND prev.body_version=CASE WHEN h.before_state @> '{"_body_ref":true}' AND NOT (h.before_state ? 'body')
        THEN (h.before_state->>'body_version')::bigint END
LEFT JOIN issue_documents curr ON curr.project_id=h.project_id AND curr.issue_id=h.issue_id
    AND curr.body_version=CASE WHEN h.after_state @> '{"_body_ref":true}' AND NOT (h.after_state ? 'body')
        THEN (h.after_state->>'body_version')::bigint END;

-- +goose Down
LOCK TABLE issues, issue_history IN ACCESS EXCLUSIVE MODE;
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT FROM issue_history WHERE before_state ? '_body_ref' OR after_state ? '_body_ref') THEN
        RAISE EXCEPTION 'Restore the pre-upgrade backup to downgrade compact issue history';
    END IF;
END;
$$;
-- +goose StatementEnd
DROP VIEW issue_history_full;
DROP TRIGGER capture_issue_document ON issues;
DROP FUNCTION capture_issue_document();
DROP TABLE issue_documents;
DROP FUNCTION reject_issue_document_change();
