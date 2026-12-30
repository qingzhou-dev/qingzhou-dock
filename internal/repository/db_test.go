package repository

import (
	"database/sql"
	"path/filepath"
	"testing"
)

func TestOpenSQLiteAndMigrations(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "test.db")
	db, err := OpenSQLite(dbPath)
	if err != nil {
		t.Fatalf("OpenSQLite failed: %v", err)
	}
	defer db.Close()

	tables := []string{
		"users", "storage_mounts", "libraries", "user_library_permissions",
		"media_items", "media_items_fts", "media_sources", "media_streams",
		"playback_tokens", "persons", "media_credits", "genres", "media_genres",
		"collections", "collection_items", "user_media_data", "system_settings", "scan_tasks",
	}
	for _, tbl := range tables {
		var name string
		err := db.QueryRow(`SELECT name FROM sqlite_master WHERE name = ?`, tbl).Scan(&name)
		if err != nil {
			t.Fatalf("expected table %q to exist: %v", tbl, err)
		}
	}

	// Verify FTS5 trigger sync on media_items insert/update.
	_, err = db.Exec(`INSERT INTO storage_mounts (name, driver_type, base_path) VALUES ('local', 'local', '/tmp')`)
	if err != nil {
		t.Fatalf("insert mount: %v", err)
	}
	_, err = db.Exec(`INSERT INTO libraries (name, media_type, mount_id) VALUES ('movies', 'movie', 1)`)
	if err != nil {
		t.Fatalf("insert library: %v", err)
	}
	_, err = db.Exec(`INSERT INTO media_items (library_id, item_type, title, original_title, overview) VALUES (1, 'movie', '盗梦空间', 'Inception', 'Dreams within dreams')`)
	if err != nil {
		t.Fatalf("insert media_item: %v", err)
	}

	var matchedID int64
	if err := db.QueryRow(`SELECT rowid FROM media_items_fts WHERE media_items_fts MATCH 'Inception'`).Scan(&matchedID); err != nil {
		t.Fatalf("fts search failed: %v", err)
	}
	if matchedID != 1 {
		t.Fatalf("expected fts rowid 1, got %d", matchedID)
	}
}

func TestMigrateLibrariesMixedTypePreservesForeignKeys(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "legacy.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// Create legacy schema without 'mixed' in libraries CHECK constraint.
	legacyDDL := `
	PRAGMA foreign_keys = ON;
	CREATE TABLE storage_mounts (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL UNIQUE,
		driver_type TEXT NOT NULL DEFAULT 'local',
		base_path TEXT NOT NULL,
		config_json TEXT NOT NULL DEFAULT '{}',
		redirect_enabled INTEGER NOT NULL DEFAULT 0,
		created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
		updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
	);
	CREATE TABLE libraries (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL UNIQUE,
		media_type TEXT NOT NULL CHECK(media_type IN ('movie', 'tv', 'anime')),
		mount_id INTEGER NOT NULL REFERENCES storage_mounts(id) ON DELETE RESTRICT,
		root_paths_json TEXT NOT NULL DEFAULT '[""]',
		scan_cron TEXT NOT NULL DEFAULT '',
		watch_enabled INTEGER NOT NULL DEFAULT 1,
		scraper_config_json TEXT NOT NULL DEFAULT '{}',
		last_scanned_at DATETIME,
		created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
		updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
	);
	INSERT INTO storage_mounts (name, driver_type, base_path) VALUES ('nas', 'local', '/media');
	INSERT INTO libraries (name, media_type, mount_id) VALUES ('old-movies', 'movie', 1);
	`
	if _, err := db.Exec(legacyDDL); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	// Re-open through OpenSQLite to trigger all migrations.
	migrated, err := OpenSQLite(dbPath)
	if err != nil {
		t.Fatalf("OpenSQLite migration failed: %v", err)
	}
	defer migrated.Close()

	// Inserting a 'mixed' library must succeed and referencing media_items must keep valid FKs.
	if _, err := migrated.Exec(`INSERT INTO libraries (name, media_type, mount_id) VALUES ('all', 'mixed', 1)`); err != nil {
		t.Fatalf("insert mixed library failed: %v", err)
	}
	if _, err := migrated.Exec(`INSERT INTO media_items (library_id, item_type, title) VALUES (2, 'movie', 'Inception')`); err != nil {
		t.Fatalf("insert media_item into mixed library failed: %v", err)
	}
	// Ensure no table DDL references libraries_old.
	rows, err := migrated.Query(`SELECT name, sql FROM sqlite_master WHERE type = 'table' AND sql LIKE '%libraries_old%'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	if rows.Next() {
		var name, ddl string
		_ = rows.Scan(&name, &ddl)
		t.Fatalf("table %q still references libraries_old: %s", name, ddl)
	}
}
