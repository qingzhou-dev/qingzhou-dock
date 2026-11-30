package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/qingzhou-dev/qingzhou-dock/internal/model"
)

// --- Storage Mounts ---

func (s *Store) CreateMount(ctx context.Context, m *model.StorageMount) (*model.StorageMount, error) {
	if m.ConfigJSON == "" {
		m.ConfigJSON = "{}"
	}
	redir := 0
	if m.RedirectEnabled {
		redir = 1
	}
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO storage_mounts(name, driver_type, base_path, config_json, redirect_enabled)
		VALUES(?, ?, ?, ?, ?)
	`, m.Name, string(m.DriverType), m.BasePath, m.ConfigJSON, redir)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	return s.GetMount(ctx, id)
}

func (s *Store) GetMount(ctx context.Context, id int64) (*model.StorageMount, error) {
	var m model.StorageMount
	var drv string
	var redir int
	err := s.db.QueryRowContext(ctx, `
		SELECT id, name, driver_type, base_path, config_json, redirect_enabled, created_at, updated_at
		FROM storage_mounts WHERE id = ?
	`, id).Scan(&m.ID, &m.Name, &drv, &m.BasePath, &m.ConfigJSON, &redir, &m.CreatedAt, &m.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	m.DriverType = model.DriverType(drv)
	m.RedirectEnabled = redir == 1
	return &m, nil
}

func (s *Store) ListMounts(ctx context.Context) ([]model.StorageMount, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, driver_type, base_path, config_json, redirect_enabled, created_at, updated_at
		FROM storage_mounts ORDER BY id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.StorageMount
	for rows.Next() {
		var m model.StorageMount
		var drv string
		var redir int
		if err := rows.Scan(&m.ID, &m.Name, &drv, &m.BasePath, &m.ConfigJSON, &redir, &m.CreatedAt, &m.UpdatedAt); err != nil {
			return nil, err
		}
		m.DriverType = model.DriverType(drv)
		m.RedirectEnabled = redir == 1
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) UpdateMount(ctx context.Context, m *model.StorageMount) error {
	if m.ConfigJSON == "" {
		m.ConfigJSON = "{}"
	}
	redir := 0
	if m.RedirectEnabled {
		redir = 1
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE storage_mounts
		SET name = ?, driver_type = ?, base_path = ?, config_json = ?, redirect_enabled = ?, updated_at = CURRENT_TIMESTAMP
		WHERE id = ?
	`, m.Name, string(m.DriverType), m.BasePath, m.ConfigJSON, redir, m.ID)
	return err
}

func (s *Store) DeleteMount(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM storage_mounts WHERE id = ?`, id)
	return err
}

// --- Libraries ---

func (s *Store) CreateLibrary(ctx context.Context, lib *model.Library) (*model.Library, error) {
	if len(lib.RootPaths) == 0 {
		lib.RootPaths = []string{""}
	}
	rootsJSON, _ := json.Marshal(lib.RootPaths)
	if lib.ScraperConfigJSON == "" {
		lib.ScraperConfigJSON = "{}"
	}
	watch := 0
	if lib.WatchEnabled {
		watch = 1
	}
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO libraries(name, media_type, mount_id, root_paths_json, scan_cron, watch_enabled, scraper_config_json)
		VALUES(?, ?, ?, ?, ?, ?, ?)
	`, lib.Name, string(lib.MediaType), lib.MountID, string(rootsJSON), lib.ScanCron, watch, lib.ScraperConfigJSON)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	return s.GetLibrary(ctx, id)
}

func (s *Store) GetLibrary(ctx context.Context, id int64) (*model.Library, error) {
	var lib model.Library
	var mtype, rootsJSON string
	var watch int
	var lastScan sql.NullTime
	err := s.db.QueryRowContext(ctx, `
		SELECT id, name, media_type, mount_id, root_paths_json, scan_cron, watch_enabled, scraper_config_json, last_scanned_at, created_at, updated_at
		FROM libraries WHERE id = ?
	`, id).Scan(&lib.ID, &lib.Name, &mtype, &lib.MountID, &rootsJSON, &lib.ScanCron, &watch, &lib.ScraperConfigJSON, &lastScan, &lib.CreatedAt, &lib.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	lib.MediaType = model.MediaType(mtype)
	lib.WatchEnabled = watch == 1
	_ = json.Unmarshal([]byte(rootsJSON), &lib.RootPaths)
	if lastScan.Valid {
		t := lastScan.Time
		lib.LastScannedAt = &t
	}
	return &lib, nil
}

func (s *Store) ListLibraries(ctx context.Context) ([]model.Library, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, media_type, mount_id, root_paths_json, scan_cron, watch_enabled, scraper_config_json, last_scanned_at, created_at, updated_at
		FROM libraries ORDER BY id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanLibraries(rows)
}

func (s *Store) ListLibrariesByIDs(ctx context.Context, ids []int64) ([]model.Library, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	query, args := buildInClause(`
		SELECT id, name, media_type, mount_id, root_paths_json, scan_cron, watch_enabled, scraper_config_json, last_scanned_at, created_at, updated_at
		FROM libraries WHERE id IN (%s) ORDER BY id ASC
	`, ids)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanLibraries(rows)
}

func (s *Store) UpdateLibrary(ctx context.Context, lib *model.Library) error {
	if len(lib.RootPaths) == 0 {
		lib.RootPaths = []string{""}
	}
	rootsJSON, _ := json.Marshal(lib.RootPaths)
	if lib.ScraperConfigJSON == "" {
		lib.ScraperConfigJSON = "{}"
	}
	watch := 0
	if lib.WatchEnabled {
		watch = 1
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE libraries
		SET name = ?, media_type = ?, mount_id = ?, root_paths_json = ?, scan_cron = ?, watch_enabled = ?, scraper_config_json = ?, updated_at = CURRENT_TIMESTAMP
		WHERE id = ?
	`, lib.Name, string(lib.MediaType), lib.MountID, string(rootsJSON), lib.ScanCron, watch, lib.ScraperConfigJSON, lib.ID)
	return err
}

func (s *Store) TouchLibraryScanned(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE libraries SET last_scanned_at = CURRENT_TIMESTAMP WHERE id = ?`, id)
	return err
}

func (s *Store) DeleteLibrary(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM libraries WHERE id = ?`, id)
	return err
}

func scanLibraries(rows *sql.Rows) ([]model.Library, error) {
	var out []model.Library
	for rows.Next() {
		var lib model.Library
		var mtype, rootsJSON string
		var watch int
		var lastScan sql.NullTime
		if err := rows.Scan(&lib.ID, &lib.Name, &mtype, &lib.MountID, &rootsJSON, &lib.ScanCron, &watch, &lib.ScraperConfigJSON, &lastScan, &lib.CreatedAt, &lib.UpdatedAt); err != nil {
			return nil, err
		}
		lib.MediaType = model.MediaType(mtype)
		lib.WatchEnabled = watch == 1
		_ = json.Unmarshal([]byte(rootsJSON), &lib.RootPaths)
		if lastScan.Valid {
			t := lastScan.Time
			lib.LastScannedAt = &t
		}
		out = append(out, lib)
	}
	return out, rows.Err()
}
