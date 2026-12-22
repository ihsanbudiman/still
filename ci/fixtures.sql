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
), cards AS (
    SELECT samples.*,
        CASE WHEN number = 11 THEN 'Cancel a refund after selling the last item. The balance should return to zero.' ELSE '' END AS description
    FROM samples
)
INSERT INTO issues (workspace_id, project_id, number, title, description, body, type, priority,
                    column_id, assignee_id, reporter_id, rank, done_at)
SELECT p.workspace_id, p.id, s.number, s.title, s.description,
    CASE WHEN s.description = '' THEN '{"type":"doc","content":[{"type":"paragraph"}]}'::jsonb
         ELSE jsonb_build_object('type','doc','content',jsonb_build_array(
             jsonb_build_object('type','paragraph','content',jsonb_build_array(jsonb_build_object('type','text','text',s.description))))) END,
    s.kind, s.priority, c.id, u.id, p.lead_id, s.seq * 65536,
    CASE WHEN c.category = 'done' THEN now() END
FROM cards s JOIN columns c ON s.position = c.position
JOIN projects p ON p.id = c.project_id JOIN users u ON u.email = s.assignee || '@still.test';

-- Reproduce the release plan's two Sprint 24 series with a frozen closing instant.
-- Reuse the synthetic WR identities without changing the current board or assignments.
INSERT INTO sprints (workspace_id,project_id,name,state,start_date,end_date,timezone,
    event_seq,started_at,baseline_at,completed_at)
SELECT workspace_id,id,'Sprint 24','completed','2026-12-14','2026-12-25','UTC',6,
    '2026-12-14 09:00Z','2026-12-14 09:00Z','2026-12-22 18:00Z'
FROM projects WHERE key='WR';

WITH sample(number,points) AS (VALUES
    (11,8),(14,5),(16,5),(25,3),(6,5),(7,2),(13,1),(19,2),(5,5),
    (10,3),(9,1),(15,2)
), cards AS (
    SELECT s.workspace_id,s.project_id,s.id AS sprint_id,i.id AS issue_id,p.lead_id,
      i.number,jsonb_build_object('id',i.id,'key',p.key||'-'||i.number,'type',i.type,
        'title',i.title,'points',sample.points,'done',false,'columnName','To do') AS state
    FROM sample JOIN issues i USING(number)
    JOIN projects p ON p.id=i.project_id
    JOIN sprints s ON s.project_id=p.id
    WHERE p.key='WR' AND s.name='Sprint 24'
), baseline AS (
    INSERT INTO sprint_baseline (workspace_id,project_id,sprint_id,issue_id,actor_id,source,action,occurred_at,state)
    SELECT workspace_id,project_id,sprint_id,issue_id,lead_id,'fixture','start','2026-12-14 09:00Z',state
    FROM cards WHERE number NOT IN (10,9,15)
), events(seq,number,action,days) AS (VALUES
    (1,14,'remove',1),(2,10,'add',2),(3,13,'complete',3),
    (4,6,'complete',4),(5,9,'add',7),(6,15,'add',8)
)
INSERT INTO sprint_events (workspace_id,project_id,sprint_id,seq,issue_id,actor_id,
    source,action,occurred_at,before_state,after_state)
SELECT workspace_id,project_id,sprint_id,seq,issue_id,lead_id,'fixture',action,
    timestamptz '2026-12-14 11:00Z'+days*interval '1 day',
    CASE WHEN action <> 'add' THEN state END,
    CASE action WHEN 'add' THEN state
      WHEN 'complete' THEN state || '{"done":true,"columnName":"Done"}'::jsonb END
FROM cards JOIN events USING(number);

-- Imported and scheduled history can legitimately lack an effective baseline.
INSERT INTO sprints (workspace_id,project_id,name,state,start_date,end_date,timezone,tracking,
    started_at,baseline_at,completed_at)
SELECT p.workspace_id,p.id,s.name,'completed',s.start_date,s.start_date+13,'UTC',s.tracking,
    s.start_date-interval '1 day',s.start_date,s.start_date+interval '13 days'
FROM projects p CROSS JOIN (VALUES ('Sprint 22',date '2026-11-16','untracked'),
    ('Sprint 23',date '2026-11-30','tracked')) s(name,start_date,tracking) WHERE p.key='WR';

-- More than one calendar window and more than one change page for the same issue.
WITH long_sprint AS (
    INSERT INTO sprints (workspace_id,project_id,name,state,start_date,end_date,timezone,
        event_seq,started_at,baseline_at,completed_at)
    SELECT workspace_id,id,'Archive','completed','2024-02-28','2025-04-04','UTC',101,
        '2024-02-28 09:00Z','2024-02-28 09:00Z','2025-04-04 18:00Z'
    FROM projects WHERE key='WR' RETURNING *
), baseline AS (
    INSERT INTO sprint_baseline (workspace_id,project_id,sprint_id,issue_id,actor_id,source,action,occurred_at,state)
    SELECT s.workspace_id,s.project_id,s.id,i.id,i.reporter_id,'fixture','start',s.started_at,
        jsonb_build_object('id',i.id,'key','WR-11','type',i.type,'title',i.title,'points',1,
            'done',false,'columnName','To do')
    FROM long_sprint s JOIN issues i ON i.project_id=s.project_id AND i.number=11
    RETURNING *
)
INSERT INTO sprint_events (workspace_id,project_id,sprint_id,seq,issue_id,actor_id,
    source,action,occurred_at,before_state,after_state)
SELECT workspace_id,project_id,sprint_id,n,issue_id,actor_id,source,'estimate',
    occurred_at+n*interval '3 days',
    state || jsonb_build_object('points',1+(n-1)%2),state || jsonb_build_object('points',1+n%2)
FROM baseline CROSS JOIN generate_series(1,101) n;

COMMIT;
