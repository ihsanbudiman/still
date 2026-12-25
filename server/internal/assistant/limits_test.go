package assistant

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"still/internal/access"
	"still/internal/api"
	"still/internal/llm"
)

func settingsActor(workspaceID, userID string) access.Actor {
	return access.Actor{WorkspaceID: workspaceID, UserID: userID}
}

func (s *settingsSite) enableChecked(model string, daily int, monthly int64) {
	s.t.Helper()
	fp := settingsFingerprint(s.cfg.Provider, s.cfg.BaseURL, model)
	s.exec(`INSERT INTO ai_settings(workspace_id,enabled,model,checked_fingerprint,checked_at,
		daily_messages_per_user,monthly_tokens,token_max_days,version)
		VALUES($1,true,$2,$3,now(),$4,$5,90,1)
		ON CONFLICT (workspace_id) DO UPDATE SET enabled=true,model=EXCLUDED.model,
		checked_fingerprint=EXCLUDED.checked_fingerprint,checked_at=EXCLUDED.checked_at,
		daily_messages_per_user=EXCLUDED.daily_messages_per_user,monthly_tokens=EXCLUDED.monthly_tokens`,
		s.ws, model, fp, daily, monthly)
}

func TestLimitDailyExactConcurrent(t *testing.T) {
	s := settingsSetup(t, "anthropic")
	s.enableChecked("test-model", 5, 1_000_000)
	d := Deps{Pool: s.db, Config: s.cfg, Provider: s.provider}
	actor := settingsActor(s.ws, s.owner)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	start := make(chan struct{})
	var wg sync.WaitGroup
	var mu sync.Mutex
	successes, dailyLimited := 0, 0
	var other []error
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			err := d.reserve(ctx, actor)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				successes++
			case errors.Is(err, errLimitDaily):
				dailyLimited++
			default:
				other = append(other, err)
			}
		}()
	}
	close(start)
	wg.Wait()
	if len(other) != 0 {
		t.Fatalf("unexpected reserve errors: %v", other)
	}
	if successes != 5 || dailyLimited != 15 {
		t.Fatalf("want 5 successes and 15 daily limits, got %d and %d", successes, dailyLimited)
	}
	if n := s.value(`SELECT count(*) FROM ai_usage WHERE workspace_id=$1 AND user_id=$2 AND messages=1`, s.ws, s.owner); n != "5" {
		t.Fatalf("want 5 counted messages, got %s", n)
	}
	status, err := d.status(ctx, actor)
	if err != nil {
		t.Fatal(err)
	}
	if status.Reason == nil || *status.Reason != api.DailyLimit || status.MessagesLeftToday != 0 {
		t.Fatalf("wrong status after daily limit: %+v", status)
	}
}

func TestLimitReserveStatesAndMonthlyLimit(t *testing.T) {
	s := settingsSetup(t, "anthropic")
	d := Deps{Pool: s.db, Config: s.cfg, Provider: s.provider}
	actor := settingsActor(s.ws, s.owner)
	other := settingsActor(s.ws, s.member)
	ctx := t.Context()

	if err := (Deps{Pool: s.db}).reserve(ctx, actor); !errors.Is(err, errNotConfigured) {
		t.Fatalf("want errNotConfigured, got %v", err)
	}
	if err := d.reserve(ctx, actor); !errors.Is(err, errDisabled) {
		t.Fatalf("want errDisabled for default off switch, got %v", err)
	}

	s.enableChecked("test-model", 100, 100)
	if err := d.recordUsage(ctx, other, "anthropic", "test-model", llm.Usage{Input: 60, Output: 40}); err != nil {
		t.Fatal(err)
	}
	if err := d.reserve(ctx, actor); !errors.Is(err, errLimitMonthly) {
		t.Fatalf("want errLimitMonthly, got %v", err)
	}
	if n := s.value(`SELECT count(*) FROM ai_usage WHERE workspace_id=$1 AND user_id=$2 AND messages>0`, s.ws, s.owner); n != "0" {
		t.Fatalf("monthly-limited reserve counted a message: %s", n)
	}
	status, err := d.status(ctx, actor)
	if err != nil {
		t.Fatal(err)
	}
	if status.Reason == nil || *status.Reason != api.MonthlyLimit {
		t.Fatalf("wrong monthly status: %+v", status)
	}

	s.exec(`UPDATE ai_settings SET monthly_tokens=200 WHERE workspace_id=$1`, s.ws)
	if err := d.reserve(ctx, actor); err != nil {
		t.Fatalf("reserve below monthly limit failed: %v", err)
	}
	if err := d.recordUsage(ctx, actor, "anthropic", "test-model", llm.Usage{Input: 50, Output: 60}); err != nil {
		t.Fatal(err)
	}
	if err := d.reserve(ctx, actor); !errors.Is(err, errLimitMonthly) {
		t.Fatalf("want errLimitMonthly after exceeding, got %v", err)
	}
	if n := s.value(`SELECT count(*) FROM ai_usage WHERE workspace_id=$1 AND user_id=$2 AND messages>0`, s.ws, s.owner); n != "1" {
		t.Fatalf("want exactly one counted message, got %s", n)
	}

	if err := d.recordUsage(ctx, other, "anthropic", "test-model", llm.Usage{Input: -5, Output: -3}); err != nil {
		t.Fatal(err)
	}
	if n := s.value(`SELECT count(*) FROM ai_usage WHERE workspace_id=$1 AND user_id=$2 AND input_tokens=0
		AND output_tokens=0 AND messages=0 AND provider='anthropic' AND model='test-model'`, s.ws, s.member); n != "1" {
		t.Fatalf("negative usage was not clamped or stored with messages=0: %s", n)
	}
	if n := s.value(`SELECT count(*) FROM ai_usage WHERE workspace_id=$1 AND messages=0`, s.ws); n != "3" {
		t.Fatalf("recordUsage should always store messages=0: %s", n)
	}
}

