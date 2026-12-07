-- 028: rewrite times stored in a circle's local zone as UTC.
--
-- Until the store opened SQLite with _timezone=UTC, the driver wrote each
-- time.Time with Go's String() in whatever zone it carried, so times
-- computed in a circle's zone were stored as local wall clock, such as
-- "2026-12-07 09:00:00 -0800 PST". SQL compares these as text against
-- CURRENT_TIMESTAMP (UTC), so events fired early or late by the offset, and
-- zones with a numeric abbreviation ("+0545 +0545") could not be read back
-- at all. issues.opens_at, issues.deadline, scheduler_events.scheduled_at
-- and settings.start_datetime were written from a circle's zone; the
-- expiry and sent_at columns below from time.Now(), which is local time on
-- a host whose zone is not UTC. Other columns come from CURRENT_TIMESTAMP.
--
-- Each value in Go's String() form that is not already "+0000 UTC"
-- (including "+0000 GMT" and a trailing monotonic "m=+…") becomes the same
-- instant in the driver's UTC form, "YYYY-MM-DD HH:MM:SS[.fraction] +0000
-- UTC", keeping the fraction digits.

CREATE TEMP TABLE utc_fix AS
WITH raw AS (
    SELECT 'issues' AS tbl, 'opens_at' AS col, rowid AS rid, opens_at AS v FROM issues
    UNION ALL SELECT 'issues', 'deadline', rowid, deadline FROM issues
    UNION ALL SELECT 'settings', 'start_datetime', rowid, start_datetime FROM settings
    UNION ALL SELECT 'scheduler_events', 'scheduled_at', rowid, scheduled_at FROM scheduler_events
    UNION ALL SELECT 'auth_tokens', 'expires_at', rowid, expires_at FROM auth_tokens
    UNION ALL SELECT 'sessions', 'expires_at', rowid, expires_at FROM sessions
    UNION ALL SELECT 'email_log', 'sent_at', rowid, sent_at FROM email_log
), local AS (
    SELECT tbl, col, rid, v, substr(v, 12) AS rest FROM raw
    WHERE v GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9]:[0-9][0-9]* [+-][0-9][0-9][0-9][0-9] *'
      AND v NOT GLOB '* +0000 UTC'
), parts AS (
    -- t is the clock with its fraction ("06:49:30.085942125"), o the
    -- offset ("-0800").
    SELECT tbl, col, rid, v, substr(rest, 1, instr(rest, ' ') - 1) AS t,
           substr(rest, instr(rest, ' ') + 1, 5) AS o FROM local
)
SELECT tbl, col, rid,
       strftime('%Y-%m-%d %H:%M:%S', substr(v, 1, 10) || ' ' || substr(t, 1, 8)
                || substr(o, 1, 3) || ':' || substr(o, 4, 2))
       || substr(t, 9) || ' +0000 UTC' AS utc
FROM parts
WHERE utc IS NOT NULL;

UPDATE issues SET opens_at = (
    SELECT utc FROM utc_fix f
    WHERE f.tbl = 'issues' AND f.col = 'opens_at' AND f.rid = issues.rowid
) WHERE rowid IN (SELECT rid FROM utc_fix WHERE tbl = 'issues' AND col = 'opens_at');

UPDATE issues SET deadline = (
    SELECT utc FROM utc_fix f
    WHERE f.tbl = 'issues' AND f.col = 'deadline' AND f.rid = issues.rowid
) WHERE rowid IN (SELECT rid FROM utc_fix WHERE tbl = 'issues' AND col = 'deadline');

UPDATE settings SET start_datetime = (
    SELECT utc FROM utc_fix f
    WHERE f.tbl = 'settings' AND f.rid = settings.rowid
) WHERE rowid IN (SELECT rid FROM utc_fix WHERE tbl = 'settings');

