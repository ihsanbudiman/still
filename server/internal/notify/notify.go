// Package notify delivers in-app events in the same transaction as their source.
package notify

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"

	"still/internal/access"
)

type Event struct {
	IssueID     string   `json:"issue_id,omitempty"`
	DocID       string   `json:"doc_id,omitempty"`
	CommentID   string   `json:"comment_id,omitempty"`
	Kind        string   `json:"kind"`
	ReplyTo     string   `json:"reply_to,omitempty"`
	AssignedTo  string   `json:"assigned_to,omitempty"`
	OwnerID     string   `json:"owner_id,omitempty"`
	AlsoOwnerID string   `json:"also_owner_id,omitempty"`
	Mentions    []string `json:"mentions,omitempty"`
	AlsoWatchID string   `json:"also_watch_id,omitempty"`
	Watch       bool     `json:"watch"`
}

func Send(ctx context.Context, db pgx.Tx, actor access.Actor, project string, e Event) error {
	return Batch(ctx, db, actor, project, []Event{e})
}

// Each batch entry represents one event. Recipients may qualify for several
// reasons, but get the most specific one in a single inbox row.
func Batch(ctx context.Context, db pgx.Tx, actor access.Actor, project string, events []Event) error {
	if len(events) == 0 {
		return nil
	}
	data, err := json.Marshal(events)
	if err != nil {
		return err
	}
	_, err = db.Exec(ctx, `
 WITH events AS (
   SELECT row_number() OVER () AS seq, e.*
   FROM jsonb_to_recordset($4::jsonb) AS e(issue_id uuid,doc_id uuid,comment_id uuid,
      kind text,reply_to uuid,assigned_to uuid,owner_id uuid,also_owner_id uuid,mentions uuid[],watch boolean,also_watch_id uuid)
 ), candidates AS (
   SELECT seq,unnest(mentions) AS recipient,1 AS priority,'mention' AS reason FROM events
   UNION ALL SELECT seq,reply_to,2,'reply' FROM events WHERE reply_to IS NOT NULL
   UNION ALL SELECT seq,assigned_to,3,'assigned' FROM events WHERE assigned_to IS NOT NULL
   UNION ALL SELECT seq,owner_id,4,kind FROM events WHERE owner_id IS NOT NULL
   UNION ALL SELECT seq,also_owner_id,4,kind FROM events WHERE also_owner_id IS NOT NULL
   UNION ALL SELECT e.seq,w.user_id,5,e.kind FROM events e
     JOIN issue_watchers w ON w.project_id=$2 AND w.issue_id IN(e.issue_id,e.also_watch_id) WHERE e.watch
 ), recipients AS (
   SELECT DISTINCT ON (seq,recipient) seq,recipient,reason
   FROM candidates WHERE recipient<>$3 ORDER BY seq,recipient,priority
 )
 INSERT INTO notifications(workspace_id,project_id,actor_id,recipient_id,issue_id,doc_id,comment_id,kind)
 SELECT $1,$2,$3,r.recipient,e.issue_id,e.doc_id,e.comment_id,r.reason
 FROM recipients r JOIN events e ON r.seq=e.seq
 JOIN projects p ON p.workspace_id=$1 AND p.id=$2
 JOIN memberships m ON m.workspace_id=p.workspace_id AND m.user_id=r.recipient AND m.active
 JOIN users u ON u.id=m.user_id AND u.kind='person'
 JOIN role_permissions rp ON rp.role=m.role AND rp.permission='project.read'
 WHERE p.visibility='workspace' OR EXISTS(
    SELECT FROM project_access a WHERE a.project_id=p.id AND a.user_id=m.user_id)
 ORDER BY e.seq,r.recipient`, actor.WorkspaceID, project, actor.UserID, data)
	return err
}
