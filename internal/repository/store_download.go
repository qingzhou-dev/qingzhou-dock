package repository

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/qingzhou-dev/qingzhou-dock/internal/model"
)

func boolToInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func nullableInt64Arg(p *int64) sql.NullInt64 {
	if p == nil || *p <= 0 {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: *p, Valid: true}
}

func nullableTimePtr(nt sql.NullTime) *time.Time {
	if !nt.Valid {
		return nil
	}
	t := nt.Time
	return &t
}

func nullableInt64Ptr(ni sql.NullInt64) *int64 {
	if !ni.Valid {
		return nil
	}
	v := ni.Int64
	return &v
}

// --- RSS Feeds ---

func (s *Store) CreateRSSFeed(ctx context.Context, f *model.RSSFeed) (*model.RSSFeed, error) {
	if f.PollIntervalMin <= 0 {
		f.PollIntervalMin = 5
	}
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO rss_feeds(
			name, url, enabled, library_id, qb_category, qb_save_path, qb_tags, qb_paused,
			include_keywords, exclude_keywords, proxy_url, user_agent, poll_interval_min,
			skip_initial, initial_synced
		)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		strings.TrimSpace(f.Name),
		strings.TrimSpace(f.URL),
		boolToInt(f.Enabled),
		nullableInt64Arg(f.LibraryID),
		strings.TrimSpace(f.QBCategory),
		strings.TrimSpace(f.QBSavePath),
		strings.TrimSpace(f.QBTags),
		boolToInt(f.QBPaused),
		strings.TrimSpace(f.IncludeKeywords),
		strings.TrimSpace(f.ExcludeKeywords),
		strings.TrimSpace(f.ProxyURL),
		strings.TrimSpace(f.UserAgent),
		f.PollIntervalMin,
		boolToInt(f.SkipInitial),
		boolToInt(f.InitialSynced),
	)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	return s.GetRSSFeed(ctx, id)
}

func (s *Store) GetRSSFeed(ctx context.Context, id int64) (*model.RSSFeed, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, name, url, enabled, library_id, qb_category, qb_save_path, qb_tags, qb_paused,
		       include_keywords, exclude_keywords, proxy_url, user_agent, poll_interval_min,
		       skip_initial, initial_synced, last_polled_at, last_error, created_at, updated_at
		FROM rss_feeds WHERE id = ?
	`, id)
	f, err := scanRSSFeed(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return f, err
}

func (s *Store) ListRSSFeeds(ctx context.Context) ([]model.RSSFeed, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, url, enabled, library_id, qb_category, qb_save_path, qb_tags, qb_paused,
		       include_keywords, exclude_keywords, proxy_url, user_agent, poll_interval_min,
		       skip_initial, initial_synced, last_polled_at, last_error, created_at, updated_at
		FROM rss_feeds ORDER BY id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]model.RSSFeed, 0)
	for rows.Next() {
		f, err := scanRSSFeed(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *f)
	}
	return out, rows.Err()
}

func (s *Store) UpdateRSSFeed(ctx context.Context, f *model.RSSFeed) (*model.RSSFeed, error) {
	if f.PollIntervalMin <= 0 {
		f.PollIntervalMin = 5
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE rss_feeds
		SET name = ?, url = ?, enabled = ?, library_id = ?, qb_category = ?, qb_save_path = ?,
		    qb_tags = ?, qb_paused = ?, include_keywords = ?, exclude_keywords = ?,
		    proxy_url = ?, user_agent = ?, poll_interval_min = ?, skip_initial = ?,
		    updated_at = CURRENT_TIMESTAMP
		WHERE id = ?
	`,
		strings.TrimSpace(f.Name),
		strings.TrimSpace(f.URL),
		boolToInt(f.Enabled),
		nullableInt64Arg(f.LibraryID),
		strings.TrimSpace(f.QBCategory),
		strings.TrimSpace(f.QBSavePath),
		strings.TrimSpace(f.QBTags),
		boolToInt(f.QBPaused),
		strings.TrimSpace(f.IncludeKeywords),
		strings.TrimSpace(f.ExcludeKeywords),
		strings.TrimSpace(f.ProxyURL),
		strings.TrimSpace(f.UserAgent),
		f.PollIntervalMin,
		boolToInt(f.SkipInitial),
		f.ID,
	)
	if err != nil {
		return nil, err
	}
	return s.GetRSSFeed(ctx, f.ID)
}

