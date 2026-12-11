package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/qingzhou-dev/qingzhou-dock/internal/model"
)

// ItemFilter filters top-level browse queries.
type ItemFilter struct {
	UserID       int64
	LibraryIDs   []int64
	LibraryID    int64
	ItemTypes    []model.ItemType
	MatchStatus  string
	WatchStatus  string // "watched", "unwatched", "in_progress"
	FavoriteOnly bool
	GenreID      int64
	Year         int
	Query        string
	SortBy       string // "added", "rating", "year", "title"
	Limit        int
	Offset       int
}

// ItemDetail aggregates a media item with its children, sources, streams, genres, and credits.
type ItemDetail struct {
	Item       model.MediaItem     `json:"item"`
	Sources    []SourceWithStreams `json:"sources,omitempty"`
	Children   []model.MediaItem   `json:"children,omitempty"`
	Genres     []model.Genre       `json:"genres,omitempty"`
	Credits    []model.MediaCredit `json:"credits,omitempty"`
	Collection *model.Collection   `json:"collection,omitempty"`
	UserData   *model.UserMediaData `json:"user_data,omitempty"`
}

// SourceWithStreams couples a physical source with its audio/video/subtitle streams.
type SourceWithStreams struct {
	model.MediaSource
	Streams []model.MediaStream `json:"streams,omitempty"`
}

// --- Media Items & Sources ---

func (s *Store) GetMediaItem(ctx context.Context, id int64) (*model.MediaItem, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, library_id, item_type, parent_id, season_number, episode_number,
		       title, original_title, sort_title, overview, tagline, release_date,
		       year, runtime_sec, rating, tmdb_id, imdb_id, poster_path, backdrop_path,
		       locked_fields_json, match_status, created_at, updated_at
		FROM media_items WHERE id = ?
	`, id)
	return scanMediaItemRow(row)
}

func (s *Store) FindMediaItemByTMDB(ctx context.Context, libraryID int64, itemType model.ItemType, tmdbID int64) (*model.MediaItem, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, library_id, item_type, parent_id, season_number, episode_number,
		       title, original_title, sort_title, overview, tagline, release_date,
		       year, runtime_sec, rating, tmdb_id, imdb_id, poster_path, backdrop_path,
		       locked_fields_json, match_status, created_at, updated_at
		FROM media_items
		WHERE library_id = ? AND item_type = ? AND tmdb_id = ?
		LIMIT 1
	`, libraryID, string(itemType), tmdbID)
	return scanMediaItemRow(row)
}

func (s *Store) FindChildItemByNumber(ctx context.Context, parentID int64, itemType model.ItemType, seasonNum, epNum int) (*model.MediaItem, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, library_id, item_type, parent_id, season_number, episode_number,
		       title, original_title, sort_title, overview, tagline, release_date,
		       year, runtime_sec, rating, tmdb_id, imdb_id, poster_path, backdrop_path,
		       locked_fields_json, match_status, created_at, updated_at
		FROM media_items
		WHERE parent_id = ? AND item_type = ? AND season_number = ? AND episode_number = ?
		LIMIT 1
	`, parentID, string(itemType), seasonNum, epNum)
	return scanMediaItemRow(row)
}

func (s *Store) FindUnmatchedSeriesByTitle(ctx context.Context, libraryID int64, title string) (*model.MediaItem, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, library_id, item_type, parent_id, season_number, episode_number,
		       title, original_title, sort_title, overview, tagline, release_date,
		       year, runtime_sec, rating, tmdb_id, imdb_id, poster_path, backdrop_path,
		       locked_fields_json, match_status, created_at, updated_at
		FROM media_items
		WHERE library_id = ? AND item_type = 'series' AND LOWER(title) = LOWER(?)
		LIMIT 1
	`, libraryID, title)
	return scanMediaItemRow(row)
}