UPDATE auth_tokens SET expires_at = (
    SELECT utc FROM utc_fix f
    WHERE f.tbl = 'auth_tokens' AND f.rid = auth_tokens.rowid
) WHERE rowid IN (SELECT rid FROM utc_fix WHERE tbl = 'auth_tokens');

UPDATE sessions SET expires_at = (
    SELECT utc FROM utc_fix f
    WHERE f.tbl = 'sessions' AND f.rid = sessions.rowid
) WHERE rowid IN (SELECT rid FROM utc_fix WHERE tbl = 'sessions');

UPDATE email_log SET sent_at = (
    SELECT utc FROM utc_fix f
    WHERE f.tbl = 'email_log' AND f.rid = email_log.rowid
) WHERE rowid IN (SELECT rid FROM utc_fix WHERE tbl = 'email_log');

-- UNIQUE(issue_id, event_type, scheduled_at) and ux_scheduler_events_daily
-- compare the text, so one instant may sit in several rows written in
-- different zones. Those rows collapse into the lowest id: it inherits a
-- firing from any of them, so a fired event can't fire again, and email_log
-- rows follow it.
CREATE TEMP TABLE event_dup AS
WITH ev AS (
    SELECT e.id, e.issue_id, e.event_type, e.fired_at,
           COALESCE(f.utc, e.scheduled_at) AS at
    FROM scheduler_events e
    LEFT JOIN utc_fix f ON f.tbl = 'scheduler_events' AND f.rid = e.rowid
), keep AS (
    SELECT issue_id, event_type, at, MIN(id) AS keep_id,
           MAX(fired_at) AS fired_at
    FROM ev GROUP BY issue_id, event_type, at HAVING COUNT(*) > 1
)
SELECT ev.id AS drop_id, keep.keep_id, keep.fired_at
FROM ev JOIN keep
  ON ev.issue_id IS keep.issue_id AND ev.event_type = keep.event_type
 AND ev.at = keep.at AND ev.id <> keep.keep_id;

-- Each copy may have logged a send to the same member, and
-- idx_email_log_scheduler_event_user_type allows one row per (event, user,
-- type). The row that moves or stays on the surviving event is a sent one
-- if any was sent; the others keep their history but drop the event link.
WITH moved AS (
    SELECT l.id, l.status, l.user_id, l.type,
           COALESCE(d.keep_id, l.scheduler_event_id) AS event_id
    FROM email_log l
    LEFT JOIN event_dup d ON d.drop_id = l.scheduler_event_id
    WHERE l.user_id IS NOT NULL
      AND (d.drop_id IS NOT NULL
           OR l.scheduler_event_id IN (SELECT keep_id FROM event_dup))
), ranked AS (
    SELECT id, ROW_NUMBER() OVER (
        PARTITION BY event_id, user_id, type
        ORDER BY status = 'sent' DESC, id
    ) AS rn
    FROM moved
)
UPDATE email_log SET scheduler_event_id = NULL
WHERE id IN (SELECT id FROM ranked WHERE rn > 1);

UPDATE email_log SET scheduler_event_id = (
    SELECT keep_id FROM event_dup WHERE drop_id = email_log.scheduler_event_id
) WHERE scheduler_event_id IN (SELECT drop_id FROM event_dup);

UPDATE scheduler_events SET fired_at = (
    SELECT fired_at FROM event_dup WHERE keep_id = scheduler_events.id LIMIT 1
) WHERE fired_at IS NULL AND id IN (SELECT keep_id FROM event_dup);

DELETE FROM scheduler_events WHERE id IN (SELECT drop_id FROM event_dup);

UPDATE scheduler_events SET scheduled_at = (
    SELECT utc FROM utc_fix f
    WHERE f.tbl = 'scheduler_events' AND f.rid = scheduler_events.rowid
) WHERE rowid IN (SELECT rid FROM utc_fix WHERE tbl = 'scheduler_events');

DROP TABLE utc_fix;
DROP TABLE event_dup;