func (s *Store) RecordRSSFeedPoll(ctx context.Context, feedID int64, markInitialSynced bool, lastErr string) error {
	if markInitialSynced {
		_, err := s.db.ExecContext(ctx, `
			UPDATE rss_feeds
			SET last_polled_at = CURRENT_TIMESTAMP, initial_synced = 1, last_error = ?, updated_at = CURRENT_TIMESTAMP
			WHERE id = ?
		`, lastErr, feedID)
		return err
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE rss_feeds
		SET last_polled_at = CURRENT_TIMESTAMP, last_error = ?, updated_at = CURRENT_TIMESTAMP
		WHERE id = ?
	`, lastErr, feedID)
	return err
}

func (s *Store) DeleteRSSFeed(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM rss_feeds WHERE id = ?`, id)
	return err
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanRSSFeed(r rowScanner) (*model.RSSFeed, error) {
	var f model.RSSFeed
	var enabled, paused, skipInitial, initialSynced int
	var libID sql.NullInt64
	var lastPolled sql.NullTime
	if err := r.Scan(
		&f.ID, &f.Name, &f.URL, &enabled, &libID, &f.QBCategory, &f.QBSavePath, &f.QBTags, &paused,
		&f.IncludeKeywords, &f.ExcludeKeywords, &f.ProxyURL, &f.UserAgent, &f.PollIntervalMin,
		&skipInitial, &initialSynced, &lastPolled, &f.LastError, &f.CreatedAt, &f.UpdatedAt,
	); err != nil {
		return nil, err
	}
	f.Enabled = enabled == 1
	f.QBPaused = paused == 1
	f.SkipInitial = skipInitial == 1
	f.InitialSynced = initialSynced == 1
	f.LibraryID = nullableInt64Ptr(libID)
	f.LastPolledAt = nullableTimePtr(lastPolled)
	return &f, nil
}

// --- Download Jobs ---

func (s *Store) CreateDownloadJob(ctx context.Context, j *model.DownloadJob) (*model.DownloadJob, error) {
	if j.Status == "" {
		j.Status = model.DownloadQueued
	}
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO download_jobs(
			feed_id, library_id, item_guid, title, torrent_url, torrent_hash,
			qb_category, qb_tags, save_path, total_size, progress, dl_speed, up_speed, eta_sec,
			qb_state, status, error_message, scan_task_id, completed_at, scanned_at
		)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		nullableInt64Arg(j.FeedID),
		nullableInt64Arg(j.LibraryID),
		strings.TrimSpace(j.ItemGUID),
		strings.TrimSpace(j.Title),
		strings.TrimSpace(j.TorrentURL),
		strings.ToLower(strings.TrimSpace(j.TorrentHash)),
		strings.TrimSpace(j.QBCategory),
		strings.TrimSpace(j.QBTags),
		strings.TrimSpace(j.SavePath),
		j.TotalSize,
		j.Progress,
		j.DlSpeed,
		j.UpSpeed,
		j.EtaSec,
		strings.TrimSpace(j.QBState),
		string(j.Status),
		j.ErrorMessage,
		nullableInt64Arg(j.ScanTaskID),
		j.CompletedAt,
		j.ScannedAt,
	)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	return s.GetDownloadJob(ctx, id)
}

