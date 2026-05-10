package metrics

import (
	"context"
	"database/sql"
	"errors"
	"github.com/sasin91/penny/types"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

type Usage struct {
	Provider     types.Provider `json:"provider"`
	Model        string         `json:"model"`
	InputTokens  int            `json:"input_tokens"`
	OutputTokens int            `json:"output_tokens"`
	TotalTokens  int            `json:"total_tokens"`
	Source       string         `json:"source"`
	Success      bool           `json:"success"`
	Reason       string         `json:"reason,omitempty"`
	CreatedAt    time.Time      `json:"created_at"`
}

type Summary struct {
	Provider     types.Provider `json:"provider"`
	Model        string         `json:"model"`
	InputTokens  int            `json:"input_tokens"`
	OutputTokens int            `json:"output_tokens"`
	TotalTokens  int            `json:"total_tokens"`
	Requests     int            `json:"requests"`
}

type Store interface {
	Record(ctx context.Context, usage Usage) (int64, error)
	Complete(ctx context.Context, id int64, usage Usage) error
	RecentSummaries(ctx context.Context, since time.Time) ([]Summary, error)
	Close() error
}

func Key(provider types.Provider, model string) string {
	return string(provider) + "/" + model
}

func SummariesToTotals(summaries []Summary) map[string]int {
	if len(summaries) == 0 {
		return nil
	}
	totals := make(map[string]int, len(summaries))
	for _, s := range summaries {
		totals[Key(s.Provider, s.Model)] = s.TotalTokens
	}
	return totals
}

func NewStore(path string, forceMemory bool) (Store, string, error) {
	if forceMemory {
		return NewMemoryStore(), "memory", nil
	}
	store, err := NewSQLiteStore(path)
	if err != nil {
		return NewMemoryStore(), "memory", err
	}
	return store, "sqlite", nil
}

func normalizeUsage(usage Usage) Usage {
	if usage.TotalTokens == 0 {
		usage.TotalTokens = usage.InputTokens + usage.OutputTokens
	}
	if usage.CreatedAt.IsZero() {
		usage.CreatedAt = time.Now().UTC()
	}
	if usage.Source == "" {
		usage.Source = "unknown"
	}
	return usage
}

type MemoryStore struct {
	mu     sync.Mutex
	nextID int64
	rows   map[int64]Usage
}

func NewMemoryStore() *MemoryStore {
	return &MemoryStore{rows: make(map[int64]Usage)}
}

func (s *MemoryStore) Record(_ context.Context, usage Usage) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.nextID++
	s.rows[s.nextID] = normalizeUsage(usage)
	return s.nextID, nil
}

func (s *MemoryStore) Complete(_ context.Context, id int64, usage Usage) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	existing, ok := s.rows[id]
	if !ok {
		return errors.New("usage reservation not found")
	}
	if usage.Provider == "" {
		usage.Provider = existing.Provider
	}
	if usage.Model == "" {
		usage.Model = existing.Model
	}
	if usage.Reason == "" {
		usage.Reason = existing.Reason
	}
	usage.CreatedAt = existing.CreatedAt
	s.rows[id] = normalizeUsage(usage)
	return nil
}

func (s *MemoryStore) RecentSummaries(_ context.Context, since time.Time) ([]Summary, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	byKey := make(map[string]Summary)
	for _, row := range s.rows {
		if row.CreatedAt.Before(since) {
			continue
		}
		key := Key(row.Provider, row.Model)
		summary := byKey[key]
		summary.Provider = row.Provider
		summary.Model = row.Model
		summary.InputTokens += row.InputTokens
		summary.OutputTokens += row.OutputTokens
		summary.TotalTokens += row.TotalTokens
		summary.Requests++
		byKey[key] = summary
	}
	return sortedSummaries(byKey), nil
}

func (s *MemoryStore) Close() error {
	return nil
}

type SQLiteStore struct {
	db *sql.DB
}

func NewSQLiteStore(path string) (*SQLiteStore, error) {
	if path == "" {
		path = ".penny/usage.sqlite"
	}
	if dir := filepath.Dir(path); dir != "." && dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	store := &SQLiteStore{db: db}
	if err := store.init(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return store, nil
}

func (s *SQLiteStore) init() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS usage_events (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	created_at TIMESTAMP NOT NULL,
	provider TEXT NOT NULL,
	model TEXT NOT NULL,
	input_tokens INTEGER NOT NULL,
	output_tokens INTEGER NOT NULL,
	total_tokens INTEGER NOT NULL,
	source TEXT NOT NULL,
	success INTEGER NOT NULL,
	reason TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS usage_events_created_at_idx ON usage_events(created_at);
CREATE INDEX IF NOT EXISTS usage_events_route_idx ON usage_events(provider, model, created_at);
`)
	return err
}

func (s *SQLiteStore) Record(ctx context.Context, usage Usage) (int64, error) {
	usage = normalizeUsage(usage)
	result, err := s.db.ExecContext(ctx, `
INSERT INTO usage_events (created_at, provider, model, input_tokens, output_tokens, total_tokens, source, success, reason)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		usage.CreatedAt, usage.Provider, usage.Model, usage.InputTokens, usage.OutputTokens, usage.TotalTokens, usage.Source, boolInt(usage.Success), usage.Reason)
	if err != nil {
		return 0, err
	}
	return result.LastInsertId()
}

func (s *SQLiteStore) Complete(ctx context.Context, id int64, usage Usage) error {
	usage = normalizeUsage(usage)
	_, err := s.db.ExecContext(ctx, `
UPDATE usage_events
SET input_tokens = ?, output_tokens = ?, total_tokens = ?, source = ?, success = ?, reason = ?
WHERE id = ?`,
		usage.InputTokens, usage.OutputTokens, usage.TotalTokens, usage.Source, boolInt(usage.Success), usage.Reason, id)
	return err
}

func (s *SQLiteStore) RecentSummaries(ctx context.Context, since time.Time) ([]Summary, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT provider, model, COALESCE(SUM(input_tokens), 0), COALESCE(SUM(output_tokens), 0), COALESCE(SUM(total_tokens), 0), COUNT(*)
FROM usage_events
WHERE created_at >= ?
GROUP BY provider, model`, since.UTC())
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	summaries := make([]Summary, 0)
	for rows.Next() {
		var summary Summary
		if err := rows.Scan(&summary.Provider, &summary.Model, &summary.InputTokens, &summary.OutputTokens, &summary.TotalTokens, &summary.Requests); err != nil {
			return nil, err
		}
		summaries = append(summaries, summary)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.Slice(summaries, func(i, j int) bool {
		return Key(summaries[i].Provider, summaries[i].Model) < Key(summaries[j].Provider, summaries[j].Model)
	})
	return summaries, nil
}

func (s *SQLiteStore) Close() error {
	return s.db.Close()
}

func sortedSummaries(byKey map[string]Summary) []Summary {
	keys := make([]string, 0, len(byKey))
	for key := range byKey {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	summaries := make([]Summary, 0, len(keys))
	for _, key := range keys {
		summaries = append(summaries, byKey[key])
	}
	return summaries
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
