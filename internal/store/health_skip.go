package store

import (
	"database/sql"
	"errors"
	"strings"
)

// SourceHealthLimit caps source_health rows.
const SourceHealthLimit = 512

// SourceHealth tracks consecutive and cumulative playback outcomes per source.
type SourceHealth struct {
	EntryKey            string
	ConsecutiveFailures int
	TotalFailures       int
	TotalSuccesses      int
	LastFailureAt       int64
	LastSuccessAt       int64
	UpdatedAt           int64
}

// RecordSourceSuccess resets consecutive failures and increments total successes.
func (s *Store) RecordSourceSuccess(entryKey string) error {
	entryKey = strings.TrimSpace(entryKey)
	if entryKey == "" {
		return nil
	}
	return s.withTx(func(tx *sql.Tx) error {
		now := s.nowUnix()
		if _, err := tx.Exec(`INSERT INTO source_health
			(entry_key, consecutive_failures, total_failures, total_successes, last_failure_at, last_success_at, created_at, updated_at)
			VALUES (?, 0, 0, 1, 0, ?, ?, ?)
			ON CONFLICT(entry_key) DO UPDATE SET
			consecutive_failures = 0,
			total_successes = total_successes + 1,
			last_success_at = excluded.last_success_at,
			updated_at = excluded.updated_at`,
			entryKey, now, now, now); err != nil {
			return err
		}
		_, err := tx.Exec(`DELETE FROM source_health WHERE entry_key NOT IN
			(SELECT entry_key FROM source_health ORDER BY updated_at DESC, entry_key DESC LIMIT ?)`, SourceHealthLimit)
		return err
	})
}

// RecordSourceFailure increments consecutive and total failure counts for entryKey.
func (s *Store) RecordSourceFailure(entryKey string) error {
	entryKey = strings.TrimSpace(entryKey)
	if entryKey == "" {
		return nil
	}
	return s.withTx(func(tx *sql.Tx) error {
		now := s.nowUnix()
		if _, err := tx.Exec(`INSERT INTO source_health
			(entry_key, consecutive_failures, total_failures, total_successes, last_failure_at, last_success_at, created_at, updated_at)
			VALUES (?, 1, 1, 0, ?, 0, ?, ?)
			ON CONFLICT(entry_key) DO UPDATE SET
			consecutive_failures = consecutive_failures + 1,
			total_failures = total_failures + 1,
			last_failure_at = excluded.last_failure_at,
			updated_at = excluded.updated_at`,
			entryKey, now, now, now); err != nil {
			return err
		}
		_, err := tx.Exec(`DELETE FROM source_health WHERE entry_key NOT IN
			(SELECT entry_key FROM source_health ORDER BY updated_at DESC, entry_key DESC LIMIT ?)`, SourceHealthLimit)
		return err
	})
}

// RevertSourceFailure undoes one failure penalty (used when a user reverts an
// automatic failover so slow sources are not unfairly penalized).
func (s *Store) RevertSourceFailure(entryKey string) error {
	entryKey = strings.TrimSpace(entryKey)
	if entryKey == "" {
		return nil
	}
	_, err := s.db.Exec(`UPDATE source_health SET
		consecutive_failures = CASE WHEN consecutive_failures > 0 THEN consecutive_failures - 1 ELSE 0 END,
		total_failures = CASE WHEN total_failures > 0 THEN total_failures - 1 ELSE 0 END,
		updated_at = ?
		WHERE entry_key = ?`, s.nowUnix(), entryKey)
	return err
}

// GetSourceHealth returns health counters for one source entry.
func (s *Store) GetSourceHealth(entryKey string) (SourceHealth, bool, error) {
	var h SourceHealth
	err := s.db.QueryRow(`SELECT entry_key, consecutive_failures, total_failures, total_successes, last_failure_at, last_success_at, updated_at
		FROM source_health WHERE entry_key = ?`, entryKey).
		Scan(&h.EntryKey, &h.ConsecutiveFailures, &h.TotalFailures, &h.TotalSuccesses, &h.LastFailureAt, &h.LastSuccessAt, &h.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return SourceHealth{}, false, nil
	}
	return h, err == nil, err
}

// ListSourceHealth returns all tracked source health entries keyed by entry_key.
func (s *Store) ListSourceHealth() (map[string]SourceHealth, error) {
	rows, err := s.db.Query(`SELECT entry_key, consecutive_failures, total_failures, total_successes, last_failure_at, last_success_at, updated_at
		FROM source_health`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]SourceHealth)
	for rows.Next() {
		var h SourceHealth
		if err := rows.Scan(&h.EntryKey, &h.ConsecutiveFailures, &h.TotalFailures, &h.TotalSuccesses, &h.LastFailureAt, &h.LastSuccessAt, &h.UpdatedAt); err != nil {
			return nil, err
		}
		out[h.EntryKey] = h
	}
	return out, rows.Err()
}

// SkipMarkerLimit caps remembered per-title intro/outro markers.
const SkipMarkerLimit = 300

// SkipMarker remembers intro end (seconds from start) and outro duration
// (seconds before end) for one show scoped to its source.
type SkipMarker struct {
	ScopeKey  string
	NameKey   string
	EntryKey  string
	IntroSec  float64
	OutroSec  float64
	Enabled   bool
	UpdatedAt int64
}

// PutSkipMarker upserts one show's skip markers and trims oldest entries past SkipMarkerLimit.
func (s *Store) PutSkipMarker(m SkipMarker) error {
	m.ScopeKey = strings.TrimSpace(m.ScopeKey)
	if m.ScopeKey == "" {
		return nil
	}
	if m.IntroSec < 0 {
		m.IntroSec = 0
	}
	if m.OutroSec < 0 {
		m.OutroSec = 0
	}
	return s.withTx(func(tx *sql.Tx) error {
		now := s.nowUnix()
		if _, err := tx.Exec(`INSERT INTO skip_markers
			(scope_key, name_key, entry_key, intro_sec, outro_sec, enabled, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(scope_key) DO UPDATE SET
			name_key = excluded.name_key,
			entry_key = excluded.entry_key,
			intro_sec = excluded.intro_sec,
			outro_sec = excluded.outro_sec,
			enabled = excluded.enabled,
			updated_at = excluded.updated_at`,
			m.ScopeKey, m.NameKey, m.EntryKey, m.IntroSec, m.OutroSec, boolInt(m.Enabled), now, now); err != nil {
			return err
		}
		_, err := tx.Exec(`DELETE FROM skip_markers WHERE scope_key NOT IN
			(SELECT scope_key FROM skip_markers ORDER BY updated_at DESC, scope_key DESC LIMIT ?)`, SkipMarkerLimit)
		return err
	})
}

// GetSkipMarker returns the remembered skip marker for scopeKey.
func (s *Store) GetSkipMarker(scopeKey string) (SkipMarker, bool, error) {
	var m SkipMarker
	var enabled int
	err := s.db.QueryRow(`SELECT scope_key, name_key, entry_key, intro_sec, outro_sec, enabled, updated_at
		FROM skip_markers WHERE scope_key = ?`, scopeKey).
		Scan(&m.ScopeKey, &m.NameKey, &m.EntryKey, &m.IntroSec, &m.OutroSec, &enabled, &m.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return SkipMarker{}, false, nil
	}
	m.Enabled = enabled != 0
	return m, err == nil, err
}

// DeleteSkipMarker removes a skip marker.
func (s *Store) DeleteSkipMarker(scopeKey string) error {
	_, err := s.db.Exec("DELETE FROM skip_markers WHERE scope_key = ?", scopeKey)
	return err
}
