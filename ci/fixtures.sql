\set ON_ERROR_STOP on
BEGIN;
DO $$
BEGIN
    IF (SELECT count(*) FROM workspaces) <> 1
        OR NOT EXISTS (SELECT FROM workspaces WHERE name = 'Still browser tests')
        OR (SELECT count(*) FROM users) <> 1
        OR NOT EXISTS (SELECT FROM users WHERE email = 'josé@still.test')
        OR EXISTS (SELECT FROM projects) THEN
        RAISE EXCEPTION 'Expected a freshly bootstrapped test database';
    END IF;
END
$$;

-- Only the disposable test stack runs this file. Each run uses a random password.
WITH people(email, name, role) AS (VALUES
    ('admin@still.test', 'Rani Putri', 'admin'),
    ('member@still.test', 'Maya Hartono', 'member'),
    ('viewer@still.test', 'Tom Becker', 'viewer'),
    ('designer@still.test', 'Bagus Santoso', 'member'),
    ('other@still.test', 'Dewi Lestari', 'member')
), added AS (
    INSERT INTO users (email, name, password_hash)
    SELECT p.email, p.name, u.password_hash FROM people p
    CROSS JOIN users u WHERE u.email = 'josé@still.test'
    RETURNING id, email
)
INSERT INTO memberships (workspace_id, user_id, role)
SELECT w.id, a.id, p.role FROM added a JOIN people p USING (email) CROSS JOIN workspaces w;

INSERT INTO projects (workspace_id, key, name, lead_id, color, visibility, next_issue_no)
SELECT w.id, 'WR', 'Warung POS', u.id, '#5d8a82', 'private', 26
FROM workspaces w CROSS JOIN users u WHERE u.email = 'admin@still.test';

INSERT INTO project_access (workspace_id, project_id, user_id)
SELECT p.workspace_id, p.id, u.id FROM projects p CROSS JOIN users u
WHERE u.email <> 'josé@still.test';

INSERT INTO boards (project_id, name, kind, is_default)
SELECT id, 'Team board', 'flow', true FROM projects;

INSERT INTO columns (project_id, name, category, color, position)
SELECT p.id, c.* FROM projects p CROSS JOIN (VALUES
    ('To do','todo','#888784',0),
    ('In progress','active','#b4873e',1),
    ('In review','active','#816290',2),
    ('Done','done','#507e68',3)
) AS c(name,category,color,position);

WITH samples (number, title, kind, priority, position, assignee, seq) AS (VALUES
    (11, 'Stock goes negative when a refund is cancelled', 'bug','high',0,'member',1),
    (14, '58 mm printers cut off the tax line','bug','high',0,'viewer',2),
    (16, 'Reprint any receipt from the last 90 days','story','lowest',0,'admin',3),
    (25, 'Update the privacy notice for 2027','task','medium',0,'admin',4),
    (6, 'Sync queued sales in the order they were made','story','high',1,'member',5),
    (7, 'Duplicate sale appears after reconnecting twice','bug','highest',1,'designer',6),
    (13, 'Send a receipt over WhatsApp','story','high',1,'admin',7),
    (19, 'Write permission rules for cashier and manager','task','medium',1,'admin',8),
    (5, 'Queue sales on the device when the connection drops','story','highest',2,'designer',9),
    (10, 'Low-stock alert per product','story','medium',2,'admin',10),
    (9, 'Move stock between branches','story','high',3,'member',11),
    (15, 'Choose the default receipt template','task','low',3,'admin',12)
)
INSERT INTO issues (workspace_id, project_id, number, title, description, type, priority,
                    column_id, assignee_id, reporter_id, rank, done_at)
SELECT p.workspace_id, p.id, s.number, s.title,
    CASE WHEN s.number = 11 THEN 'Cancel a refund after selling the last item. The balance should return to zero.' ELSE '' END,
    s.kind, s.priority, c.id, u.id, p.lead_id, s.seq * 65536,
    CASE WHEN c.category = 'done' THEN now() END
FROM samples s JOIN columns c ON s.position = c.position
JOIN projects p ON p.id = c.project_id JOIN users u ON u.email = s.assignee || '@still.test';

UPDATE issues SET body=jsonb_build_object('type','doc','content',jsonb_build_array(
    jsonb_build_object('type','paragraph','content',jsonb_build_array(jsonb_build_object('type','text','text',description)))))
WHERE description <> '';

COMMIT;
