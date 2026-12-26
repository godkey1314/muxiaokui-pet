package store

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSQLiteStoreCRUDAndConstraints(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "data", "app.db")

	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer st.Close()

	// Settings missing -> set -> overwrite
	if _, ok, err := st.GetSetting(ctx, "models_dir"); err != nil || ok {
		t.Fatalf("expected missing setting, got ok=%v err=%v", ok, err)
	}
	if err := st.SetSetting(ctx, "models_dir", `D:\AIModels`); err != nil {
		t.Fatalf("set setting: %v", err)
	}
	got, ok, err := st.GetSetting(ctx, "models_dir")
	if err != nil || !ok || got != `D:\AIModels` {
		t.Fatalf("unexpected setting: got=%q ok=%v err=%v", got, ok, err)
	}

	// Sensory configs: valid upsert vs CHECK constraint rejecting brain/invalid mode
	if err := st.UpsertSensoryConfig(ctx, SensoryRecord{
		Slot:       "tts",
		Mode:       "api",
		ProviderID: "custom",
		ConfigJSON: `{"endpoint":"https://example.com"}`,
	}); err != nil {
		t.Fatalf("upsert valid sensory config: %v", err)
	}
	if err := st.UpsertSensoryConfig(ctx, SensoryRecord{
		Slot:       "brain",
		Mode:       "local",
		ProviderID: "dsh",
		ConfigJSON: `{}`,
	}); err == nil {
		t.Fatalf("expected CHECK constraint error for disallowed brain slot")
	}
	if err := st.UpsertSensoryConfig(ctx, SensoryRecord{
		Slot:       "stt",
		Mode:       "bogus",
		ProviderID: "x",
		ConfigJSON: `{}`,
	}); err == nil {
		t.Fatalf("expected CHECK constraint error for invalid mode")
	}

	list, err := st.ListSensoryConfigs(ctx)
	if err != nil || len(list) != 1 || list[0].Slot != "tts" {
		t.Fatalf("unexpected sensory list: %+v err=%v", list, err)
	}

	// Installed models lifecycle
	rec := InstalledModelRecord{
		ModelID:   "sensevoice-small-int8",
		Slot:      "stt",
		Version:   "2024-07-17",
		LocalPath: filepath.Join(t.TempDir(), "sensevoice.tar.bz2"),
		SHA256:    "abc123",
		Status:    "ready",
	}
	if err := st.UpsertInstalledModel(ctx, rec); err != nil {
		t.Fatalf("upsert model: %v", err)
	}
	gotModel, ok, err := st.GetInstalledModel(ctx, rec.ModelID)
	if err != nil || !ok || gotModel.SHA256 != "abc123" {
		t.Fatalf("unexpected model record: %+v ok=%v err=%v", gotModel, ok, err)
	}
	if err := st.DeleteInstalledModel(ctx, rec.ModelID); err != nil {
		t.Fatalf("delete model: %v", err)
	}
	if _, ok, err := st.GetInstalledModel(ctx, rec.ModelID); err != nil || ok {
		t.Fatalf("expected deleted model to be absent, got ok=%v err=%v", ok, err)
	}
}

func TestSQLiteDSNSpecialCharactersPreservePragmas(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "dir#1%special", "app.db")

	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open sqlite in special-char dir: %v", err)
	}
	defer st.Close()

	var journalMode string
	if err := st.db.QueryRowContext(ctx, "PRAGMA journal_mode;").Scan(&journalMode); err != nil {
		t.Fatalf("query journal_mode: %v", err)
	}
	if journalMode != "wal" {
		t.Fatalf("expected WAL journal_mode even with #/%% path, got %q", journalMode)
	}

	var busyTimeout int
	if err := st.db.QueryRowContext(ctx, "PRAGMA busy_timeout;").Scan(&busyTimeout); err != nil {
		t.Fatalf("query busy_timeout: %v", err)
	}
	if busyTimeout != 5000 {
		t.Fatalf("expected busy_timeout=5000, got %d", busyTimeout)
	}

	var fk int
	if err := st.db.QueryRowContext(ctx, "PRAGMA foreign_keys;").Scan(&fk); err != nil {
		t.Fatalf("query foreign_keys: %v", err)
	}
	if fk != 1 {
		t.Fatalf("expected foreign_keys=1, got %d", fk)
	}

	if err := st.SetSetting(ctx, "k", "v"); err != nil {
		t.Fatalf("set setting in special-char db: %v", err)
	}
}

