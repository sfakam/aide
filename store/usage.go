package store

import (
	"fmt"
	"time"
)

// UsageEvent is the cost and tokens of one Claude invocation.
type UsageEvent struct {
	At               time.Time
	Source           string // "agent" or "worker"
	Name             string // agent or worker id
	Model            string // the model that cost the most, if reported
	CostUSD          float64
	InputTokens      int
	OutputTokens     int
	CacheReadTokens  int
	CacheWriteTokens int
	DurationMs       int64
	IsError          bool
}

// TaskRun is one finished run of a scheduled task.
type TaskRun struct {
	TaskID     string    `json:"-"`
	StartedAt  time.Time `json:"at"`
	DurationMs int64     `json:"duration_ms"`
	Status     string    `json:"status"` // "ok", "error" or "timeout"
	Error      string    `json:"error,omitempty"`
}

const usageSchema = `
CREATE TABLE IF NOT EXISTS usage_events (
	at                 TEXT NOT NULL,
	source             TEXT NOT NULL,
	name               TEXT NOT NULL,
	model              TEXT NOT NULL DEFAULT '',
	cost_usd           REAL NOT NULL DEFAULT 0,
	input_tokens       INTEGER NOT NULL DEFAULT 0,
	output_tokens      INTEGER NOT NULL DEFAULT 0,
	cache_read_tokens  INTEGER NOT NULL DEFAULT 0,
	cache_write_tokens INTEGER NOT NULL DEFAULT 0,
	duration_ms        INTEGER NOT NULL DEFAULT 0,
	is_error           INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS usage_events_at ON usage_events (at);
CREATE TABLE IF NOT EXISTS task_runs (
	task_id     TEXT NOT NULL,
	started_at  TEXT NOT NULL,
	duration_ms INTEGER NOT NULL,
	status      TEXT NOT NULL,
	error       TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS task_runs_task ON task_runs (task_id, started_at);`

// Times are stored as UTC RFC 3339, so text order is time order.
func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// RecordUsage saves one invocation's usage.
func (s *Store) RecordUsage(e UsageEvent) error {
	_, err := s.db.Exec(`INSERT INTO usage_events VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
		stamp(e.At), e.Source, e.Name, e.Model, e.CostUSD, e.InputTokens, e.OutputTokens,
		e.CacheReadTokens, e.CacheWriteTokens, e.DurationMs, e.IsError)
	if err != nil {
		return fmt.Errorf("record usage: %w", err)
	}
	return nil
}

// UsageEvents returns every recorded invocation, oldest first. A home setup
// makes a few thousand a month, small enough to aggregate in memory.
func (s *Store) UsageEvents() ([]UsageEvent, error) {
	rows, err := s.db.Query(`SELECT * FROM usage_events ORDER BY at`)
	if err != nil {
		return nil, fmt.Errorf("usage events: %w", err)
	}
	defer rows.Close()
	var out []UsageEvent
	for rows.Next() {
		var e UsageEvent
		var at string
		if err := rows.Scan(&at, &e.Source, &e.Name, &e.Model, &e.CostUSD, &e.InputTokens, &e.OutputTokens,
			&e.CacheReadTokens, &e.CacheWriteTokens, &e.DurationMs, &e.IsError); err != nil {
			return nil, fmt.Errorf("usage events: %w", err)
		}
		if e.At, err = time.Parse(time.RFC3339, at); err != nil {
			return nil, fmt.Errorf("usage events: %w", err)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// RecordTaskRun saves one finished task run.
func (s *Store) RecordTaskRun(r TaskRun) error {
	_, err := s.db.Exec(`INSERT INTO task_runs VALUES (?,?,?,?,?)`,
		r.TaskID, stamp(r.StartedAt), r.DurationMs, r.Status, r.Error)
	if err != nil {
		return fmt.Errorf("record task run: %w", err)
	}
	return nil
}

// TaskRunsSince returns runs started at or after since, oldest first.
func (s *Store) TaskRunsSince(since time.Time) ([]TaskRun, error) {
	rows, err := s.db.Query(`SELECT * FROM task_runs WHERE started_at >= ? ORDER BY started_at`, stamp(since))
	if err != nil {
		return nil, fmt.Errorf("task runs: %w", err)
	}
	defer rows.Close()
	var out []TaskRun
	for rows.Next() {
		var r TaskRun
		var at string
		if err := rows.Scan(&r.TaskID, &at, &r.DurationMs, &r.Status, &r.Error); err != nil {
			return nil, fmt.Errorf("task runs: %w", err)
		}
		if r.StartedAt, err = time.Parse(time.RFC3339, at); err != nil {
			return nil, fmt.Errorf("task runs: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
