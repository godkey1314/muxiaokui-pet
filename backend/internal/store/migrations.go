package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// CurrentSchemaVersion is the latest SQLite PRAGMA user_version managed by this binary.
const CurrentSchemaVersion = 1

type schemaMigration struct {
	version int
	name    string
	up      func(tx *sql.Tx) error
}

var schemaMigrations = []schemaMigration{
	{
		version: 1,
		name:    "tighten_slot_constraints",
		up:      migrateV1TightenSlotConstraints,
	},
}

// checkSchemaVersionCompatibility validates PRAGMA user_version before any DDL runs so an older
// binary never mutates or re-creates dropped tables in a database produced by a newer version.
func checkSchemaVersionCompatibility(db *sql.DB) error {
	_, err := readValidatedSchemaVersion(db, CurrentSchemaVersion)
	return err
}

func readValidatedSchemaVersion(db *sql.DB, maxSupported int) (int, error) {
	var currentVersion int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&currentVersion); err != nil {
		return 0, fmt.Errorf("read schema version: %w", err)
	}
	if currentVersion < 0 {
		return 0, fmt.Errorf("invalid negative schema version: %d", currentVersion)
	}
	if currentVersion > maxSupported {
		return 0, fmt.Errorf(
			"数据库结构版本 (v%d) 高于当前程序支持版本 (v%d)，请使用新版程序或恢复升级前备份",
			currentVersion,
			maxSupported,
		)
	}
	return currentVersion, nil
}

// runMigrations upgrades the SQLite schema strictly forward in per-version atomic transactions
// tracked via PRAGMA user_version, refusing databases produced by newer binary versions.
func runMigrations(db *sql.DB) error {
	return runMigrationList(db, schemaMigrations, CurrentSchemaVersion)
}

func runMigrationList(db *sql.DB, migrations []schemaMigration, targetVersion int) error {
	currentVersion, err := readValidatedSchemaVersion(db, targetVersion)
	if err != nil {
		return err
	}

	prevRegistered := 0
	for _, m := range migrations {
		if m.version <= prevRegistered {
			return fmt.Errorf("non-monotonic schema migration version v%d after v%d", m.version, prevRegistered)
		}
		prevRegistered = m.version
		if m.version <= currentVersion {
			continue
		}
		if err := applySingleMigration(db, m); err != nil {
			return fmt.Errorf("apply migration v%d (%s): %w", m.version, m.name, err)
		}
		currentVersion = m.version
	}
	if currentVersion != targetVersion {
		return fmt.Errorf("schema migration ended at v%d, expected target v%d", currentVersion, targetVersion)
	}
	return nil
}

func applySingleMigration(db *sql.DB, m schemaMigration) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() {
		if tx != nil {
			_ = tx.Rollback()
		}
	}()

	if err := m.up(tx); err != nil {
		return err
	}
	// SQLite PRAGMA user_version does not accept bound parameters; m.version is a trusted internal int.
	if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", m.version)); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	tx = nil
	return nil
}

// SchemaVersion returns the current persisted SQLite PRAGMA user_version.
func (s *Store) SchemaVersion(ctx context.Context) (int, error) {
	var v int
	if err := s.db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&v); err != nil {
		return 0, fmt.Errorf("store: read schema version: %w", err)
	}
	return v, nil
}

// migrateV1TightenSlotConstraints upgrades legacy SQLite databases that still allow deprecated
// 'avatar' slots or lack the 'llm' slot, pruning legacy avatar rows and tightening CHECK constraints.
func migrateV1TightenSlotConstraints(tx *sql.Tx) error {
	if err := rebuildSensoryConfigsIfNeeded(tx); err != nil {
		return err
	}
	return rebuildInstalledModelsIfNeeded(tx)
}

func rebuildSensoryConfigsIfNeeded(tx *sql.Tx) error {
	var tableSQL sql.NullString
	err := tx.QueryRow(`SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'sensory_configs'`).Scan(&tableSQL)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	}
	if !tableSQL.Valid || !strings.Contains(strings.ToLower(tableSQL.String), "'avatar'") {
		return nil
	}

	stmts := []string{
		`DROP TABLE IF EXISTS sensory_configs_new`,
		`CREATE TABLE sensory_configs_new (
			slot TEXT PRIMARY KEY CHECK (slot IN ('stt', 'tts')),
			mode TEXT NOT NULL DEFAULT 'local' CHECK (mode IN ('local', 'api', 'disabled')),
			provider_id TEXT NOT NULL DEFAULT '',
			config_json TEXT NOT NULL DEFAULT '{}',
			updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
		)`,
		`INSERT INTO sensory_configs_new (slot, mode, provider_id, config_json, updated_at)
		 SELECT slot, mode, provider_id, config_json, updated_at FROM sensory_configs WHERE slot IN ('stt', 'tts')`,
		`DROP TABLE sensory_configs`,
		`ALTER TABLE sensory_configs_new RENAME TO sensory_configs`,
	}
	for _, stmt := range stmts {
		if _, execErr := tx.Exec(stmt); execErr != nil {
			return execErr
		}
	}
	return nil
}

func rebuildInstalledModelsIfNeeded(tx *sql.Tx) error {
	var tableSQL sql.NullString
	err := tx.QueryRow(`SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'installed_models'`).Scan(&tableSQL)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	}
	lower := strings.ToLower(tableSQL.String)
	if !tableSQL.Valid || (strings.Contains(lower, "'llm'") && !strings.Contains(lower, "'avatar'")) {
		return nil
	}

	stmts := []string{
		`DROP TABLE IF EXISTS installed_models_new`,
		`CREATE TABLE installed_models_new (
			model_id TEXT PRIMARY KEY,
			slot TEXT NOT NULL CHECK (slot IN ('llm', 'stt', 'tts')),
			version TEXT NOT NULL,
			local_path TEXT NOT NULL,
			sha256 TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'ready' CHECK (status IN ('downloading', 'ready', 'corrupted')),
			updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
		)`,
		`INSERT INTO installed_models_new (model_id, slot, version, local_path, sha256, status, updated_at)
		 SELECT model_id, slot, version, local_path, sha256, status, updated_at FROM installed_models WHERE slot IN ('llm', 'stt', 'tts')`,
		`DROP TABLE installed_models`,
		`ALTER TABLE installed_models_new RENAME TO installed_models`,
	}
	for _, stmt := range stmts {
		if _, execErr := tx.Exec(stmt); execErr != nil {
			return execErr
		}
	}
	return nil
}
