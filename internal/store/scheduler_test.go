package store

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestEnsureDailyEventDedupes pins the fix for duplicate daily events:
// UNIQUE(issue_id, event_type, scheduled_at) never held for issue-less rows
// because SQLite treats NULLs as distinct inside UNIQUE constraints, so the
// old plain INSERT stacked a duplicate on every scheduler tick. Dedupe now
// comes from EnsureDailyEvent's INSERT OR IGNORE against the partial unique
// index added in migration 020.
func TestEnsureDailyEventDedupes(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	midnight := time.Date(2026, 7, 14, 0, 0, 0, 0, time.UTC)

	for range 3 {
		require.NoError(t, s.EnsureDailyEvent(ctx, "comment_digest", midnight))
	}

	assert.Equal(t, 1, countPendingByType(t, s, "comment_digest"),
		"repeat scheduling must not stack duplicate daily events")

	// A different midnight is a different event — the index must not
	// collapse consecutive days into one.
	require.NoError(t, s.EnsureDailyEvent(
		ctx, "comment_digest", midnight.AddDate(0, 0, 1)))

	assert.Equal(t, 2, countPendingByType(t, s, "comment_digest"),
		"the next day's event must still be schedulable")
}

// TestApplyScheduleRollsBackEventReplacement proves the schedule editor's
// multi-row writes are all-or-nothing. A replacement insert that fails must
// restore the old deadline/event, and a failed next-round re-pin must restore
// its old event, draft dates, and answering-window setting.
func TestApplyScheduleRollsBackEventReplacement(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	now := time.Now().UTC()

	oldDeadline := now.AddDate(0, 0, 7)
	issueID, err := s.CreateIssue(ctx, 1, nil, int(now.Month()), now.Year(), now, oldDeadline)
	require.NoError(t, err)
	require.NoError(t, s.SetIssueStatus(ctx, issueID, "collecting"))
	require.NoError(t, s.CreateSchedulerEvent(ctx, &issueID, "auto_close", oldDeadline))

	newDeadline := now.AddDate(0, 0, 10)
	_, err = s.ApplySchedule(ctx, ScheduleUpdate{
		GroupID:         1,
		CurrentIssueID:  &issueID,
		CurrentDeadline: &newDeadline,
		CurrentEvents: []SchedulerEventSpec{
			{EventType: "auto_close", ScheduledAt: newDeadline},
			// The CHECK constraint fails after the old event was deleted.
			{EventType: "not_an_event", ScheduledAt: newDeadline},
		},
	})
	require.Error(t, err)

	unchanged, err := s.GetIssueByID(ctx, issueID)
	require.NoError(t, err)
	assert.True(t, unchanged.Deadline.Equal(oldDeadline),
		"failed replacement rolls the deadline back")

	pending, err := s.GetPendingEvents(ctx)
	require.NoError(t, err)
	require.Len(t, pending, 1)
	assert.Equal(t, "auto_close", pending[0].EventType)
	assert.True(t, pending[0].ScheduledAt.Equal(oldDeadline),
		"failed replacement restores the original event")

	oldOpen := now.AddDate(0, 1, 0)
	oldClose := oldOpen.AddDate(0, 0, 7)
	draftID, err := s.CreateIssue(ctx, 1, nil,
		int(oldOpen.Month()), oldOpen.Year(), oldOpen, oldClose)
	require.NoError(t, err)
	require.NoError(t, s.CreateSchedulerEvent(ctx, &draftID,
		"create_next_issue", oldOpen))

	newOpen := oldOpen.AddDate(0, 0, 3)
	newClose := newOpen.AddDate(0, 0, 10)
	// A fired historical row at the requested instant forces the replacement
	// insert to violate UNIQUE(issue_id, event_type, scheduled_at).
	require.NoError(t, s.CreateSchedulerEvent(ctx, &draftID,
		"create_next_issue", newOpen))
	events, err := s.GetPendingEvents(ctx)
	require.NoError(t, err)
	var historicalID int64
	for _, ev := range events {
		if ev.IssueID != nil && *ev.IssueID == draftID && ev.ScheduledAt.Equal(newOpen) {
			historicalID = ev.ID
		}
	}
	require.NotZero(t, historicalID)
	require.NoError(t, s.MarkEventFired(ctx, historicalID, false))

	settingsBefore, err := s.GetSettings(ctx, 1)
	require.NoError(t, err)
	_, err = s.ApplySchedule(ctx, ScheduleUpdate{
		GroupID:    1,
		NextOpen:   &newOpen,
		NextClose:  &newClose,
		NextMonth:  int(newOpen.Month()),
		NextYear:   newOpen.Year(),
		WindowDays: 10,
	})
	require.Error(t, err)

	draft, err := s.GetIssueByID(ctx, draftID)
	require.NoError(t, err)
	assert.True(t, draft.OpensAt.Equal(oldOpen), "failed re-pin restores the draft open")
	assert.True(t, draft.Deadline.Equal(oldClose), "failed re-pin restores the draft close")

	settingsAfter, err := s.GetSettings(ctx, 1)
	require.NoError(t, err)
	assert.Equal(t, settingsBefore.SubmissionWindowDays, settingsAfter.SubmissionWindowDays,
		"failed re-pin restores the answering window")

	pending, err = s.GetPendingEvents(ctx)
	require.NoError(t, err)
	foundOldOpen := false
	for _, ev := range pending {
		if ev.IssueID != nil && *ev.IssueID == draftID &&
			ev.EventType == "create_next_issue" && ev.ScheduledAt.Equal(oldOpen) {
			foundOldOpen = true
		}
	}
	assert.True(t, foundOldOpen, "failed re-pin restores the original queued opening")
}

