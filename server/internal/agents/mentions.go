package agents

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"still/internal/access"
	"still/internal/api"
	"still/internal/auth"
	"still/internal/change"
	"still/internal/richtext"
)

// TriggerFromComment lets a new issue comment that mentions an agent start its
// work, or answer its question. It runs in the comment's transaction and never
// refuses the comment: what it could not do is in the result. The result is nil
// when no agent is mentioned, or when a program wrote the comment: starting
// paid work on real code needs a person's own decision, and an agent that
// mentions another one must not start it.
func (s *Service) TriggerFromComment(ctx context.Context, tx *change.Tx, issue string, mentions []string, body api.RichText, plain string) (*api.AgentTriggerResult, error) {
	if len(mentions) == 0 || !auth.IsBrowser(ctx) || change.Source(ctx, "api") != "api" {
		return nil, nil
	}
	// The first agent in the text gets the work.
	rows, err := tx.DB().Query(ctx, `SELECT a.id,u.name,u.avatar_color`+allowedAgents+`AND a.id=ANY($3::uuid[])
		AND EXISTS(SELECT FROM users me WHERE me.id=$4 AND me.kind='person')
		ORDER BY array_position($3::uuid[],a.id)`, tx.Actor.WorkspaceID, tx.ProjectID, mentions, tx.Actor.UserID)
	if err != nil {
		return nil, err
	}
	found, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (api.Agent, error) {
		var a api.Agent
		err := row.Scan(&a.Id, &a.Name, &a.AvatarColor)
		return a, err
	})
	if err != nil || len(found) == 0 {
		return nil, err
	}
	out := &api.AgentTriggerResult{Status: api.AgentTriggerSkipped, Agent: found[0]}
	name := out.Agent.Name
	status, err := access.Check(ctx, tx.DB(), tx.Actor, tx.ProjectID, issueWrite)
	if err != nil {
		return nil, err
	}
	if status != 0 {
		out.Message = "You need permission to edit issues to start " + name + "."
		return out, nil
	}
	text, err := mentionText(ctx, tx, body, plain, out.Agent.Id)
	if err != nil {
		return nil, err
	}

	var session, agent, agentName string
	var state api.AgentSessionState
	err = tx.DB().QueryRow(ctx, `SELECT s.id,s.agent_id,u.name,s.state FROM agent_sessions s JOIN users u ON u.id=s.agent_id
		WHERE s.project_id=$1 AND s.issue_id=$2 AND s.`+unfinished, tx.ProjectID, issue).Scan(&session, &agent, &agentName, &state)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		started, err := s.startSessionWith(ctx, tx, issue, out.Agent.Id, text, startOptions{
			verb: "Delegated to", suffix: " from a comment", action: "agent.delegated", origin: api.AgentSessionOriginComment,
		})
		if reason, refused := change.Reason(err); refused {
			out.Message = reason
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		out.Status, out.SessionId, out.Message = api.AgentTriggerStarted, &started.Session.Id, "Started "+name+"."
		if len(found) > 1 {
			out.Message += " Only one agent can work on an issue at a time."
		}
		return out, nil
	case err != nil:
		return nil, err
	}
	out.SessionId = &session
	switch {
	case agent != out.Agent.Id:
		out.Message = agentName + " is already working on this issue. Stop that session first."
	case state != api.AgentSessionNeedsReply:
		out.Message = name + " is already working on this issue."
	case text == "":
		out.Message = "Write a reply after @" + name + " to continue the session."
	default:
		if err := postReply(ctx, tx, session, text); err != nil {
			return nil, err
		}
		out.Status, out.Message = api.AgentTriggerReplied, "Replied to "+name+" and resumed the session."
	}
	return out, nil
}

var mentionToken = regexp.MustCompile(`[ \t]*\{\{mention:([0-9a-f-]{36})\}\}[ \t]*`)

// mentionText turns a comment into instructions for one agent: Markdown without
// the agent's own mention, and with the names of the others.
func mentionText(ctx context.Context, tx *change.Tx, body api.RichText, plain, agent string) (string, error) {
	plain = strings.TrimSpace(strings.ReplaceAll(plain, "\uFFFC", " "))
	if plain == "" {
		return "", nil // Only mentions, issues and files.
	}
	text, err := richtext.ToMarkdown(body)
	if err != nil {
		return clip(plain), nil
	}
	ids := []string{}
	for _, m := range mentionToken.FindAllStringSubmatch(text, -1) {
		ids = append(ids, m[1])
	}
	rows, err := tx.DB().Query(ctx, `SELECT u.id::text,u.name FROM users u JOIN memberships m ON m.user_id=u.id AND m.workspace_id=$1
		WHERE u.id::text=ANY($2::text[])`, tx.Actor.WorkspaceID, ids)
	if err != nil {
		return "", err
	}
	names := map[string]string{}
	var id, name string
	if _, err := pgx.ForEachRow(rows, []any{&id, &name}, func() error { names[id] = name; return nil }); err != nil {
		return "", err
	}
	// A space that Markdown would trim is written as an entity.
	text = strings.ReplaceAll(text, "&#32;", " ")
	text = mentionToken.ReplaceAllStringFunc(text, func(token string) string {
		id := mentionToken.FindStringSubmatch(token)[1]
		if id == agent {
			return " "
		}
		name, known := names[id]
		if !known {
			name = "someone"
		}
		return strings.Replace(token, "{{mention:"+id+"}}", "@"+name, 1)
	})
	return clip(text), nil
}

func clip(text string) string {
	text = strings.Map(func(r rune) rune {
		if r == 0 || r == '\uFFFC' {
			return -1
		}
		return r
	}, text)
	for {
		// Empty paragraphs around the text.
		next := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(text), "<br>"), "<br>"))
		if next == text {
			break
		}
		text = next
	}
	if utf8.RuneCountInString(text) > promptLimit {
		text = string([]rune(text)[:promptLimit-1]) + "…"
	}
	return text
}
