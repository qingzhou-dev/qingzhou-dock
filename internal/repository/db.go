package repository

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	_ "github.com/glebarez/go-sqlite"
)

// OpenSQLite opens a SQLite connection configured for WAL mode and runs schema migrations.
func OpenSQLite(dbPath string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open sqlite %s: %w", dbPath, err)
	}

	// SQLite WAL mode supports concurrent readers with a single serialized writer.
	// MaxOpenConns(2) allows one connection for writes and one for reads,
	// reducing read-blocking during write operations.
	db.SetMaxOpenConns(2)
	db.SetMaxIdleConns(2)

	pragmas := []string{
		"PRAGMA journal_mode = WAL;",
		"PRAGMA synchronous = NORMAL;",
		"PRAGMA foreign_keys = ON;",
		"PRAGMA busy_timeout = 5000;",
	}
	for _, p := range pragmas {
		if _, err := db.Exec(p); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("apply pragma %q: %w", p, err)
		}
	}

	if err := migrate(context.Background(), db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

func migrate(ctx context.Context, db *sql.DB) error {
	if _, err := db.ExecContext(ctx, initialSchemaSQL); err != nil {
		return fmt.Errorf("run initial schema migration: %w", err)
	}
	if err := ensureMediaItemsLocalStatus(ctx, db); err != nil {
		return fmt.Errorf("upgrade media_items check constraint: %w", err)
	}
	if err := ensureLibrariesMixedType(ctx, db); err != nil {
		return fmt.Errorf("upgrade libraries check constraint: %w", err)
	}
	if err := seedAndBackfillRBAC(ctx, db); err != nil {
		return fmt.Errorf("seed rbac: %w", err)
	}
	return nil
}

func ensureMediaItemsLocalStatus(ctx context.Context, db *sql.DB) error {
	var ddl string
	if err := db.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'media_items'`).Scan(&ddl); err != nil {
		return err
	}
	if strings.Contains(ddl, "'local'") {
		return nil
	}

	if _, err := db.ExecContext(ctx, `PRAGMA foreign_keys = OFF;`); err != nil {
		return err
	}
	defer func() { _, _ = db.ExecContext(ctx, `PRAGMA foreign_keys = ON;`) }()

	// Use rename-based migration: rename old table to _old, create new table,
	// copy data, rename new to media_items, then drop _old.
	// This ensures a valid media_items table always exists even if the process crashes mid-migration.
	upgradeSQL := `
	BEGIN TRANSACTION;
	DROP TRIGGER IF EXISTS media_items_ai;
	DROP TRIGGER IF EXISTS media_items_ad;
	DROP TRIGGER IF EXISTS media_items_au;
	ALTER TABLE media_items RENAME TO media_items_old;
	CREATE TABLE media_items_new (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		library_id INTEGER NOT NULL REFERENCES libraries(id) ON DELETE CASCADE,
		item_type TEXT NOT NULL CHECK(item_type IN ('movie', 'series', 'season', 'episode')),
		parent_id INTEGER REFERENCES media_items_new(id) ON DELETE CASCADE,
		season_number INTEGER NOT NULL DEFAULT 0,
		episode_number INTEGER NOT NULL DEFAULT 0,
		title TEXT NOT NULL,
		original_title TEXT NOT NULL DEFAULT '',
		sort_title TEXT NOT NULL DEFAULT '',
		overview TEXT NOT NULL DEFAULT '',
		tagline TEXT NOT NULL DEFAULT '',
		release_date TEXT NOT NULL DEFAULT '',
		year INTEGER NOT NULL DEFAULT 0,
		runtime_sec INTEGER NOT NULL DEFAULT 0,
		rating REAL NOT NULL DEFAULT 0,
		tmdb_id INTEGER,
		imdb_id TEXT NOT NULL DEFAULT '',
		poster_path TEXT NOT NULL DEFAULT '',
		backdrop_path TEXT NOT NULL DEFAULT '',
		locked_fields_json TEXT NOT NULL DEFAULT '[]',
		match_status TEXT NOT NULL DEFAULT 'unmatched' CHECK(match_status IN ('matched', 'unmatched', 'manual', 'local')),
		created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
		updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
	);
	INSERT INTO media_items_new SELECT * FROM media_items_old;
	DROP TABLE media_items_old;
	ALTER TABLE media_items_new RENAME TO media_items;
	CREATE INDEX IF NOT EXISTS idx_media_items_library_type ON media_items(library_id, item_type);
	CREATE INDEX IF NOT EXISTS idx_media_items_parent ON media_items(parent_id, season_number, episode_number);
	CREATE INDEX IF NOT EXISTS idx_media_items_tmdb ON media_items(library_id, item_type, tmdb_id);
	CREATE INDEX IF NOT EXISTS idx_media_items_match_status ON media_items(library_id, match_status);
	CREATE TRIGGER media_items_ai AFTER INSERT ON media_items BEGIN
		INSERT INTO media_items_fts(rowid, title, original_title, overview)
		VALUES (new.id, new.title, new.original_title, new.overview);
	END;
	CREATE TRIGGER media_items_ad AFTER DELETE ON media_items BEGIN
		INSERT INTO media_items_fts(media_items_fts, rowid, title, original_title, overview)
		VALUES ('delete', old.id, old.title, old.original_title, old.overview);
	END;
	CREATE TRIGGER media_items_au AFTER UPDATE ON media_items BEGIN
		INSERT INTO media_items_fts(media_items_fts, rowid, title, original_title, overview)
		VALUES ('delete', old.id, old.title, old.original_title, old.overview);
		INSERT INTO media_items_fts(rowid, title, original_title, overview)
		VALUES (new.id, new.title, new.original_title, new.overview);
	END;
	INSERT INTO media_items_fts(media_items_fts) VALUES('rebuild');
	COMMIT;
	`
	_, err := db.ExecContext(ctx, upgradeSQL)
	return err
}

func ensureLibrariesMixedType(ctx context.Context, db *sql.DB) error {
	var ddl string
	if err := db.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'libraries'`).Scan(&ddl); err != nil {
		return err
	}
	if strings.Contains(ddl, "'mixed'") {
		return nil
	}

	if _, err := db.ExecContext(ctx, `PRAGMA foreign_keys = OFF;`); err != nil {
		return err
	}
	defer func() { _, _ = db.ExecContext(ctx, `PRAGMA foreign_keys = ON;`) }()

	// Keep legacy_alter_table ON so SQLite does not rewrite foreign keys in child tables
	// (media_items, scan_tasks, rss_feeds, etc.) to reference libraries_old during rename.
	if _, err := db.ExecContext(ctx, `PRAGMA legacy_alter_table = ON;`); err != nil {
		return err
	}
	defer func() { _, _ = db.ExecContext(ctx, `PRAGMA legacy_alter_table = OFF;`) }()

	upgradeSQL := `
	BEGIN TRANSACTION;
	ALTER TABLE libraries RENAME TO libraries_old;
	CREATE TABLE libraries_new (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL UNIQUE,
		media_type TEXT NOT NULL CHECK(media_type IN ('movie', 'tv', 'anime', 'mixed')),
		mount_id INTEGER NOT NULL REFERENCES storage_mounts(id) ON DELETE RESTRICT,
		root_paths_json TEXT NOT NULL DEFAULT '[""]',
		scan_cron TEXT NOT NULL DEFAULT '',
		watch_enabled INTEGER NOT NULL DEFAULT 1,
		scraper_config_json TEXT NOT NULL DEFAULT '{}',
		last_scanned_at DATETIME,
		created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
		updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
	);
	INSERT INTO libraries_new SELECT * FROM libraries_old;
	DROP TABLE libraries_old;
	ALTER TABLE libraries_new RENAME TO libraries;
	COMMIT;
	`
	_, err := db.ExecContext(ctx, upgradeSQL)
	return err
}