func TestInstalledModelsSlotMigrationAllowsLLM(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "legacy", "app.db")
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	// Seed a legacy SQLite database whose installed_models table rejects slot='llm'.
	rawDB, err := sql.Open("sqlite", buildSQLiteDSN(dbPath))
	if err != nil {
		t.Fatalf("open legacy sqlite: %v", err)
	}
	legacyDDL := `
CREATE TABLE sensory_configs (
  slot TEXT PRIMARY KEY CHECK (slot IN ('stt', 'tts', 'avatar')),
  mode TEXT NOT NULL DEFAULT 'local' CHECK (mode IN ('local', 'api', 'disabled')),
  provider_id TEXT NOT NULL DEFAULT '',
  config_json TEXT NOT NULL DEFAULT '{}',
  updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);
INSERT INTO sensory_configs (slot, mode, provider_id, config_json) VALUES ('stt', 'local', 'sv', '{}');
INSERT INTO sensory_configs (slot, mode, provider_id, config_json) VALUES ('avatar', 'local', 'wav2lip', '{}');
CREATE TABLE installed_models (
  model_id TEXT PRIMARY KEY,
  slot TEXT NOT NULL CHECK (slot IN ('stt', 'tts', 'avatar')),
  version TEXT NOT NULL,
  local_path TEXT NOT NULL,
  sha256 TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'ready' CHECK (status IN ('downloading', 'ready', 'corrupted')),
  updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);
INSERT INTO installed_models (model_id, slot, version, local_path, sha256, status)
VALUES ('sensevoice-small-int8', 'stt', '2024-07-17', '/models/stt.onnx', 'deadbeef', 'ready');
INSERT INTO installed_models (model_id, slot, version, local_path, sha256, status)
VALUES ('wav2lip256-onnx', 'avatar', '3.0.0', '/models/avatar.onnx', 'cafebabe', 'ready');
`
	if _, err := rawDB.Exec(legacyDDL); err != nil {
		_ = rawDB.Close()
		t.Fatalf("seed legacy table: %v", err)
	}
	_ = rawDB.Close()

	// Opening via store.Open must migrate both tables atomically, preserving stt rows and pruning deprecated avatar rows.
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open migrated store: %v", err)
	}
	defer st.Close()

	if _, ok, err := st.GetSensoryConfig(ctx, "avatar"); err != nil || ok {
		t.Fatalf("expected legacy avatar sensory config pruned, got ok=%v err=%v", ok, err)
	}
	if _, ok, err := st.GetInstalledModel(ctx, "wav2lip256-onnx"); err != nil || ok {
		t.Fatalf("expected legacy avatar model pruned, got ok=%v err=%v", ok, err)
	}
	if err := st.UpsertSensoryConfig(ctx, SensoryRecord{Slot: "avatar", Mode: "disabled", ProviderID: "x", ConfigJSON: "{}"}); err == nil {
		t.Fatal("expected CHECK constraint to reject deprecated 'avatar' sensory slot after migration")
	}

	existing, ok, err := st.GetInstalledModel(ctx, "sensevoice-small-int8")
	if err != nil || !ok || existing.SHA256 != "deadbeef" {
		t.Fatalf("migration lost legacy stt row: got=%+v ok=%v err=%v", existing, ok, err)
	}

	llmRec := InstalledModelRecord{
		ModelID:   "qwen3.5-4b-q4km",
		Slot:      "llm",
		Version:   "qwen3.5-4b-q4km",
		LocalPath: "/models/llm/qwen3.5-4b.gguf",
		SHA256:    "00fe7986",
		Status:    "ready",
	}
	if err := st.UpsertInstalledModel(ctx, llmRec); err != nil {
		t.Fatalf("expected slot='llm' allowed after migration, got: %v", err)
	}
	gotLLM, ok, err := st.GetInstalledModel(ctx, llmRec.ModelID)
	if err != nil || !ok || gotLLM.Slot != "llm" || gotLLM.SHA256 != "00fe7986" {
		t.Fatalf("unexpected persisted llm model: got=%+v ok=%v err=%v", gotLLM, ok, err)
	}
	if err := st.UpsertInstalledModel(ctx, InstalledModelRecord{
		ModelID:   "bad-slot",
		Slot:      "bogus",
		Version:   "v1",
		LocalPath: "/tmp/x",
		Status:    "ready",
	}); err == nil {
		t.Fatal("expected CHECK constraint to reject invalid slot 'bogus'")
	}
	_ = st.Close()

	// Re-opening an already-migrated database must be idempotent and preserve all surviving rows.
	st2, err := Open(dbPath)
	if err != nil {
		t.Fatalf("re-open migrated store: %v", err)
	}
	defer st2.Close()

	gotAgain, ok, err := st2.GetInstalledModel(ctx, llmRec.ModelID)
	if err != nil || !ok || gotAgain.SHA256 != "00fe7986" {
		t.Fatalf("second Open lost llm row: got=%+v ok=%v err=%v", gotAgain, ok, err)
	}
	gotSTT, ok, err := st2.GetInstalledModel(ctx, "sensevoice-small-int8")
	if err != nil || !ok || gotSTT.SHA256 != "deadbeef" {
		t.Fatalf("second Open lost stt row: got=%+v ok=%v err=%v", gotSTT, ok, err)
	}
	ver, err := st2.SchemaVersion(ctx)
	if err != nil || ver != CurrentSchemaVersion {
		t.Fatalf("expected schema version %d after migration, got %d (err=%v)", CurrentSchemaVersion, ver, err)
	}
}