func (s *Store) CreateMediaItem(ctx context.Context, item *model.MediaItem) (*model.MediaItem, error) {
	lockedJSON, _ := json.Marshal(item.LockedFields)
	if item.SortTitle == "" {
		item.SortTitle = item.Title
	}
	if item.MatchStatus == "" {
		item.MatchStatus = model.MatchUnmatched
	}
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO media_items(
			library_id, item_type, parent_id, season_number, episode_number,
			title, original_title, sort_title, overview, tagline, release_date,
			year, runtime_sec, rating, tmdb_id, imdb_id, poster_path, backdrop_path,
			locked_fields_json, match_status
		) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		item.LibraryID, string(item.ItemType), item.ParentID, item.SeasonNumber, item.EpisodeNumber,
		item.Title, item.OriginalTitle, item.SortTitle, item.Overview, item.Tagline, item.ReleaseDate,
		item.Year, item.RuntimeSec, item.Rating, item.TMDBID, item.IMDBID, item.PosterPath, item.BackdropPath,
		string(lockedJSON), string(item.MatchStatus),
	)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	return s.GetMediaItem(ctx, id)
}

// UpdateMediaItemMetadata updates metadata fields while preserving any field present in locked_fields.
func (s *Store) UpdateMediaItemMetadata(ctx context.Context, id int64, incoming *model.MediaItem) error {
	existing, err := s.GetMediaItem(ctx, id)
	if err != nil {
		return err
	}
	locked := make(map[string]bool)
	for _, f := range existing.LockedFields {
		locked[f] = true
	}

	pick := func(field, cur, next string) string {
		if locked[field] || next == "" {
			return cur
		}
		return next
	}

	title := pick("title", existing.Title, incoming.Title)
	origTitle := pick("original_title", existing.OriginalTitle, incoming.OriginalTitle)
	sortTitle := pick("sort_title", existing.SortTitle, incoming.SortTitle)
	overview := pick("overview", existing.Overview, incoming.Overview)
	tagline := pick("tagline", existing.Tagline, incoming.Tagline)
	releaseDate := pick("release_date", existing.ReleaseDate, incoming.ReleaseDate)
	posterPath := pick("poster_path", existing.PosterPath, incoming.PosterPath)
	backdropPath := pick("backdrop_path", existing.BackdropPath, incoming.BackdropPath)

	year := existing.Year
	if !locked["year"] && incoming.Year > 0 {
		year = incoming.Year
	}
	runtime := existing.RuntimeSec
	if !locked["runtime_sec"] && incoming.RuntimeSec > 0 {
		runtime = incoming.RuntimeSec
	}
	rating := existing.Rating
	if !locked["rating"] && incoming.Rating > 0 {
		rating = incoming.Rating
	}
	tmdbID := incoming.TMDBID
	if tmdbID == nil {
		tmdbID = existing.TMDBID
	}
	imdbID := existing.IMDBID
	if incoming.IMDBID != "" {
		imdbID = incoming.IMDBID
	}
	matchStatus := incoming.MatchStatus
	if matchStatus == "" {
		matchStatus = existing.MatchStatus
	}

	_, err = s.db.ExecContext(ctx, `
		UPDATE media_items SET
			title = ?, original_title = ?, sort_title = ?, overview = ?, tagline = ?,
			release_date = ?, year = ?, runtime_sec = ?, rating = ?,
			tmdb_id = ?, imdb_id = ?, poster_path = ?, backdrop_path = ?,
			match_status = ?, updated_at = CURRENT_TIMESTAMP
		WHERE id = ?
	`, title, origTitle, sortTitle, overview, tagline, releaseDate, year, runtime, rating, tmdbID, imdbID, posterPath, backdropPath, string(matchStatus), id)
	return err
}

func (s *Store) UpdateMediaItemManual(ctx context.Context, id int64, title, originalTitle, overview, releaseDate string, year int, lockFields []string) error {
	lockedJSON, _ := json.Marshal(lockFields)
	_, err := s.db.ExecContext(ctx, `
		UPDATE media_items SET
			title = ?, original_title = ?, sort_title = ?, overview = ?, release_date = ?, year = ?,
			locked_fields_json = ?, updated_at = CURRENT_TIMESTAMP
		WHERE id = ?
	`, title, originalTitle, title, overview, releaseDate, year, string(lockedJSON), id)
	return err
}

func (s *Store) SetMediaItemPoster(ctx context.Context, id int64, posterPath string, lockPoster bool) error {
	item, err := s.GetMediaItem(ctx, id)
	if err != nil {
		return err
	}
	locked := item.LockedFields
	if lockPoster {
		has := false
		for _, f := range locked {
			if f == "poster_path" {
				has = true
				break
			}
		}
		if !has {
			locked = append(locked, "poster_path")
		}
	}
	lockedJSON, _ := json.Marshal(locked)
	_, err = s.db.ExecContext(ctx, `
		UPDATE media_items SET poster_path = ?, locked_fields_json = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?
	`, posterPath, string(lockedJSON), id)
	return err
}