func TestNextAvailableIssueLabelIgnoresOnlyTheRequestedDraft(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	open := time.Date(2026, 7, 15, 9, 0, 0, 0, time.UTC)
	deadline := open.AddDate(0, 0, 7)

	publishedID, err := s.CreateIssue(ctx, 1, nil, 7, 2026, open, deadline)
	require.NoError(t, err)
	require.NoError(t, s.SetIssueStatus(ctx, publishedID, "published"))

	// Older releases labeled every biweekly round with its open month, so an
	// upcoming draft could already collide with a published edition. Because
	// the draft is newer, the old LIMIT 1 query saw only the excluded row and
	// incorrectly declared July free.
	draftID, err := s.CreateIssue(ctx, 1, nil, 7, 2026,
		open.AddDate(0, 0, 14), deadline.AddDate(0, 0, 14))
	require.NoError(t, err)

	month, year, err := s.NextAvailableIssueLabel(ctx, 1, draftID, 7, 2026)
	require.NoError(t, err)
	assert.Equal(t, 8, month)
	assert.Equal(t, 2026, year)
}

// TestRequeueIssueEventsReArmsFiredRows pins the launch wizard's retry
// contract: replacing an issue's lifecycle must survive a collision with an
// already-fired row at the same (issue_id, event_type, scheduled_at).
// Deleting fired rows is not an option — email_log references them — so the
// requeue re-arms the colliding row in place instead of failing the UNIQUE
// constraint, while stale pending rows from the earlier attempt are dropped.
func TestRequeueIssueEventsReArmsFiredRows(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	now := time.Now().UTC()

	deadline := now.AddDate(0, 0, 7)
	issueID, err := s.CreateIssue(ctx, 1, nil,
		int(now.Month()), now.Year(), now, deadline)
	require.NoError(t, err)

	// A previous wizard attempt queued the lifecycle; its auto_close fired,
	// and a pending reminder was left behind.
	require.NoError(t, s.CreateSchedulerEvent(ctx, &issueID, "auto_close", deadline))
	require.NoError(t, s.CreateSchedulerEvent(ctx, &issueID,
		"reminder_1", now.AddDate(0, 0, 4)))

	pending, err := s.GetPendingEvents(ctx)
	require.NoError(t, err)

	for _, ev := range pending {
		if ev.EventType == "auto_close" {
			require.NoError(t, s.MarkEventFired(ctx, ev.ID, false))
		}
	}

	// The retry re-submits the identical schedule.
	require.NoError(t, s.RequeueIssueEvents(ctx, issueID, []SchedulerEventSpec{
		{EventType: "auto_close", ScheduledAt: deadline},
		{EventType: "reminder_2", ScheduledAt: now.AddDate(0, 0, 6)},
	}))

	assert.Equal(t, 1, countPendingByType(t, s, "auto_close"),
		"a fired auto_close at the same instant is re-armed, not a constraint failure")
	assert.Equal(t, 1, countPendingByType(t, s, "reminder_2"))
	assert.Equal(t, 0, countPendingByType(t, s, "reminder_1"),
		"stale pending events from the earlier attempt are dropped")
}

// countPendingByType counts unfired scheduler events of one type.
func countPendingByType(t *testing.T, s *Store, eventType string) int {
	t.Helper()

	pending, err := s.GetPendingEvents(context.Background())
	require.NoError(t, err)

	count := 0

	for _, ev := range pending {
		if ev.EventType == eventType {
			count++
		}
	}

	return count
}

