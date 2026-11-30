package repository

import (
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