func TestSQLiteSchemaVersionAndDowngradeGuard(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "data", "versioned.db")

	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open fresh store: %v", err)
	}
	ver, err := st.SchemaVersion(ctx)
	if err != nil || ver != CurrentSchemaVersion {
		_ = st.Close()
		t.Fatalf("expected fresh db schema version %d, got %d (err=%v)", CurrentSchemaVersion, ver, err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}

	// Simulate a future binary database that dropped installed_models and bumped user_version = 99.
	rawDB, err := sql.Open("sqlite", buildSQLiteDSN(dbPath))
	if err != nil {
		t.Fatalf("open raw sqlite: %v", err)
	}
	if _, err := rawDB.Exec(`DROP TABLE installed_models; PRAGMA user_version = 99;`); err != nil {
		_ = rawDB.Close()
		t.Fatalf("seed future schema: %v", err)
	}
	_ = rawDB.Close()

	stFuture, err := Open(dbPath)
	if err == nil {
		_ = stFuture.Close()
		t.Fatal("expected Open to refuse database with newer PRAGMA user_version")
	}
	if !strings.Contains(err.Error(), "v99") {
		t.Fatalf("expected clear version mismatch error mentioning v99, got: %v", err)
	}

	// Verify Open did NOT mutate the future database by recreating dropped tables before rejecting it.
	verifyDB, err := sql.Open("sqlite", buildSQLiteDSN(dbPath))
	if err != nil {
		t.Fatalf("open verify sqlite: %v", err)
	}
	defer verifyDB.Close()
	var tableCount int
	if err := verifyDB.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'installed_models'`).Scan(&tableCount); err != nil {
		t.Fatalf("check sqlite_master: %v", err)
	}
	if tableCount != 0 {
		t.Fatalf("Open mutated future database before rejecting it: installed_models recreated (count=%d)", tableCount)
	}
}

func TestSQLiteMigrationRollbackAndTargetInvariant(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "data", "rollback.db")
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	rawDB, err := sql.Open("sqlite", buildSQLiteDSN(dbPath))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer rawDB.Close()

	// Negative user_version must fail closed.
	if _, err := rawDB.Exec("PRAGMA user_version = -1"); err != nil {
		t.Fatalf("set negative user_version: %v", err)
	}
	if err := checkSchemaVersionCompatibility(rawDB); err == nil || !strings.Contains(err.Error(), "negative") {
		t.Fatalf("expected negative schema version rejection, got: %v", err)
	}
	if _, err := rawDB.Exec("PRAGMA user_version = 0"); err != nil {
		t.Fatalf("reset user_version: %v", err)
	}

	// Failing migration must roll back both DDL and PRAGMA user_version atomically.
	failing := []schemaMigration{
		{
			version: 1,
			name:    "broken_step",
			up: func(tx *sql.Tx) error {
				if _, err := tx.Exec(`CREATE TABLE temp_should_rollback (id INTEGER PRIMARY KEY)`); err != nil {
					return err
				}
				return os.ErrInvalid
			},
		},
	}
	if err := runMigrationList(rawDB, failing, 1); err == nil {
		t.Fatal("expected failing migration to return error")
	}
	var ver int
	if err := rawDB.QueryRow(`PRAGMA user_version`).Scan(&ver); err != nil || ver != 0 {
		t.Fatalf("expected user_version rolled back to 0, got %d (err=%v)", ver, err)
	}
	var rolledBackCount int
	if err := rawDB.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'temp_should_rollback'`).Scan(&rolledBackCount); err != nil || rolledBackCount != 0 {
		t.Fatalf("expected DDL rolled back, got count=%d err=%v", rolledBackCount, err)
	}

	// Target mismatch (missing registered migration for targetVersion) must fail explicitly.
	if err := runMigrationList(rawDB, nil, 1); err == nil || !strings.Contains(err.Error(), "expected target v1") {
		t.Fatalf("expected target version invariant error, got: %v", err)
	}
}