// TestLocalZoneTimesStoreAsUTC pins the store to UTC on write. Times built
// in a circle's zone used to be stored as local wall clock, so the text
// comparisons against CURRENT_TIMESTAMP fired Los Angeles events early and
// Auckland events late, and zones with a numeric abbreviation ("+0545")
// were written in a form the driver could not scan back.
func TestLocalZoneTimesStoreAsUTC(t *testing.T) {
	ctx := context.Background()

	for _, tz := range []string{"America/Los_Angeles", "Pacific/Auckland", "Asia/Kathmandu"} {
		t.Run(tz, func(t *testing.T) {
			s := newTestStore(t)
			loc, err := time.LoadLocation(tz)
			require.NoError(t, err)

			_, err = s.write.ExecContext(ctx,
				"UPDATE settings SET timezone = ? WHERE group_id = 1", tz)
			require.NoError(t, err)

			opened := time.Now().Add(-time.Hour).In(loc)
			issueID, err := s.CreateIssue(ctx, 1, nil, 1, 2026, opened, opened.Add(72*time.Hour))
			require.NoError(t, err)

			require.NoError(t, s.CreateSchedulerEvent(ctx, &issueID, "reminder_1",
				time.Now().Add(-time.Hour).In(loc)))
			require.NoError(t, s.CreateSchedulerEvent(ctx, &issueID, "reminder_2",
				time.Now().Add(time.Hour).In(loc)))

			overdue, err := s.GetOverdueEvents(ctx)
			require.NoError(t, err)
			require.Len(t, overdue, 1, "only the event an hour ago is due")
			assert.Equal(t, "reminder_1", overdue[0].EventType)

			issues, err := s.ListIssues(ctx, 1, nil)
			require.NoError(t, err, "issues must scan back")
			require.Len(t, issues, 1)
			assert.True(t, issues[0].OpensAt.Equal(opened))
			assert.Equal(t, tz, issues[0].Deadline.Location().String(),
				"issue times come back in the circle's zone, so pages show its calendar day")

			active, err := s.HasActiveIssue(ctx, 1)
			require.NoError(t, err)
			assert.True(t, active, "a draft that opened an hour ago is active")
		})
	}
}

// TestMigration028RewritesLocalTimes feeds migration 028 the forms the old
// driver default wrote, including an unreadable numeric-abbreviation zone
// and the same instant queued twice in different zones.
func TestMigration028RewritesLocalTimes(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	now := time.Now().UTC()
	issueID, err := s.CreateIssue(ctx, 1, nil, 1, 2026, now, now)
	require.NoError(t, err)

	_, err = s.write.ExecContext(ctx,
		`UPDATE issues SET opens_at = '2026-12-07 20:34:30.1975 +0545 +0545',
		 deadline = '2026-12-07 09:00:00 -0800 PST' WHERE id = ?`, issueID)
	require.NoError(t, err)

	// One instant (17:00 UTC) as Los Angeles, Auckland and London text;
	// the Auckland copy already fired. Both the Los Angeles and Auckland
	// copies logged an email to the same member, and only Auckland's sent.
	_, err = s.write.ExecContext(ctx,
		`INSERT INTO scheduler_events (id, issue_id, event_type, scheduled_at, fired_at) VALUES
		 (10, ?, 'auto_close', '2026-12-07 09:00:00 -0800 PST', NULL),
		 (11, ?, 'auto_close', '2026-12-08 06:00:00 +1300 NZDT', '2026-12-07 17:00:01'),
		 (12, ?, 'reminder_1', '2026-12-06 09:00:00 +0000 UTC', NULL),
		 (13, ?, 'auto_close', '2026-12-07 17:00:00 +0000 GMT', NULL)`,
		issueID, issueID, issueID, issueID)
	require.NoError(t, err)

	userID := seedUser(t, s, "a", "a@example.com")
	_, err = s.write.ExecContext(ctx,
		`INSERT INTO email_log (id, user_id, type, scheduler_event_id, status) VALUES
		 (1, ?, 'reminder', 10, 'failed'),
		 (2, ?, 'reminder', 11, 'sent')`, userID, userID)
	require.NoError(t, err)

	_, err = s.write.ExecContext(ctx, "DELETE FROM schema_migrations WHERE version = 28")
	require.NoError(t, err)
	require.NoError(t, s.RunMigrations(ctx))

	var opens, deadline string
	require.NoError(t, s.write.QueryRowContext(ctx,
		"SELECT CAST(opens_at AS TEXT), CAST(deadline AS TEXT) FROM issues WHERE id = ?",
		issueID).Scan(&opens, &deadline))
	assert.Equal(t, "2026-12-07 14:49:30.1975 +0000 UTC", opens)
	assert.Equal(t, "2026-12-07 17:00:00 +0000 UTC", deadline)

	issues, err := s.ListIssues(ctx, 1, nil)
	require.NoError(t, err, "the +0545 row scans after the migration")
	require.Len(t, issues, 1)

	rows, err := s.write.QueryContext(ctx,
		`SELECT id, CAST(scheduled_at AS TEXT), fired_at IS NOT NULL
		 FROM scheduler_events WHERE issue_id = ? ORDER BY id`, issueID)
	require.NoError(t, err)

	defer rows.Close()

	var got []string

	for rows.Next() {
		var (
			id    int64
			at    string
			fired bool
		)

		require.NoError(t, rows.Scan(&id, &at, &fired))
		got = append(got, fmt.Sprintf("%d %s fired=%v", id, at, fired))
	}

	require.NoError(t, rows.Err())
	assert.Equal(t, []string{
		"10 2026-12-07 17:00:00 +0000 UTC fired=true",
		"12 2026-12-06 09:00:00 +0000 UTC fired=false",
	}, got, "duplicates collapse into the lowest id and keep the firing")

	var links string
	require.NoError(t, s.write.QueryRowContext(ctx,
		`SELECT group_concat(id || ':' || COALESCE(scheduler_event_id, 'none'), ' ')
		 FROM (SELECT * FROM email_log ORDER BY id)`).Scan(&links))
	assert.Equal(t, "1:none 2:10", links,
		"the sent row follows the surviving event; the other keeps its history unlinked")
}