func TestLimitMonthDayBoundaryTimezone(t *testing.T) {
	s := settingsSetup(t, "anthropic")
	s.exec(`UPDATE workspaces SET timezone='Pacific/Kiritimati' WHERE id=$1`, s.ws)
	s.enableChecked("test-model", 10, 10_000)
	d := Deps{Pool: s.db, Config: s.cfg, Provider: s.provider}
	actor := settingsActor(s.ws, s.owner)
	ctx := t.Context()

	var now time.Time
	if err := s.db.QueryRow(ctx, `SELECT statement_timestamp()`).Scan(&now); err != nil {
		t.Fatal(err)
	}
	loc, err := time.LoadLocation("Pacific/Kiritimati")
	if err != nil {
		t.Fatal(err)
	}
	dayStart, _ := settingsDayBounds(now, loc)
	monthStart, _ := settingsMonthBounds(now, loc)
	excludeDay := dayStart.Add(-time.Second)
	includeDay := dayStart.Add(time.Second)
	if includeDay.After(now) {
		includeDay = now
	}
	excludeMonth := monthStart.Add(-time.Second)
	includeMonth := monthStart.Add(time.Second)
	if includeMonth.After(now) {
		includeMonth = now
	}
	s.exec(`INSERT INTO ai_usage(workspace_id,user_id,messages,created_at) VALUES($1,$2,1,$3)`,
		s.ws, s.owner, excludeDay)
	s.exec(`INSERT INTO ai_usage(workspace_id,user_id,messages,created_at) VALUES($1,$2,2,$3)`,
		s.ws, s.owner, includeDay)
	s.exec(`INSERT INTO ai_usage(workspace_id,user_id,input_tokens,created_at) VALUES($1,$2,1000,$3)`,
		s.ws, s.owner, excludeMonth)
	s.exec(`INSERT INTO ai_usage(workspace_id,user_id,input_tokens,output_tokens,created_at) VALUES($1,$2,100,50,$3)`,
		s.ws, s.owner, includeMonth)

	status, err := d.status(ctx, actor)
	if err != nil {
		t.Fatal(err)
	}
	if status.MessagesLeftToday != 8 || status.Reason != nil || !status.Enabled ||
		!status.Configured || status.Provider != "anthropic" || status.Model != "test-model" {
		t.Fatalf("day boundary in workspace timezone wrong: %+v", status)
	}
	if err := d.reserve(ctx, actor); err != nil {
		t.Fatalf("reserve near boundary failed: %v", err)
	}
	status, err = d.status(ctx, actor)
	if err != nil {
		t.Fatal(err)
	}
	if status.MessagesLeftToday != 7 {
		t.Fatalf("reserve did not use workspace day: %+v", status)
	}

	usage := settingsDecode[api.AiUsage](t, s.get(s.owner, "/admin/ai/usage"), 200)
	if usage.Month != now.In(loc).Format("2006-01") || usage.InputTokens != 100 ||
		usage.OutputTokens != 50 || usage.MonthlyTokens != 10_000 {
		t.Fatalf("month boundary in workspace timezone wrong: %+v", usage)
	}
}

func TestUsageReportsPeopleAndDeactivated(t *testing.T) {
	s := settingsSetup(t, "anthropic")
	gone := s.person("gone", "member")
	s.exec(`UPDATE memberships SET active=false WHERE workspace_id=$1 AND user_id=$2`, s.ws, gone)
	// Current timestamp is inside the current month in every timezone.
	s.exec(`INSERT INTO ai_usage(workspace_id,user_id,input_tokens,output_tokens,messages)
		VALUES($1,$2,10,5,0),($1,$3,100,50,2),($1,$4,30,20,1)`,
		s.ws, s.owner, s.member, gone)

	settingsExpect(t, s.get("", "/admin/ai/usage"), 401)
	settingsExpect(t, s.get(s.member, "/admin/ai/usage"), 403)
	usage := settingsDecode[api.AiUsage](t, s.get(s.owner, "/admin/ai/usage"), 200)
	if usage.InputTokens != 140 || usage.OutputTokens != 75 || usage.MonthlyTokens != 5_000_000 {
		t.Fatalf("wrong totals: %+v", usage)
	}
	if len(usage.People) != 3 {
		t.Fatalf("want 3 people including deactivated, got %+v", usage.People)
	}
	if usage.People[0].User.Id != s.member || usage.People[0].InputTokens != 100 ||
		usage.People[0].OutputTokens != 50 || usage.People[0].Messages != 2 {
		t.Fatalf("wrong first person: %+v", usage.People[0])
	}
	if usage.People[1].User.Id != gone || usage.People[1].Messages != 1 {
		t.Fatalf("deactivated person missing or unsorted: %+v", usage.People)
	}
	if usage.People[2].User.Id != s.owner || usage.People[2].InputTokens != 10 {
		t.Fatalf("wrong last person: %+v", usage.People[2])
	}
	if usage.Month != time.Now().In(settingsMustLocation(t, "Asia/Jakarta")).Format("2006-01") {
		t.Fatalf("wrong month: %s", usage.Month)
	}
}

func settingsMustLocation(t *testing.T, timezone string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(timezone)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}