func seedAndBackfillRBAC(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, `
		INSERT OR IGNORE INTO roles(name, description, is_system, is_admin, all_libraries)
		VALUES
			('admin', '系统超级管理员，拥有平台配置权限与全部媒体库访问权限', 1, 1, 1),
			('member', '默认家庭成员角色，仅可访问该角色授权的媒体库', 1, 0, 0)
	`)
	if err != nil {
		return err
	}

	var adminRoleID, memberRoleID int64
	if err := db.QueryRowContext(ctx, `SELECT id FROM roles WHERE name = 'admin'`).Scan(&adminRoleID); err != nil {
		return err
	}
	if err := db.QueryRowContext(ctx, `SELECT id FROM roles WHERE name = 'member'`).Scan(&memberRoleID); err != nil {
		return err
	}

	// Backfill any existing users that do not yet have RBAC user_roles rows.
	rows, err := db.QueryContext(ctx, `
		SELECT u.id, u.role FROM users u
		WHERE NOT EXISTS (SELECT 1 FROM user_roles ur WHERE ur.user_id = u.id)
	`)
	if err != nil {
		return err
	}
	type legacyUser struct {
		id   int64
		role string
	}
	var legacy []legacyUser
	for rows.Next() {
		var lu legacyUser
		if err := rows.Scan(&lu.id, &lu.role); err == nil {
			legacy = append(legacy, lu)
		}
	}
	rows.Close()

	for _, lu := range legacy {
		targetRoleID := memberRoleID
		if lu.role == "admin" {
			targetRoleID = adminRoleID
		}
		if _, err := db.ExecContext(ctx, `INSERT OR IGNORE INTO user_roles(user_id, role_id) VALUES(?, ?)`, lu.id, targetRoleID); err != nil {
			return err
		}
	}
	return nil
}
