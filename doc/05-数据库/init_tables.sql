-- ===================================================
-- 数据库最新基线表结构快照（Current Schema Snapshot）
-- 引擎：SQLite 3 (WAL + Foreign Keys ON)
-- 说明：仅存储非 DSH 的本机配置与本地模型安装元数据（共 3 张表）；
--       LLM 模型提供方、密钥与会话记录由 DSH ($DSH_HOME) 独占管理。
-- ===================================================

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
