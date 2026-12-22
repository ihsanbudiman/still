\set ON_ERROR_STOP on

-- Disposable load project. Synthetic rows are kept separate from normal workflows.
BEGIN;
INSERT INTO projects(workspace_id,key,name,lead_id,visibility,next_issue_no)
SELECT w.id,'LOAD','Zzz large project',u.id,'private',10501
FROM workspaces w JOIN users u ON u.email='admin@still.test' WHERE w.name='Still browser tests';
INSERT INTO project_access(workspace_id,project_id,user_id)
SELECT workspace_id,id,lead_id FROM projects WHERE key='LOAD';
INSERT INTO boards(project_id,name,kind,is_default) SELECT id,'Flow','flow',true FROM projects WHERE key='LOAD';
INSERT INTO columns(project_id,name,position,category,color)
SELECT p.id,c.name,c.position,c.category,c.color FROM projects p JOIN projects src ON src.key='WR'
JOIN columns c ON c.project_id=src.id WHERE p.key='LOAD';
INSERT INTO issues(workspace_id,project_id,number,title,type,priority,column_id,assignee_id,reporter_id,rank,done_at,points,flagged)
SELECT p.workspace_id,p.id,n,'Workspace inspection task ' || n,
 CASE WHEN n%3=0 THEN 'story' WHEN n%3=1 THEN 'task' ELSE 'bug' END,
 CASE WHEN n%8=0 THEN 'high' ELSE 'medium' END,
 c.id, CASE WHEN n%3=0 THEN NULL ELSE p.lead_id END, p.lead_id,n*65536,
 CASE WHEN c.category='done' THEN now() END,n%10,n%55=0
FROM projects p CROSS JOIN generate_series(1,10000) n
JOIN columns c ON c.position=((n-1)%4)
WHERE p.key='LOAD' AND p.id=c.project_id;
-- Spread the final five hundred cards across distinct epics. The board has
-- the same 10,000 cards and can also exercise sparse grouped rendering.
INSERT INTO issues(workspace_id,project_id,number,title,type,priority,column_id,reporter_id,rank)
SELECT p.workspace_id,p.id,n,'Inspection group ' || n,'epic','medium',c.id,p.lead_id,n*65536
FROM projects p JOIN columns c ON c.project_id=p.id AND c.position=0
CROSS JOIN generate_series(10001,10500) n
WHERE p.key='LOAD';
UPDATE issues i SET parent_id=e.id
FROM issues e JOIN projects p ON p.id=e.project_id AND p.key='LOAD'
WHERE e.number BETWEEN 10001 AND 10500 AND i.project_id=e.project_id AND i.number=e.number-500;
ANALYZE issues;
COMMIT;
