package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

const schemaDDL = `
PRAGMA foreign_keys = ON;

CREATE TABLE IF NOT EXISTS app_settings (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL DEFAULT '',
  updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS sensory_configs (
  slot TEXT PRIMARY KEY CHECK (slot IN ('stt', 'tts')),
  mode TEXT NOT NULL DEFAULT 'local' CHECK (mode IN ('local', 'api', 'disabled')),
  provider_id TEXT NOT NULL DEFAULT '',
  config_json TEXT NOT NULL DEFAULT '{}',
  updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS installed_models (
  model_id TEXT PRIMARY KEY,
  slot TEXT NOT NULL CHECK (slot IN ('llm', 'stt', 'tts')),
  version TEXT NOT NULL,
  local_path TEXT NOT NULL,
  sha256 TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'ready' CHECK (status IN ('downloading', 'ready', 'corrupted')),
  updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);
`

type SensoryRecord struct {
	Slot       string
	Mode       string
	ProviderID string
	ConfigJSON string
	UpdatedAt  string
}

type InstalledModelRecord struct {
	ModelID   string
	Slot      string
	Version   string
	LocalPath string
	SHA256    string
	Status    string
	UpdatedAt string
}

type Store struct {
	db *sql.DB
}

func Open(dbPath string) (*Store, error) {
	if dbPath == "" {
		return nil, errors.New("store: empty db path")
	}
	cleanPath := filepath.Clean(dbPath)
	if err := os.MkdirAll(filepath.Dir(cleanPath), 0o700); err != nil {
		return nil, fmt.Errorf("store: create db directory: %w", err)
	}
	absPath, err := filepath.Abs(cleanPath)
	if err != nil {
		return nil, fmt.Errorf("store: resolve db path: %w", err)
	}

	// Pin connection-level PRAGMAs in an escaped SQLite URI so reconnects keep WAL/busy_timeout/FKs even for #/% paths.
	dsn := buildSQLiteDSN(absPath)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("store: open sqlite: %w", err)
	}
	// Single open connection avoids Windows SQLite write lock contention.
	db.SetMaxOpenConns(1)

	// Fail closed before any DDL write when opening a database created by a newer binary version.
	if err := checkSchemaVersionCompatibility(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("store: check schema version: %w", err)
	}
	if _, err := db.Exec(schemaDDL); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("store: init schema: %w", err)
	}
	if err := runMigrations(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("store: run schema migrations: %w", err)
	}
	_ = os.Chmod(absPath, 0o600)

	return &Store{db: db}, nil
}

func buildSQLiteDSN(absPath string) string {
	slashed := filepath.ToSlash(absPath)
	escaped := strings.NewReplacer("%", "%25", "#", "%23", "?", "%3F").Replace(slashed)
	return fmt.Sprintf(
		"file:%s?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)",
		escaped,
	)
}

func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

// BackupTo creates a consistent, self-contained SQLite snapshot (flushing WAL state) at dstPath
// via VACUUM INTO. dstPath must not already exist; writes through a sibling temp file first.
func (s *Store) BackupTo(ctx context.Context, dstPath string) error {
	if s == nil || s.db == nil {
		return errors.New("store: database not open")
	}
	trimmed := strings.TrimSpace(dstPath)
	if trimmed == "" {
		return errors.New("store: empty backup destination path")
	}
	absDst, err := filepath.Abs(filepath.Clean(trimmed))
	if err != nil {
		return fmt.Errorf("store: resolve backup path: %w", err)
	}
	if _, err := os.Stat(absDst); err == nil {
		return fmt.Errorf("store: backup destination already exists: %s", absDst)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("store: stat backup destination: %w", err)
	}
	dir := filepath.Dir(absDst)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("store: create backup dir: %w", err)
	}
	// Reserve a unique temporary filename, then remove it because SQLite VACUUM INTO requires a non-existent path.
	tmpFile, err := os.CreateTemp(dir, ".backup-*.db")
	if err != nil {
		return fmt.Errorf("store: reserve backup temp file: %w", err)
	}
	tmpPath := tmpFile.Name()
	_ = tmpFile.Close()
	_ = os.Remove(tmpPath)
	defer func() { _ = os.Remove(tmpPath) }()

	if _, err := s.db.ExecContext(ctx, `VACUUM INTO ?`, tmpPath); err != nil {
		return fmt.Errorf("store: vacuum into backup: %w", err)
	}
	info, err := os.Stat(tmpPath)
	if err != nil || info.IsDir() || info.Size() == 0 {
		return errors.New("store: backup file missing or empty after vacuum")
	}
	_ = os.Chmod(tmpPath, 0o600)
	if err := os.Rename(tmpPath, absDst); err != nil {
		return fmt.Errorf("store: finalize backup rename: %w", err)
	}
	return nil
}

func (s *Store) GetSetting(ctx context.Context, key string) (string, bool, error) {
	var val string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM app_settings WHERE key = ?`, key).Scan(&val)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("store: get setting %q: %w", key, err)
	}
	return val, true, nil
}

func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO app_settings (key, value, updated_at)
		VALUES (?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(key) DO UPDATE SET
			value = excluded.value,
			updated_at = CURRENT_TIMESTAMP
	`, key, value)
	if err != nil {
		return fmt.Errorf("store: set setting %q: %w", key, err)
	}
	return nil
}