func (s *Store) GetDownloadJob(ctx context.Context, id int64) (*model.DownloadJob, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, feed_id, library_id, item_guid, title, torrent_url, torrent_hash,
		       qb_category, qb_tags, save_path, total_size, progress, dl_speed, up_speed, eta_sec,
		       qb_state, status, error_message, scan_task_id, completed_at, scanned_at, created_at, updated_at
		FROM download_jobs WHERE id = ?
	`, id)
	j, err := scanDownloadJob(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return j, err
}

func (s *Store) FindDownloadJobByFeedGUID(ctx context.Context, feedID int64, guid string) (*model.DownloadJob, error) {
	if feedID <= 0 || strings.TrimSpace(guid) == "" {
		return nil, ErrNotFound
	}
	row := s.db.QueryRowContext(ctx, `
		SELECT id, feed_id, library_id, item_guid, title, torrent_url, torrent_hash,
		       qb_category, qb_tags, save_path, total_size, progress, dl_speed, up_speed, eta_sec,
		       qb_state, status, error_message, scan_task_id, completed_at, scanned_at, created_at, updated_at
		FROM download_jobs WHERE feed_id = ? AND item_guid = ?
		ORDER BY id DESC LIMIT 1
	`, feedID, strings.TrimSpace(guid))
	j, err := scanDownloadJob(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return j, err
}

func (s *Store) FindDownloadJobByHash(ctx context.Context, hash string) (*model.DownloadJob, error) {
	clean := strings.ToLower(strings.TrimSpace(hash))
	if clean == "" {
		return nil, ErrNotFound
	}
	row := s.db.QueryRowContext(ctx, `
		SELECT id, feed_id, library_id, item_guid, title, torrent_url, torrent_hash,
		       qb_category, qb_tags, save_path, total_size, progress, dl_speed, up_speed, eta_sec,
		       qb_state, status, error_message, scan_task_id, completed_at, scanned_at, created_at, updated_at
		FROM download_jobs WHERE torrent_hash = ?
		ORDER BY id DESC LIMIT 1
	`, clean)
	j, err := scanDownloadJob(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return j, err
}

func (s *Store) ListDownloadJobs(ctx context.Context, feedID int64, status string, limit, offset int) ([]model.DownloadJob, int, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}

	var conds []string
	var args []any
	if feedID > 0 {
		conds = append(conds, "feed_id = ?")
		args = append(args, feedID)
	}
	if s := strings.TrimSpace(status); s != "" {
		conds = append(conds, "status = ?")
		args = append(args, s)
	}
	where := ""
	if len(conds) > 0 {
		where = "WHERE " + strings.Join(conds, " AND ")
	}

	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM download_jobs `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	qArgs := append(append([]any(nil), args...), limit, offset)
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, feed_id, library_id, item_guid, title, torrent_url, torrent_hash,
		       qb_category, qb_tags, save_path, total_size, progress, dl_speed, up_speed, eta_sec,
		       qb_state, status, error_message, scan_task_id, completed_at, scanned_at, created_at, updated_at
		FROM download_jobs `+where+`
		ORDER BY created_at DESC, id DESC
		LIMIT ? OFFSET ?
	`, qArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]model.DownloadJob, 0)
	for rows.Next() {
		j, err := scanDownloadJob(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *j)
	}
	return out, total, rows.Err()
}

func (s *Store) ListSyncableDownloadJobs(ctx context.Context) ([]model.DownloadJob, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, feed_id, library_id, item_guid, title, torrent_url, torrent_hash,
		       qb_category, qb_tags, save_path, total_size, progress, dl_speed, up_speed, eta_sec,
		       qb_state, status, error_message, scan_task_id, completed_at, scanned_at, created_at, updated_at
		FROM download_jobs
		WHERE torrent_hash != '' AND status IN ('queued', 'downloading', 'completed')
		ORDER BY id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]model.DownloadJob, 0)
	for rows.Next() {
		j, err := scanDownloadJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *j)
	}
	return out, rows.Err()
}

func (s *Store) UpdateDownloadJobSubmission(ctx context.Context, id int64, hash string, status model.DownloadStatus, errMsg string) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE download_jobs
		SET torrent_hash = CASE WHEN ? != '' THEN ? ELSE torrent_hash END,
		    status = ?,
		    error_message = ?,
		    updated_at = CURRENT_TIMESTAMP
		WHERE id = ?
	`, strings.ToLower(strings.TrimSpace(hash)), strings.ToLower(strings.TrimSpace(hash)), string(status), errMsg, id)
	return err
}

func (s *Store) UpdateDownloadJobSync(ctx context.Context, j *model.DownloadJob) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE download_jobs
		SET save_path = ?, total_size = ?, progress = ?, dl_speed = ?, up_speed = ?, eta_sec = ?,
		    qb_state = ?, qb_category = ?, qb_tags = ?, status = ?, error_message = ?,
		    completed_at = ?, updated_at = CURRENT_TIMESTAMP
		WHERE id = ?
	`,
		j.SavePath, j.TotalSize, j.Progress, j.DlSpeed, j.UpSpeed, j.EtaSec,
		j.QBState, j.QBCategory, j.QBTags, string(j.Status), j.ErrorMessage,
		j.CompletedAt, j.ID,
	)
	return err
}

func (s *Store) MarkDownloadJobScanned(ctx context.Context, id int64, scanTaskID int64) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE download_jobs
		SET status = 'scanned', scan_task_id = ?, scanned_at = CURRENT_TIMESTAMP, updated_at = CURRENT_TIMESTAMP
		WHERE id = ?
	`, scanTaskID, id)
	return err
}

func (s *Store) DeleteDownloadJob(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM download_jobs WHERE id = ?`, id)
	return err
}

func scanDownloadJob(r rowScanner) (*model.DownloadJob, error) {
	var j model.DownloadJob
	var feedID, libID, scanTaskID sql.NullInt64
	var completedAt, scannedAt sql.NullTime
	var status string
	if err := r.Scan(
		&j.ID, &feedID, &libID, &j.ItemGUID, &j.Title, &j.TorrentURL, &j.TorrentHash,
		&j.QBCategory, &j.QBTags, &j.SavePath, &j.TotalSize, &j.Progress,
		&j.DlSpeed, &j.UpSpeed, &j.EtaSec, &j.QBState, &status, &j.ErrorMessage,
		&scanTaskID, &completedAt, &scannedAt, &j.CreatedAt, &j.UpdatedAt,
	); err != nil {
		return nil, err
	}
	j.FeedID = nullableInt64Ptr(feedID)
	j.LibraryID = nullableInt64Ptr(libID)
	j.ScanTaskID = nullableInt64Ptr(scanTaskID)
	j.CompletedAt = nullableTimePtr(completedAt)
	j.ScannedAt = nullableTimePtr(scannedAt)
	j.Status = model.DownloadStatus(status)
	return &j, nil
}