func (s *Store) SetMediaItemMatchStatus(ctx context.Context, id int64, status model.MatchStatus) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE media_items SET match_status = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?
	`, string(status), id)
	return err
}

func (s *Store) ListMediaItems(ctx context.Context, f ItemFilter) ([]model.MediaItem, int, error) {
	if len(f.LibraryIDs) == 0 && f.LibraryID == 0 {
		return nil, 0, nil
	}
	if f.Limit <= 0 || f.Limit > 200 {
		f.Limit = 48
	}

	var conds []string
	var args []any

	if f.LibraryID > 0 {
		conds = append(conds, "m.library_id = ?")
		args = append(args, f.LibraryID)
	} else {
		ph := make([]string, len(f.LibraryIDs))
		for i, id := range f.LibraryIDs {
			ph[i] = "?"
			args = append(args, id)
		}
		conds = append(conds, fmt.Sprintf("m.library_id IN (%s)", strings.Join(ph, ",")))
	}

	if len(f.ItemTypes) > 0 {
		ph := make([]string, len(f.ItemTypes))
		for i, t := range f.ItemTypes {
			ph[i] = "?"
			args = append(args, string(t))
		}
		conds = append(conds, fmt.Sprintf("m.item_type IN (%s)", strings.Join(ph, ",")))
	} else if f.FavoriteOnly {
		conds = append(conds, "m.item_type IN ('movie', 'series', 'episode')")
	} else {
		conds = append(conds, "m.item_type IN ('movie', 'series')")
	}

	if f.MatchStatus != "" {
		conds = append(conds, "m.match_status = ?")
		args = append(args, f.MatchStatus)
	}
	if f.Year > 0 {
		conds = append(conds, "m.year = ?")
		args = append(args, f.Year)
	}
	if f.GenreID > 0 {
		conds = append(conds, "EXISTS (SELECT 1 FROM media_genres mg WHERE mg.media_item_id = m.id AND mg.genre_id = ?)")
		args = append(args, f.GenreID)
	}
	if f.UserID > 0 && f.FavoriteOnly {
		conds = append(conds, "EXISTS (SELECT 1 FROM user_media_data uf WHERE uf.user_id = ? AND uf.media_item_id = m.id AND uf.is_favorite = 1)")
		args = append(args, f.UserID)
	}
	if f.UserID > 0 && f.WatchStatus != "" {
		// Series watched state is derived from its regular episodes (or direct mark),
		// while movies/episodes use direct user_media_data.
		seriesAllWatchedExpr := `(
			m.item_type = 'series'
			AND EXISTS (
				SELECT 1 FROM media_items s
				JOIN media_items ep ON ep.parent_id = s.id AND ep.item_type = 'episode' AND ep.season_number > 0
				WHERE s.item_type = 'season' AND s.parent_id = m.id
			)
			AND NOT EXISTS (
				SELECT 1 FROM media_items s
				JOIN media_items ep ON ep.parent_id = s.id AND ep.item_type = 'episode' AND ep.season_number > 0
				LEFT JOIN user_media_data eu ON eu.media_item_id = ep.id AND eu.user_id = ?
				WHERE s.item_type = 'season' AND s.parent_id = m.id AND COALESCE(eu.is_watched, 0) = 0
			)
		)`
		directWatchedExpr := `EXISTS (SELECT 1 FROM user_media_data u WHERE u.user_id = ? AND u.media_item_id = m.id AND u.is_watched = 1)`
		watchedCond := `(` + directWatchedExpr + ` OR ` + seriesAllWatchedExpr + `)`
		hasWatchProgressExpr := `(
			EXISTS (SELECT 1 FROM user_media_data u WHERE u.user_id = ? AND u.media_item_id = m.id AND u.is_watched = 0 AND u.position_sec > 0)
			OR (
				m.item_type = 'series'
				AND EXISTS (
					SELECT 1 FROM media_items s
					JOIN media_items ep ON ep.parent_id = s.id AND ep.item_type = 'episode' AND ep.season_number > 0
					JOIN user_media_data eu ON eu.media_item_id = ep.id AND eu.user_id = ?
					WHERE s.item_type = 'season' AND s.parent_id = m.id AND (eu.is_watched = 1 OR eu.position_sec > 0)
				)
			)
		)`

		switch f.WatchStatus {
		case "watched":
			conds = append(conds, watchedCond)
			args = append(args, f.UserID, f.UserID)
		case "unwatched":
			// Exclude both fully watched items and items that already have playback progress or watched episodes.
			conds = append(conds, `(NOT `+watchedCond+` AND NOT `+hasWatchProgressExpr+`)`)
			args = append(args, f.UserID, f.UserID, f.UserID, f.UserID)
		case "in_progress":
			inProgressCond := `(NOT ` + watchedCond + ` AND ` + hasWatchProgressExpr + `)`
			conds = append(conds, inProgressCond)
			args = append(args, f.UserID, f.UserID, f.UserID, f.UserID)
		}
	}

	joinFTS := ""
	if strings.TrimSpace(f.Query) != "" {
		ftsQuery := sanitizeFTSQuery(f.Query)
		if ftsQuery != "" {
			joinFTS = " JOIN media_items_fts ON media_items_fts.rowid = m.id "
			conds = append(conds, "media_items_fts MATCH ?")
			args = append(args, ftsQuery)
		} else {
			conds = append(conds, "(m.title LIKE ? OR m.original_title LIKE ?)")
			like := "%" + strings.TrimSpace(f.Query) + "%"
			args = append(args, like, like)
		}
	}

	where := strings.Join(conds, " AND ")
	var total int
	countSQL := fmt.Sprintf(`SELECT COUNT(*) FROM media_items m %s WHERE %s`, joinFTS, where)
	if err := s.db.QueryRowContext(ctx, countSQL, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	orderBy := "m.created_at DESC, m.id DESC"
	switch f.SortBy {
	case "rating":
		orderBy = "m.rating DESC, m.id DESC"
	case "year":
		orderBy = "m.year DESC, m.release_date DESC"
	case "title":
		orderBy = "m.sort_title ASC, m.id ASC"
	}

	querySQL := fmt.Sprintf(`
		SELECT m.id, m.library_id, m.item_type, m.parent_id, m.season_number, m.episode_number,
		       m.title, m.original_title, m.sort_title, m.overview, m.tagline, m.release_date,
		       m.year, m.runtime_sec, m.rating, m.tmdb_id, m.imdb_id, m.poster_path, m.backdrop_path,
		       m.locked_fields_json, m.match_status, m.created_at, m.updated_at
		FROM media_items m %s
		WHERE %s
		ORDER BY %s
		LIMIT ? OFFSET ?
	`, joinFTS, where, orderBy)
	args = append(args, f.Limit, f.Offset)

	rows, err := s.db.QueryContext(ctx, querySQL, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	items, err := scanMediaItems(rows)
	return items, total, err
}

func (s *Store) GetMediaSource(ctx context.Context, id int64) (*model.MediaSource, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, media_item_id, mount_id, rel_path, source_type, source_role, edition,
		       file_size, fingerprint, mtime_unix, container, duration_sec, bitrate,
		       width, height, video_codec, hdr_type, bdmv_files_json, probed_at, is_missing,
		       created_at, updated_at
		FROM media_sources WHERE id = ?
	`, id)
	return scanMediaSourceRow(row)
}