func TestSQLiteBackupToCapturesWALDataAndRefusesExistingDest(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	dbPath := filepath.Join(root, "data", "app.db")

	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer st.Close()

	if err := st.SetSetting(ctx, "active_live2d_id", "local-hero"); err != nil {
		t.Fatalf("set setting: %v", err)
	}

	backupPath := filepath.Join(root, "backup", "app.db")
	if err := st.BackupTo(ctx, backupPath); err != nil {
		t.Fatalf("BackupTo failed: %v", err)
	}
	// Mutate live DB after backup to prove backup is an independent snapshot.
	if err := st.SetSetting(ctx, "active_live2d_id", "mutated-after-backup"); err != nil {
		t.Fatalf("mutate live db: %v", err)
	}

	// Existing destination must be refused rather than silently clobbered.
	if err := st.BackupTo(ctx, backupPath); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("expected BackupTo to refuse existing destination, got: %v", err)
	}

	restored, err := Open(backupPath)
	if err != nil {
		t.Fatalf("open backup sqlite: %v", err)
	}
	defer restored.Close()

	got, ok, err := restored.GetSetting(ctx, "active_live2d_id")
	if err != nil || !ok || got != "local-hero" {
		t.Fatalf("expected backup to preserve pre-mutation WAL state 'local-hero', got=%q ok=%v err=%v", got, ok, err)
	}
}

func TestMigrateIntermediateLLMAvatarSchema(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "data", "intermediate.db")
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	rawDB, err := sql.Open("sqlite", buildSQLiteDSN(dbPath))
	if err != nil {
		t.Fatalf("open intermediate sqlite: %v", err)
	}
	ddl := `
CREATE TABLE installed_models (
  model_id TEXT PRIMARY KEY,
  slot TEXT NOT NULL CHECK (slot IN ('llm', 'stt', 'tts', 'avatar')),
  version TEXT NOT NULL,
  local_path TEXT NOT NULL,
  sha256 TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'ready' CHECK (status IN ('downloading', 'ready', 'corrupted')),
  updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);
INSERT INTO installed_models (model_id, slot, version, local_path, sha256, status)
VALUES ('qwen3.5-4b', 'llm', 'v1', '/models/llm.gguf', 'abc', 'ready');
INSERT INTO installed_models (model_id, slot, version, local_path, sha256, status)
VALUES ('wav2lip256-onnx', 'avatar', 'v1', '/models/w.onnx', 'def', 'ready');
`
	if _, err := rawDB.Exec(ddl); err != nil {
		_ = rawDB.Close()
		t.Fatalf("seed intermediate table: %v", err)
	}
	_ = rawDB.Close()

	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open intermediate migrated store: %v", err)
	}
	defer st.Close()

	if _, ok, err := st.GetInstalledModel(ctx, "wav2lip256-onnx"); err != nil || ok {
		t.Fatalf("expected avatar row pruned from intermediate schema, got ok=%v err=%v", ok, err)
	}
	llm, ok, err := st.GetInstalledModel(ctx, "qwen3.5-4b")
	if err != nil || !ok || llm.SHA256 != "abc" {
		t.Fatalf("expected llm row preserved from intermediate schema, got %+v ok=%v err=%v", llm, ok, err)
	}
}

func TestListSettingsByPrefixExactMatch(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "data", "prefix.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer st.Close()

	// Empty result returns empty non-nil map.
	empty, err := st.ListSettingsByPrefix(ctx, "minigame_bindings_json:")
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("expected empty map for missing prefix, got map=%v err=%v", empty, err)
	}

	fixtures := map[string]string{
		"minigame_bindings_json:muxiaokui":   `{"local-a":{}}`,
		"minigame_bindings_json:local-alice": `{"local-b":{}}`,
		"minigameXbindingsXjson:wildcard":    `{"must_not_match":true}`,
		"MINIGAME_BINDINGS_JSON:upper":       `{"must_not_match_case":true}`,
		"minigame_bindings_json":             `{"shorter_than_prefix":true}`,
		"active_live2d_id":                   "muxiaokui",
	}
	for k, v := range fixtures {
		if err := st.SetSetting(ctx, k, v); err != nil {
			t.Fatalf("set %q: %v", k, err)
		}
	}

	got, err := st.ListSettingsByPrefix(ctx, "minigame_bindings_json:")
	if err != nil {
		t.Fatalf("ListSettingsByPrefix failed: %v", err)
	}
	if len(got) != 2 || got["minigame_bindings_json:muxiaokui"] != `{"local-a":{}}` || got["minigame_bindings_json:local-alice"] != `{"local-b":{}}` {
		t.Fatalf("unexpected exact prefix matches: %+v", got)
	}
}