// ListSettingsByPrefix returns all app_settings rows whose key starts with the exact literal prefix.
// Uses substr() instead of LIKE so underscore/percent characters and case differences never misfire.
func (s *Store) ListSettingsByPrefix(ctx context.Context, prefix string) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT key, value
		FROM app_settings
		WHERE substr(key, 1, length(?)) = ?
		ORDER BY key ASC
	`, prefix, prefix)
	if err != nil {
		return nil, fmt.Errorf("store: list settings by prefix %q: %w", prefix, err)
	}
	defer rows.Close()

	out := make(map[string]string)
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, fmt.Errorf("store: scan setting by prefix %q: %w", prefix, err)
		}
		out[k] = v
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: iterate settings by prefix %q: %w", prefix, err)
	}
	return out, nil
}

func (s *Store) ListSensoryConfigs(ctx context.Context) ([]SensoryRecord, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT slot, mode, provider_id, config_json, updated_at
		FROM sensory_configs
		ORDER BY slot ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("store: list sensory configs: %w", err)
	}
	defer rows.Close()

	var out []SensoryRecord
	for rows.Next() {
		var rec SensoryRecord
		if err := rows.Scan(&rec.Slot, &rec.Mode, &rec.ProviderID, &rec.ConfigJSON, &rec.UpdatedAt); err != nil {
			return nil, fmt.Errorf("store: scan sensory config: %w", err)
		}
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: iterate sensory configs: %w", err)
	}
	return out, nil
}

func (s *Store) GetSensoryConfig(ctx context.Context, slot string) (SensoryRecord, bool, error) {
	var rec SensoryRecord
	err := s.db.QueryRowContext(ctx, `
		SELECT slot, mode, provider_id, config_json, updated_at
		FROM sensory_configs
		WHERE slot = ?
	`, slot).Scan(&rec.Slot, &rec.Mode, &rec.ProviderID, &rec.ConfigJSON, &rec.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return SensoryRecord{}, false, nil
	}
	if err != nil {
		return SensoryRecord{}, false, fmt.Errorf("store: get sensory config %q: %w", slot, err)
	}
	return rec, true, nil
}

func (s *Store) UpsertSensoryConfig(ctx context.Context, rec SensoryRecord) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO sensory_configs (slot, mode, provider_id, config_json, updated_at)
		VALUES (?, ?, ?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(slot) DO UPDATE SET
			mode = excluded.mode,
			provider_id = excluded.provider_id,
			config_json = excluded.config_json,
			updated_at = CURRENT_TIMESTAMP
	`, rec.Slot, rec.Mode, rec.ProviderID, rec.ConfigJSON)
	if err != nil {
		return fmt.Errorf("store: upsert sensory config %q: %w", rec.Slot, err)
	}
	return nil
}

func (s *Store) ListInstalledModels(ctx context.Context) ([]InstalledModelRecord, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT model_id, slot, version, local_path, sha256, status, updated_at
		FROM installed_models
		ORDER BY model_id ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("store: list installed models: %w", err)
	}
	defer rows.Close()

	var out []InstalledModelRecord
	for rows.Next() {
		var rec InstalledModelRecord
		if err := rows.Scan(&rec.ModelID, &rec.Slot, &rec.Version, &rec.LocalPath, &rec.SHA256, &rec.Status, &rec.UpdatedAt); err != nil {
			return nil, fmt.Errorf("store: scan installed model: %w", err)
		}
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: iterate installed models: %w", err)
	}
	return out, nil
}

func (s *Store) GetInstalledModel(ctx context.Context, modelID string) (InstalledModelRecord, bool, error) {
	var rec InstalledModelRecord
	err := s.db.QueryRowContext(ctx, `
		SELECT model_id, slot, version, local_path, sha256, status, updated_at
		FROM installed_models
		WHERE model_id = ?
	`, modelID).Scan(&rec.ModelID, &rec.Slot, &rec.Version, &rec.LocalPath, &rec.SHA256, &rec.Status, &rec.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return InstalledModelRecord{}, false, nil
	}
	if err != nil {
		return InstalledModelRecord{}, false, fmt.Errorf("store: get installed model %q: %w", modelID, err)
	}
	return rec, true, nil
}

func (s *Store) UpsertInstalledModel(ctx context.Context, rec InstalledModelRecord) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO installed_models (model_id, slot, version, local_path, sha256, status, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(model_id) DO UPDATE SET
			slot = excluded.slot,
			version = excluded.version,
			local_path = excluded.local_path,
			sha256 = excluded.sha256,
			status = excluded.status,
			updated_at = CURRENT_TIMESTAMP
	`, rec.ModelID, rec.Slot, rec.Version, rec.LocalPath, rec.SHA256, rec.Status)
	if err != nil {
		return fmt.Errorf("store: upsert installed model %q: %w", rec.ModelID, err)
	}
	return nil
}

func (s *Store) DeleteInstalledModel(ctx context.Context, modelID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM installed_models WHERE model_id = ?`, modelID)
	if err != nil {
		return fmt.Errorf("store: delete installed model %q: %w", modelID, err)
	}
	return nil
}