func (s *Store) FindSourceByMountPath(ctx context.Context, mountID int64, relPath string) (*model.MediaSource, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, media_item_id, mount_id, rel_path, source_type, source_role, edition,
		       file_size, fingerprint, mtime_unix, container, duration_sec, bitrate,
		       width, height, video_codec, hdr_type, bdmv_files_json, probed_at, is_missing,
		       created_at, updated_at
		FROM media_sources WHERE mount_id = ? AND rel_path = ?
	`, mountID, relPath)
	return scanMediaSourceRow(row)
}

func (s *Store) FindRelocatableSourceByFingerprint(ctx context.Context, mountID int64, fp string) (*model.MediaSource, error) {
	if fp == "" {
		return nil, ErrNotFound
	}
	row := s.db.QueryRowContext(ctx, `
		SELECT id, media_item_id, mount_id, rel_path, source_type, source_role, edition,
		       file_size, fingerprint, mtime_unix, container, duration_sec, bitrate,
		       width, height, video_codec, hdr_type, bdmv_files_json, probed_at, is_missing,
		       created_at, updated_at
		FROM media_sources
		WHERE mount_id = ? AND fingerprint = ? AND is_missing = 1
		LIMIT 1
	`, mountID, fp)
	return scanMediaSourceRow(row)
}

// FindSameDirMainSource locates an existing main source inside dirRel to attach extras/trailers/multi-versions.
func (s *Store) FindSameDirMainItemID(ctx context.Context, libraryID, mountID int64, dirRel string) (int64, error) {
	prefix := dirRel + "/%"
	if dirRel == "" {
		prefix = "%"
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT ms.media_item_id, ms.rel_path
		FROM media_sources ms
		JOIN media_items mi ON mi.id = ms.media_item_id
		WHERE mi.library_id = ? AND mi.item_type = 'movie' AND ms.mount_id = ? AND ms.rel_path LIKE ? AND ms.source_role = 'main'
	`, libraryID, mountID, prefix)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var itemID int64
		var relPath string
		if err := rows.Scan(&itemID, &relPath); err != nil {
			return 0, err
		}
		parent := ""
		if idx := strings.LastIndex(relPath, "/"); idx >= 0 {
			parent = relPath[:idx]
		}
		if parent == dirRel {
			return itemID, nil
		}
	}
	return 0, ErrNotFound
}

func (s *Store) UpsertMediaSource(ctx context.Context, src *model.MediaSource) (*model.MediaSource, error) {
	bdmvJSON, _ := json.Marshal(src.BDMVFiles)
	missing := 0
	if src.IsMissing {
		missing = 1
	}
	if src.ID > 0 {
		_, err := s.db.ExecContext(ctx, `
			UPDATE media_sources SET
				media_item_id = ?, mount_id = ?, rel_path = ?, source_type = ?, source_role = ?,
				edition = ?, file_size = ?, fingerprint = ?, mtime_unix = ?, container = ?,
				duration_sec = ?, bitrate = ?, width = ?, height = ?, video_codec = ?,
				hdr_type = ?, bdmv_files_json = ?, probed_at = ?, is_missing = ?, updated_at = CURRENT_TIMESTAMP
			WHERE id = ?
		`, src.MediaItemID, src.MountID, src.RelPath, string(src.SourceType), string(src.SourceRole),
			src.Edition, src.FileSize, src.Fingerprint, src.MtimeUnix, src.Container,
			src.DurationSec, src.Bitrate, src.Width, src.Height, src.VideoCodec,
			src.HDRType, string(bdmvJSON), src.ProbedAt, missing, src.ID)
		if err != nil {
			return nil, err
		}
		return s.GetMediaSource(ctx, src.ID)
	}

	res, err := s.db.ExecContext(ctx, `
		INSERT INTO media_sources(
			media_item_id, mount_id, rel_path, source_type, source_role,
			edition, file_size, fingerprint, mtime_unix, container,
			duration_sec, bitrate, width, height, video_codec, hdr_type, bdmv_files_json, probed_at, is_missing
		) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(mount_id, rel_path) DO UPDATE SET
			media_item_id = excluded.media_item_id,
			source_type = excluded.source_type,
			source_role = excluded.source_role,
			edition = excluded.edition,
			file_size = excluded.file_size,
			fingerprint = excluded.fingerprint,
			mtime_unix = excluded.mtime_unix,
			container = excluded.container,
			duration_sec = excluded.duration_sec,
			bitrate = excluded.bitrate,
			width = excluded.width,
			height = excluded.height,
			video_codec = excluded.video_codec,
			hdr_type = excluded.hdr_type,
			bdmv_files_json = excluded.bdmv_files_json,
			probed_at = excluded.probed_at,
			is_missing = excluded.is_missing,
			updated_at = CURRENT_TIMESTAMP
	`, src.MediaItemID, src.MountID, src.RelPath, string(src.SourceType), string(src.SourceRole),
		src.Edition, src.FileSize, src.Fingerprint, src.MtimeUnix, src.Container,
		src.DurationSec, src.Bitrate, src.Width, src.Height, src.VideoCodec, src.HDRType, string(bdmvJSON), src.ProbedAt, missing)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil || id == 0 {
		return s.FindSourceByMountPath(ctx, src.MountID, src.RelPath)
	}
	return s.GetMediaSource(ctx, id)
}

func (s *Store) MarkLibrarySourcesMissing(ctx context.Context, libraryID int64, activePaths map[string]bool) error {
	rows, err := s.db.QueryContext(ctx, `
		SELECT ms.id, ms.rel_path, ms.is_missing
		FROM media_sources ms
		JOIN media_items mi ON mi.id = ms.media_item_id
		WHERE mi.library_id = ?
	`, libraryID)
	if err != nil {
		return err
	}
	defer rows.Close()

	var toMarkMissing, toRestore []int64
	for rows.Next() {
		var id int64
		var relPath string
		var missing int
		if err := rows.Scan(&id, &relPath, &missing); err != nil {
			return err
		}
		if activePaths[relPath] {
			if missing == 1 {
				toRestore = append(toRestore, id)
			}
		} else if missing == 0 {
			toMarkMissing = append(toMarkMissing, id)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}

	for _, id := range toMarkMissing {
		if _, err := s.db.ExecContext(ctx, `UPDATE media_sources SET is_missing = 1, updated_at = CURRENT_TIMESTAMP WHERE id = ?`, id); err != nil {
			return err
		}
	}
	for _, id := range toRestore {
		if _, err := s.db.ExecContext(ctx, `UPDATE media_sources SET is_missing = 0, updated_at = CURRENT_TIMESTAMP WHERE id = ?`, id); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) ReplaceSourceStreams(ctx context.Context, sourceID int64, streams []model.MediaStream) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, `DELETE FROM media_streams WHERE source_id = ?`, sourceID); err != nil {
		return err
	}
	for _, st := range streams {
		defInt, extInt := 0, 0
		if st.IsDefault {
			defInt = 1
		}
		if st.IsExternal {
			extInt = 1
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO media_streams(source_id, stream_index, stream_type, codec, language, title, channels, is_default, is_external, rel_path)
			VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, sourceID, st.StreamIndex, string(st.StreamType), st.Codec, st.Language, st.Title, st.Channels, defInt, extInt, st.RelPath); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) GetMediaStream(ctx context.Context, streamID int64) (*model.MediaStream, error) {
	var st model.MediaStream
	var stype string
	var def, ext int
	err := s.db.QueryRowContext(ctx, `
		SELECT id, source_id, stream_index, stream_type, codec, language, title, channels, is_default, is_external, rel_path
		FROM media_streams WHERE id = ?
	`, streamID).Scan(&st.ID, &st.SourceID, &st.StreamIndex, &stype, &st.Codec, &st.Language, &st.Title, &st.Channels, &def, &ext, &st.RelPath)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	st.StreamType = model.StreamType(stype)
	st.IsDefault = def == 1
	st.IsExternal = ext == 1
	return &st, nil
}

func (s *Store) ReassignSources(ctx context.Context, fromItemID, toItemID int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, `UPDATE media_sources SET media_item_id = ?, updated_at = CURRENT_TIMESTAMP WHERE media_item_id = ?`, toItemID, fromItemID); err != nil {
		return err
	}
	if fromItemID != toItemID {
		var remaining int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM media_sources WHERE media_item_id = ?`, fromItemID).Scan(&remaining); err == nil && remaining == 0 {
			_, _ = tx.ExecContext(ctx, `DELETE FROM media_items WHERE id = ?`, fromItemID)
		}
	}
	return tx.Commit()
}

func scanMediaItemRow(row *sql.Row) (*model.MediaItem, error) {
	var item model.MediaItem
	var itype, lockedJSON, mstatus string
	var parentID, tmdbID sql.NullInt64
	err := row.Scan(
		&item.ID, &item.LibraryID, &itype, &parentID, &item.SeasonNumber, &item.EpisodeNumber,
		&item.Title, &item.OriginalTitle, &item.SortTitle, &item.Overview, &item.Tagline, &item.ReleaseDate,
		&item.Year, &item.RuntimeSec, &item.Rating, &tmdbID, &item.IMDBID, &item.PosterPath, &item.BackdropPath,
		&lockedJSON, &mstatus, &item.CreatedAt, &item.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	item.ItemType = model.ItemType(itype)
	item.MatchStatus = model.MatchStatus(mstatus)
	if parentID.Valid {
		v := parentID.Int64
		item.ParentID = &v
	}
	if tmdbID.Valid {
		v := tmdbID.Int64
		item.TMDBID = &v
	}
	_ = json.Unmarshal([]byte(lockedJSON), &item.LockedFields)
	return &item, nil
}

func scanMediaItems(rows *sql.Rows) ([]model.MediaItem, error) {
	var out []model.MediaItem
	for rows.Next() {
		var item model.MediaItem
		var itype, lockedJSON, mstatus string
		var parentID, tmdbID sql.NullInt64
		if err := rows.Scan(
			&item.ID, &item.LibraryID, &itype, &parentID, &item.SeasonNumber, &item.EpisodeNumber,
			&item.Title, &item.OriginalTitle, &item.SortTitle, &item.Overview, &item.Tagline, &item.ReleaseDate,
			&item.Year, &item.RuntimeSec, &item.Rating, &tmdbID, &item.IMDBID, &item.PosterPath, &item.BackdropPath,
			&lockedJSON, &mstatus, &item.CreatedAt, &item.UpdatedAt,
		); err != nil {
			return nil, err
		}
		item.ItemType = model.ItemType(itype)
		item.MatchStatus = model.MatchStatus(mstatus)
		if parentID.Valid {
			v := parentID.Int64
			item.ParentID = &v
		}
		if tmdbID.Valid {
			v := tmdbID.Int64
			item.TMDBID = &v
		}
		_ = json.Unmarshal([]byte(lockedJSON), &item.LockedFields)
		out = append(out, item)
	}
	return out, rows.Err()
}

func scanMediaSourceRow(row *sql.Row) (*model.MediaSource, error) {
	var src model.MediaSource
	var stype, srole, bdmvJSON string
	var probedAt sql.NullTime
	var missing int
	err := row.Scan(
		&src.ID, &src.MediaItemID, &src.MountID, &src.RelPath, &stype, &srole, &src.Edition,
		&src.FileSize, &src.Fingerprint, &src.MtimeUnix, &src.Container, &src.DurationSec, &src.Bitrate,
		&src.Width, &src.Height, &src.VideoCodec, &src.HDRType, &bdmvJSON, &probedAt, &missing,
		&src.CreatedAt, &src.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	src.SourceType = model.SourceType(stype)
	src.SourceRole = model.SourceRole(srole)
	src.IsMissing = missing == 1
	_ = json.Unmarshal([]byte(bdmvJSON), &src.BDMVFiles)
	if probedAt.Valid {
		t := probedAt.Time
		src.ProbedAt = &t
	}
	return &src, nil
}

func sanitizeFTSQuery(raw string) string {
	fields := strings.Fields(strings.TrimSpace(raw))
	if len(fields) == 0 {
		return ""
	}
	var parts []string
	for _, f := range fields {
		cleaned := strings.Map(func(r rune) rune {
			if r == '"' || r == '*' || r == '(' || r == ')' || r == ':' {
				return -1
			}
			return r
		}, f)
		if cleaned != "" {
			parts = append(parts, `"`+cleaned+`"*`)
		}
	}
	return strings.Join(parts, " ")
}

func buildInClause(formatSQL string, ids []int64) (string, []any) {
	ph := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		ph[i] = "?"
		args[i] = id
	}
	return fmt.Sprintf(formatSQL, strings.Join(ph, ",")), args
}

// MediaOverviewStats summarizes stored library and item counts.
type MediaOverviewStats struct {
	LibraryCount    int   `json:"library_count"`
	MountCount      int   `json:"mount_count"`
	MovieCount      int   `json:"movie_count"`
	SeriesCount     int   `json:"series_count"`
	EpisodeCount    int   `json:"episode_count"`
	UnmatchedCount  int   `json:"unmatched_count"`
	SourceCount     int   `json:"source_count"`
	TotalMediaBytes int64 `json:"total_media_bytes"`
}

func (s *Store) GetMediaOverviewStats(ctx context.Context) (MediaOverviewStats, error) {
	var out MediaOverviewStats
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM storage_mounts`).Scan(&out.MountCount)
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM libraries`).Scan(&out.LibraryCount)
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM media_items WHERE item_type = 'movie'`).Scan(&out.MovieCount)
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM media_items WHERE item_type = 'series'`).Scan(&out.SeriesCount)
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM media_items WHERE item_type = 'episode'`).Scan(&out.EpisodeCount)
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM media_items WHERE item_type IN ('movie', 'series') AND match_status = 'unmatched'`).Scan(&out.UnmatchedCount)
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(file_size), 0) FROM media_sources WHERE is_missing = 0`).Scan(&out.SourceCount, &out.TotalMediaBytes)
	return out, nil
}
