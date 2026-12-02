package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/qingzhou-dev/qingzhou-dock/internal/model"
)

// --- Persons, Credits, Genres, Collections ---

func (s *Store) UpsertPerson(ctx context.Context, p *model.Person) (*model.Person, error) {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO persons(tmdb_person_id, name, original_name, profile_path, biography, birthday, place_of_birth)
		VALUES(?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(tmdb_person_id) DO UPDATE SET
			name = COALESCE(NULLIF(excluded.name, ''), persons.name),
			original_name = COALESCE(NULLIF(excluded.original_name, ''), persons.original_name),
			profile_path = COALESCE(NULLIF(excluded.profile_path, ''), persons.profile_path),
			biography = COALESCE(NULLIF(excluded.biography, ''), persons.biography),
			birthday = COALESCE(NULLIF(excluded.birthday, ''), persons.birthday),
			place_of_birth = COALESCE(NULLIF(excluded.place_of_birth, ''), persons.place_of_birth),
			updated_at = CURRENT_TIMESTAMP
	`, p.TMDBPersonID, p.Name, p.OriginalName, p.ProfilePath, p.Biography, p.Birthday, p.PlaceOfBirth)
	if err != nil {
		return nil, err
	}
	var out model.Person
	err = s.db.QueryRowContext(ctx, `
		SELECT id, tmdb_person_id, name, original_name, profile_path, biography, birthday, place_of_birth, updated_at
		FROM persons WHERE tmdb_person_id = ?
	`, p.TMDBPersonID).Scan(&out.ID, &out.TMDBPersonID, &out.Name, &out.OriginalName, &out.ProfilePath, &out.Biography, &out.Birthday, &out.PlaceOfBirth, &out.UpdatedAt)
	return &out, err
}

// PersonSummary couples a Person with how many accessible media items they appear in.
type PersonSummary struct {
	model.Person
	MediaCount int `json:"media_count"`
}

func (s *Store) ListPersons(ctx context.Context, allowedLibIDs []int64, queryStr string, limit, offset int) ([]PersonSummary, int, error) {
	if len(allowedLibIDs) == 0 {
		return []PersonSummary{}, 0, nil
	}
	if limit <= 0 || limit > 200 {
		limit = 48
	}

	ph := make([]string, len(allowedLibIDs))
	args := make([]any, len(allowedLibIDs))
	for i, id := range allowedLibIDs {
		ph[i] = "?"
		args[i] = id
	}
	libCond := fmt.Sprintf("m.library_id IN (%s)", strings.Join(ph, ","))
	searchCond := ""
	if q := strings.TrimSpace(queryStr); q != "" {
		searchCond = " AND (p.name LIKE ? OR p.original_name LIKE ?)"
		like := "%" + q + "%"
		args = append(args, like, like)
	}

	countSQL := fmt.Sprintf(`
		SELECT COUNT(DISTINCT p.id)
		FROM persons p
		JOIN media_credits mc ON mc.person_id = p.id
		JOIN media_items m ON m.id = mc.media_item_id
		WHERE %s %s
	`, libCond, searchCond)
	var total int
	if err := s.db.QueryRowContext(ctx, countSQL, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	listSQL := fmt.Sprintf(`
		SELECT p.id, p.tmdb_person_id, p.name, p.original_name, p.profile_path,
		       p.biography, p.birthday, p.place_of_birth, p.updated_at,
		       COUNT(DISTINCT mc.media_item_id) AS media_count
		FROM persons p
		JOIN media_credits mc ON mc.person_id = p.id
		JOIN media_items m ON m.id = mc.media_item_id
		WHERE %s %s
		GROUP BY p.id
		ORDER BY media_count DESC, p.id ASC
		LIMIT ? OFFSET ?
	`, libCond, searchCond)
	listArgs := append(append([]any{}, args...), limit, offset)
	rows, err := s.db.QueryContext(ctx, listSQL, listArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	out := make([]PersonSummary, 0)
	for rows.Next() {
		var ps PersonSummary
		if err := rows.Scan(
			&ps.ID, &ps.TMDBPersonID, &ps.Name, &ps.OriginalName, &ps.ProfilePath,
			&ps.Biography, &ps.Birthday, &ps.PlaceOfBirth, &ps.UpdatedAt, &ps.MediaCount,
		); err != nil {
			return nil, 0, err
		}
		out = append(out, ps)
	}
	return out, total, rows.Err()
}

func (s *Store) GetPersonDetail(ctx context.Context, personID int64, allowedLibIDs []int64) (*model.Person, []model.MediaItem, error) {
	var p model.Person
	err := s.db.QueryRowContext(ctx, `
		SELECT id, tmdb_person_id, name, original_name, profile_path, biography, birthday, place_of_birth, updated_at
		FROM persons WHERE id = ?
	`, personID).Scan(&p.ID, &p.TMDBPersonID, &p.Name, &p.OriginalName, &p.ProfilePath, &p.Biography, &p.Birthday, &p.PlaceOfBirth, &p.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	if len(allowedLibIDs) == 0 {
		return &p, nil, nil
	}

	query, args := buildInClause(`
		SELECT DISTINCT m.id, m.library_id, m.item_type, m.parent_id, m.season_number, m.episode_number,
		       m.title, m.original_title, m.sort_title, m.overview, m.tagline, m.release_date,
		       m.year, m.runtime_sec, m.rating, m.tmdb_id, m.imdb_id, m.poster_path, m.backdrop_path,
		       m.locked_fields_json, m.match_status, m.created_at, m.updated_at
		FROM media_items m
		JOIN media_credits mc ON mc.media_item_id = m.id
		WHERE mc.person_id = ? AND m.library_id IN (%s)
		ORDER BY m.year DESC, m.rating DESC
	`, allowedLibIDs)
	allArgs := append([]any{personID}, args...)
	rows, err := s.db.QueryContext(ctx, query, allArgs...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	items, err := scanMediaItems(rows)
	return &p, items, err
}

func (s *Store) ReplaceMediaCredits(ctx context.Context, mediaItemID int64, credits []model.MediaCredit) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, `DELETE FROM media_credits WHERE media_item_id = ?`, mediaItemID); err != nil {
		return err
	}
	for _, c := range credits {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO media_credits(media_item_id, person_id, credit_type, character_name, sort_order)
			VALUES(?, ?, ?, ?, ?)
		`, mediaItemID, c.PersonID, c.CreditType, c.CharacterName, c.SortOrder); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) SyncMediaGenres(ctx context.Context, mediaItemID int64, genres []model.Genre) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, `DELETE FROM media_genres WHERE media_item_id = ?`, mediaItemID); err != nil {
		return err
	}
	for _, g := range genres {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO genres(tmdb_genre_id, name) VALUES(?, ?)
			ON CONFLICT(name) DO UPDATE SET tmdb_genre_id = COALESCE(genres.tmdb_genre_id, excluded.tmdb_genre_id)
		`, g.TMDBGenreID, g.Name); err != nil {
			return err
		}
		var genreID int64
		if err := tx.QueryRowContext(ctx, `SELECT id FROM genres WHERE name = ?`, g.Name).Scan(&genreID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO media_genres(media_item_id, genre_id) VALUES(?, ?)`, mediaItemID, genreID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) ListGenres(ctx context.Context) ([]model.Genre, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, tmdb_genre_id, name FROM genres ORDER BY name ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Genre
	for rows.Next() {
		var g model.Genre
		var tid sql.NullInt64
		if err := rows.Scan(&g.ID, &tid, &g.Name); err != nil {
			return nil, err
		}
		if tid.Valid {
			v := tid.Int64
			g.TMDBGenreID = &v
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

func (s *Store) UpsertCollectionAndLink(ctx context.Context, col *model.Collection, mediaItemID int64, sortOrder int) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO collections(tmdb_collection_id, name, overview, poster_path, backdrop_path)
		VALUES(?, ?, ?, ?, ?)
		ON CONFLICT(tmdb_collection_id) DO UPDATE SET
			name = excluded.name,
			overview = COALESCE(NULLIF(excluded.overview, ''), collections.overview),
			poster_path = COALESCE(NULLIF(excluded.poster_path, ''), collections.poster_path),
			backdrop_path = COALESCE(NULLIF(excluded.backdrop_path, ''), collections.backdrop_path),
			updated_at = CURRENT_TIMESTAMP
	`, col.TMDBCollectionID, col.Name, col.Overview, col.PosterPath, col.BackdropPath); err != nil {
		return err
	}
	var colID int64
	if err := tx.QueryRowContext(ctx, `SELECT id FROM collections WHERE tmdb_collection_id = ?`, col.TMDBCollectionID).Scan(&colID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO collection_items(collection_id, media_item_id, sort_order)
		VALUES(?, ?, ?)
		ON CONFLICT(collection_id, media_item_id) DO UPDATE SET sort_order = excluded.sort_order
	`, colID, mediaItemID, sortOrder); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ListCollections(ctx context.Context, allowedLibIDs []int64) ([]model.Collection, error) {
	if len(allowedLibIDs) == 0 {
		return nil, nil
	}
	query, args := buildInClause(`
		SELECT DISTINCT c.id, c.tmdb_collection_id, c.name, c.overview, c.poster_path, c.backdrop_path, c.updated_at
		FROM collections c
		JOIN collection_items ci ON ci.collection_id = c.id
		JOIN media_items m ON m.id = ci.media_item_id
		WHERE m.library_id IN (%s)
		ORDER BY c.name ASC
	`, allowedLibIDs)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Collection
	for rows.Next() {
		var c model.Collection
		if err := rows.Scan(&c.ID, &c.TMDBCollectionID, &c.Name, &c.Overview, &c.PosterPath, &c.BackdropPath, &c.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) GetCollectionDetail(ctx context.Context, colID int64, allowedLibIDs []int64) (*model.Collection, []model.MediaItem, error) {
	var c model.Collection
	err := s.db.QueryRowContext(ctx, `
		SELECT id, tmdb_collection_id, name, overview, poster_path, backdrop_path, updated_at
		FROM collections WHERE id = ?
	`, colID).Scan(&c.ID, &c.TMDBCollectionID, &c.Name, &c.Overview, &c.PosterPath, &c.BackdropPath, &c.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	if len(allowedLibIDs) == 0 {
		return &c, nil, nil
	}
	query, args := buildInClause(`
		SELECT m.id, m.library_id, m.item_type, m.parent_id, m.season_number, m.episode_number,
		       m.title, m.original_title, m.sort_title, m.overview, m.tagline, m.release_date,
		       m.year, m.runtime_sec, m.rating, m.tmdb_id, m.imdb_id, m.poster_path, m.backdrop_path,
		       m.locked_fields_json, m.match_status, m.created_at, m.updated_at
		FROM media_items m
		JOIN collection_items ci ON ci.media_item_id = m.id
		WHERE ci.collection_id = ? AND m.library_id IN (%s)
		ORDER BY m.release_date ASC, ci.sort_order ASC
	`, allowedLibIDs)
	allArgs := append([]any{colID}, args...)
	rows, err := s.db.QueryContext(ctx, query, allArgs...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	items, err := scanMediaItems(rows)
	return &c, items, err
}

// --- Detail Aggregation ---

func (s *Store) GetItemDetail(ctx context.Context, userID, itemID int64) (*ItemDetail, error) {
	item, err := s.GetMediaItem(ctx, itemID)
	if err != nil {
		return nil, err
	}
	detail := &ItemDetail{Item: *item}

	// Sources + Streams
	srcRows, err := s.db.QueryContext(ctx, `
		SELECT id, media_item_id, mount_id, rel_path, source_type, source_role, edition,
		       file_size, fingerprint, mtime_unix, container, duration_sec, bitrate,
		       width, height, video_codec, hdr_type, bdmv_files_json, probed_at, is_missing,
		       created_at, updated_at
		FROM media_sources WHERE media_item_id = ? ORDER BY source_role ASC, id ASC
	`, itemID)
	if err != nil {
		return nil, err
	}
	var sourceIDs []int64
	for srcRows.Next() {
		src, err := scanMediaSourceFromRows(srcRows)
		if err != nil {
			srcRows.Close()
			return nil, err
		}
		detail.Sources = append(detail.Sources, SourceWithStreams{MediaSource: *src})
		sourceIDs = append(sourceIDs, src.ID)
	}
	srcRows.Close()

	if len(sourceIDs) > 0 {
		q, args := buildInClause(`
			SELECT id, source_id, stream_index, stream_type, codec, language, title, channels, is_default, is_external, rel_path
			FROM media_streams WHERE source_id IN (%s) ORDER BY is_external ASC, stream_index ASC, id ASC
		`, sourceIDs)
		stRows, err := s.db.QueryContext(ctx, q, args...)
		if err != nil {
			return nil, err
		}
		bySrc := make(map[int64][]model.MediaStream)
		for stRows.Next() {
			var st model.MediaStream
			var stype string
			var def, ext int
			if err := stRows.Scan(&st.ID, &st.SourceID, &st.StreamIndex, &stype, &st.Codec, &st.Language, &st.Title, &st.Channels, &def, &ext, &st.RelPath); err != nil {
				stRows.Close()
				return nil, err
			}
			st.StreamType = model.StreamType(stype)
			st.IsDefault = def == 1
			st.IsExternal = ext == 1
			bySrc[st.SourceID] = append(bySrc[st.SourceID], st)
		}
		stRows.Close()
		for i := range detail.Sources {
			detail.Sources[i].Streams = bySrc[detail.Sources[i].ID]
		}
	}

	// Children (seasons for series, episodes for season)
	if item.ItemType == model.ItemSeries || item.ItemType == model.ItemSeason {
		cRows, err := s.db.QueryContext(ctx, `
			SELECT id, library_id, item_type, parent_id, season_number, episode_number,
			       title, original_title, sort_title, overview, tagline, release_date,
			       year, runtime_sec, rating, tmdb_id, imdb_id, poster_path, backdrop_path,
			       locked_fields_json, match_status, created_at, updated_at
			FROM media_items WHERE parent_id = ? ORDER BY season_number ASC, episode_number ASC
		`, itemID)
		if err != nil {
			return nil, err
		}
		detail.Children, err = scanMediaItems(cRows)
		cRows.Close()
		if err != nil {
			return nil, err
		}
	}

	// Genres
	gRows, err := s.db.QueryContext(ctx, `
		SELECT g.id, g.tmdb_genre_id, g.name FROM genres g
		JOIN media_genres mg ON mg.genre_id = g.id
		WHERE mg.media_item_id = ? ORDER BY g.name ASC
	`, itemID)
	if err == nil {
		for gRows.Next() {
			var g model.Genre
			var tid sql.NullInt64
			if err := gRows.Scan(&g.ID, &tid, &g.Name); err == nil {
				if tid.Valid {
					v := tid.Int64
					g.TMDBGenreID = &v
				}
				detail.Genres = append(detail.Genres, g)
			}
		}
		gRows.Close()
	}

	// Credits
	crRows, err := s.db.QueryContext(ctx, `
		SELECT mc.id, mc.media_item_id, mc.person_id, mc.credit_type, mc.character_name, mc.sort_order,
		       p.id, p.tmdb_person_id, p.name, p.original_name, p.profile_path, p.biography, p.birthday, p.place_of_birth, p.updated_at
		FROM media_credits mc
		JOIN persons p ON p.id = mc.person_id
		WHERE mc.media_item_id = ?
		ORDER BY CASE mc.credit_type WHEN 'director' THEN 0 WHEN 'writer' THEN 1 ELSE 2 END, mc.sort_order ASC
	`, itemID)
	if err == nil {
		for crRows.Next() {
			var cr model.MediaCredit
			var p model.Person
			if err := crRows.Scan(
				&cr.ID, &cr.MediaItemID, &cr.PersonID, &cr.CreditType, &cr.CharacterName, &cr.SortOrder,
				&p.ID, &p.TMDBPersonID, &p.Name, &p.OriginalName, &p.ProfilePath, &p.Biography, &p.Birthday, &p.PlaceOfBirth, &p.UpdatedAt,
			); err == nil {
				cr.Person = &p
				detail.Credits = append(detail.Credits, cr)
			}
		}
		crRows.Close()
	}

	// Collection
	var col model.Collection
	err = s.db.QueryRowContext(ctx, `
		SELECT c.id, c.tmdb_collection_id, c.name, c.overview, c.poster_path, c.backdrop_path, c.updated_at
		FROM collections c
		JOIN collection_items ci ON ci.collection_id = c.id
		WHERE ci.media_item_id = ? LIMIT 1
	`, itemID).Scan(&col.ID, &col.TMDBCollectionID, &col.Name, &col.Overview, &col.PosterPath, &col.BackdropPath, &col.UpdatedAt)
	if err == nil {
		detail.Collection = &col
	}

	// UserData
	if userID > 0 {
		single := []model.MediaItem{detail.Item}
		if err := s.AttachUserDataToItems(ctx, userID, single); err == nil && single[0].UserData != nil {
			detail.UserData = single[0].UserData
		}
		if len(detail.Children) > 0 {
			_ = s.AttachUserDataToItems(ctx, userID, detail.Children)
		}
	}

	return detail, nil
}

// --- User Playback Progress, Favorites & Home Aggregations ---

func (s *Store) AttachUserDataToItems(ctx context.Context, userID int64, items []model.MediaItem) error {
	if userID <= 0 || len(items) == 0 {
		return nil
	}

	itemIDs := make([]int64, 0, len(items))
	var seriesIDs, seasonIDs []int64
	for _, it := range items {
		itemIDs = append(itemIDs, it.ID)
		if it.ItemType == model.ItemSeries {
			seriesIDs = append(seriesIDs, it.ID)
		} else if it.ItemType == model.ItemSeason {
			seasonIDs = append(seasonIDs, it.ID)
		}
	}

	udMap := make(map[int64]*model.UserMediaData, len(items))
	q, args := buildInClause(`
		SELECT user_id, media_item_id, position_sec, duration_sec, is_watched, watch_count, is_favorite, last_played_at, updated_at
		FROM user_media_data
		WHERE user_id = ? AND media_item_id IN (%s)
	`, itemIDs)
	allArgs := append([]any{userID}, args...)
	rows, err := s.db.QueryContext(ctx, q, allArgs...)
	if err != nil {
		return err
	}
	for rows.Next() {
		var ud model.UserMediaData
		var watched, fav int
		var lastPlayed sql.NullTime
		if err := rows.Scan(
			&ud.UserID, &ud.MediaItemID, &ud.PositionSec, &ud.DurationSec,
			&watched, &ud.WatchCount, &fav, &lastPlayed, &ud.UpdatedAt,
		); err != nil {
			rows.Close()
			return err
		}
		ud.IsWatched = watched == 1
		ud.IsFavorite = fav == 1
		if lastPlayed.Valid {
			t := lastPlayed.Time
			ud.LastPlayedAt = &t
		}
		copyUD := ud
		udMap[ud.MediaItemID] = &copyUD
	}
	rows.Close()

	type epCount struct {
		watched int
		total   int
	}
	epCounts := make(map[int64]epCount)

	if len(seriesIDs) > 0 {
		sq, sargs := buildInClause(`
			SELECT season.parent_id AS series_id,
			       COUNT(ep.id) AS total_ep,
			       SUM(CASE WHEN COALESCE(u.is_watched, 0) = 1 THEN 1 ELSE 0 END) AS watched_ep
			FROM media_items season
			JOIN media_items ep ON ep.parent_id = season.id AND ep.item_type = 'episode' AND ep.season_number > 0
			LEFT JOIN user_media_data u ON u.media_item_id = ep.id AND u.user_id = ?
			WHERE season.item_type = 'season' AND season.parent_id IN (%s)
			GROUP BY season.parent_id
		`, seriesIDs)
		sAllArgs := append([]any{userID}, sargs...)
		if sRows, err := s.db.QueryContext(ctx, sq, sAllArgs...); err == nil {
			for sRows.Next() {
				var sid int64
				var c epCount
				if err := sRows.Scan(&sid, &c.total, &c.watched); err == nil {
					epCounts[sid] = c
				}
			}
			sRows.Close()
		}
	}

	if len(seasonIDs) > 0 {
		kq, kargs := buildInClause(`
			SELECT ep.parent_id AS season_id,
			       COUNT(ep.id) AS total_ep,
			       SUM(CASE WHEN COALESCE(u.is_watched, 0) = 1 THEN 1 ELSE 0 END) AS watched_ep
			FROM media_items ep
			LEFT JOIN user_media_data u ON u.media_item_id = ep.id AND u.user_id = ?
			WHERE ep.item_type = 'episode' AND ep.parent_id IN (%s)
			GROUP BY ep.parent_id
		`, seasonIDs)
		kAllArgs := append([]any{userID}, kargs...)
		if kRows, err := s.db.QueryContext(ctx, kq, kAllArgs...); err == nil {
			for kRows.Next() {
				var kid int64
				var c epCount
				if err := kRows.Scan(&kid, &c.total, &c.watched); err == nil {
					epCounts[kid] = c
				}
			}
			kRows.Close()
		}
	}

	for i := range items {
		ud := udMap[items[i].ID]
		if c, ok := epCounts[items[i].ID]; ok && c.total > 0 {
			if ud == nil {
				ud = &model.UserMediaData{
					UserID:      userID,
					MediaItemID: items[i].ID,
				}
			}
			ud.WatchedEpisodes = c.watched
			ud.TotalEpisodes = c.total
			if c.watched >= c.total {
				ud.IsWatched = true
			}
		}
		if ud != nil {
			items[i].UserData = ud
		}
	}
	return nil
}

func (s *Store) GetUserMediaData(ctx context.Context, userID, mediaItemID int64) (*model.UserMediaData, error) {
	var ud model.UserMediaData
	var watched, fav int
	var lastPlayed sql.NullTime
	err := s.db.QueryRowContext(ctx, `
		SELECT user_id, media_item_id, position_sec, duration_sec, is_watched, watch_count, is_favorite, last_played_at, updated_at
		FROM user_media_data WHERE user_id = ? AND media_item_id = ?
	`, userID, mediaItemID).Scan(&ud.UserID, &ud.MediaItemID, &ud.PositionSec, &ud.DurationSec, &watched, &ud.WatchCount, &fav, &lastPlayed, &ud.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	ud.IsWatched = watched == 1
	ud.IsFavorite = fav == 1
	if lastPlayed.Valid {
		t := lastPlayed.Time
		ud.LastPlayedAt = &t
	}
	return &ud, nil
}

func (s *Store) UpsertPlaybackProgress(ctx context.Context, userID, mediaItemID int64, positionSec, durationSec int, watchedThreshold float64) (*model.UserMediaData, error) {
	if watchedThreshold <= 0 || watchedThreshold > 1 {
		watchedThreshold = 0.90
	}
	isWatched := 0
	if durationSec > 0 && float64(positionSec)/float64(durationSec) >= watchedThreshold {
		isWatched = 1
		positionSec = 0
	}

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO user_media_data(user_id, media_item_id, position_sec, duration_sec, is_watched, watch_count, last_played_at, updated_at)
		VALUES(?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)
		ON CONFLICT(user_id, media_item_id) DO UPDATE SET
			position_sec = excluded.position_sec,
			duration_sec = CASE WHEN excluded.duration_sec > 0 THEN excluded.duration_sec ELSE user_media_data.duration_sec END,
			is_watched = CASE WHEN excluded.is_watched = 1 THEN 1 ELSE user_media_data.is_watched END,
			watch_count = CASE WHEN excluded.is_watched = 1 AND user_media_data.is_watched = 0 THEN user_media_data.watch_count + 1 ELSE user_media_data.watch_count END,
			last_played_at = CURRENT_TIMESTAMP,
			updated_at = CURRENT_TIMESTAMP
	`, userID, mediaItemID, positionSec, durationSec, isWatched, isWatched)
	if err != nil {
		return nil, err
	}
	return s.GetUserMediaData(ctx, userID, mediaItemID)
}

func (s *Store) SetWatched(ctx context.Context, userID, mediaItemID int64, watched bool) error {
	w := 0
	if watched {
		w = 1
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	upsertSQL := `
		INSERT INTO user_media_data(user_id, media_item_id, position_sec, is_watched, watch_count, last_played_at, updated_at)
		VALUES(?, ?, 0, ?, ?, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)
		ON CONFLICT(user_id, media_item_id) DO UPDATE SET
			position_sec = 0,
			is_watched = excluded.is_watched,
			watch_count = CASE WHEN excluded.is_watched = 1 AND user_media_data.is_watched = 0 THEN user_media_data.watch_count + 1 ELSE user_media_data.watch_count END,
			updated_at = CURRENT_TIMESTAMP
	`
	if _, err := tx.ExecContext(ctx, upsertSQL, userID, mediaItemID, w, w); err != nil {
		return err
	}

	var itemType string
	if err := tx.QueryRowContext(ctx, `SELECT item_type FROM media_items WHERE id = ?`, mediaItemID).Scan(&itemType); err == nil {
		var childRows *sql.Rows
		if itemType == string(model.ItemSeries) {
			childRows, err = tx.QueryContext(ctx, `
				SELECT ep.id FROM media_items ep
				JOIN media_items season ON season.id = ep.parent_id
				WHERE season.parent_id = ? AND ep.item_type = 'episode'
			`, mediaItemID)
		} else if itemType == string(model.ItemSeason) {
			childRows, err = tx.QueryContext(ctx, `
				SELECT id FROM media_items WHERE parent_id = ? AND item_type = 'episode'
			`, mediaItemID)
		}
		if err == nil && childRows != nil {
			var childIDs []int64
			for childRows.Next() {
				var cid int64
				if err := childRows.Scan(&cid); err == nil {
					childIDs = append(childIDs, cid)
				}
			}
			childRows.Close()
			for _, cid := range childIDs {
				if _, err := tx.ExecContext(ctx, upsertSQL, userID, cid, w, w); err != nil {
					return err
				}
			}
		}
	}

	return tx.Commit()
}

func (s *Store) SetFavorite(ctx context.Context, userID, mediaItemID int64, fav bool) error {
	f := 0
	if fav {
		f = 1
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO user_media_data(user_id, media_item_id, is_favorite, updated_at)
		VALUES(?, ?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(user_id, media_item_id) DO UPDATE SET
			is_favorite = excluded.is_favorite,
			updated_at = CURRENT_TIMESTAMP
	`, userID, mediaItemID, f)
	return err
}

type HomeItem struct {
	Item     model.MediaItem     `json:"item"`
	Series   *model.MediaItem    `json:"series,omitempty"`
	UserData model.UserMediaData `json:"user_data"`
}

func (s *Store) ListContinueWatching(ctx context.Context, userID int64, allowedLibIDs []int64, limit int) ([]HomeItem, error) {
	if len(allowedLibIDs) == 0 {
		return nil, nil
	}
	if limit <= 0 {
		limit = 20
	}
	query, args := buildInClause(`
		SELECT m.id, m.library_id, m.item_type, m.parent_id, m.season_number, m.episode_number,
		       m.title, m.original_title, m.sort_title, m.overview, m.tagline, m.release_date,
		       m.year, m.runtime_sec, m.rating, m.tmdb_id, m.imdb_id, m.poster_path, m.backdrop_path,
		       m.locked_fields_json, m.match_status, m.created_at, m.updated_at,
		       u.user_id, u.media_item_id, u.position_sec, u.duration_sec, u.is_watched, u.watch_count, u.is_favorite, u.last_played_at, u.updated_at
		FROM user_media_data u
		JOIN media_items m ON m.id = u.media_item_id
		WHERE u.user_id = ? AND u.position_sec > 0 AND u.is_watched = 0
		  AND m.item_type IN ('movie', 'episode')
		  AND m.library_id IN (%s)
		ORDER BY u.last_played_at DESC
		LIMIT ?
	`, allowedLibIDs)
	allArgs := append([]any{userID}, args...)
	allArgs = append(allArgs, limit)
	rows, err := s.db.QueryContext(ctx, query, allArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []HomeItem
	for rows.Next() {
		hi, err := scanHomeItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, hi)
	}
	return out, rows.Err()
}

// ListNextUp computes the next unwatched regular episode (season_number > 0) for series the user has watched.
func (s *Store) ListNextUp(ctx context.Context, userID int64, allowedLibIDs []int64, limit int) ([]HomeItem, error) {
	if len(allowedLibIDs) == 0 {
		return nil, nil
	}
	if limit <= 0 {
		limit = 20
	}

	// Find series with watched episodes ordered by most recently watched.
	query, args := buildInClause(`
		SELECT season.parent_id AS series_id,
		       MAX(ep.season_number * 10000 + ep.episode_number) AS max_pos,
		       MAX(u.last_played_at) AS last_at
		FROM user_media_data u
		JOIN media_items ep ON ep.id = u.media_item_id AND ep.item_type = 'episode' AND ep.season_number > 0
		JOIN media_items season ON season.id = ep.parent_id AND season.item_type = 'season'
		WHERE u.user_id = ? AND u.is_watched = 1 AND ep.library_id IN (%s)
		GROUP BY season.parent_id
		ORDER BY last_at DESC
		LIMIT ?
	`, allowedLibIDs)
	allArgs := append([]any{userID}, args...)
	allArgs = append(allArgs, limit*2)

	rows, err := s.db.QueryContext(ctx, query, allArgs...)
	if err != nil {
		return nil, err
	}
	type candidate struct {
		seriesID int64
		maxPos   int
	}
	var cands []candidate
	for rows.Next() {
		var c candidate
		var lastAt sql.NullString
		if err := rows.Scan(&c.seriesID, &c.maxPos, &lastAt); err == nil && c.seriesID > 0 {
			cands = append(cands, c)
		}
	}
	rows.Close()

	var out []HomeItem
	for _, c := range cands {
		if len(out) >= limit {
			break
		}
		row := s.db.QueryRowContext(ctx, `
			SELECT ep.id, ep.library_id, ep.item_type, ep.parent_id, ep.season_number, ep.episode_number,
			       ep.title, ep.original_title, ep.sort_title, ep.overview, ep.tagline, ep.release_date,
			       ep.year, ep.runtime_sec, ep.rating, ep.tmdb_id, ep.imdb_id, ep.poster_path, ep.backdrop_path,
			       ep.locked_fields_json, ep.match_status, ep.created_at, ep.updated_at
			FROM media_items ep
			JOIN media_items season ON season.id = ep.parent_id
			LEFT JOIN user_media_data u ON u.media_item_id = ep.id AND u.user_id = ?
			WHERE season.parent_id = ? AND ep.item_type = 'episode' AND ep.season_number > 0
			  AND (ep.season_number * 10000 + ep.episode_number) > ?
			  AND COALESCE(u.is_watched, 0) = 0
			  AND EXISTS (SELECT 1 FROM media_sources ms WHERE ms.media_item_id = ep.id AND ms.is_missing = 0)
			ORDER BY ep.season_number ASC, ep.episode_number ASC
			LIMIT 1
		`, userID, c.seriesID, c.maxPos)
		nextEp, err := scanMediaItemRow(row)
		if err != nil {
			continue
		}
		series, _ := s.GetMediaItem(ctx, c.seriesID)
		ud, _ := s.GetUserMediaData(ctx, userID, nextEp.ID)
		var udVal model.UserMediaData
		if ud != nil {
			udVal = *ud
		}
		out = append(out, HomeItem{
			Item:     *nextEp,
			Series:   series,
			UserData: udVal,
		})
	}
	return out, nil
}

// --- Scan Tasks ---

func (s *Store) CreateScanTask(ctx context.Context, t *model.ScanTask) (*model.ScanTask, error) {
	if t.PayloadJSON == "" {
		t.PayloadJSON = "{}"
	}
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO scan_tasks(task_type, library_id, target_id, status, payload_json)
		VALUES(?, ?, ?, 'pending', ?)
	`, t.TaskType, t.LibraryID, t.TargetID, t.PayloadJSON)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	return s.GetScanTask(ctx, id)
}

func (s *Store) GetScanTask(ctx context.Context, id int64) (*model.ScanTask, error) {
	return scanTaskRow(s.db.QueryRowContext(ctx, `
		SELECT id, task_type, library_id, target_id, status, total_files, processed_files,
		       matched_count, unmatched_count, error_message, payload_json, started_at, finished_at, created_at
		FROM scan_tasks WHERE id = ?
	`, id))
}

func (s *Store) ListScanTasks(ctx context.Context, limit int) ([]model.ScanTask, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, task_type, library_id, target_id, status, total_files, processed_files,
		       matched_count, unmatched_count, error_message, payload_json, started_at, finished_at, created_at
		FROM scan_tasks ORDER BY id DESC LIMIT ?
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.ScanTask
	for rows.Next() {
		t, err := scanTaskFromRows(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

func (s *Store) MarkTaskRunning(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE scan_tasks SET status = 'running', started_at = CURRENT_TIMESTAMP WHERE id = ?
	`, id)
	return err
}

func (s *Store) UpdateTaskProgress(ctx context.Context, id int64, total, processed, matched, unmatched int) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE scan_tasks
		SET total_files = ?, processed_files = ?, matched_count = ?, unmatched_count = ?
		WHERE id = ?
	`, total, processed, matched, unmatched, id)
	return err
}

func (s *Store) FinishTask(ctx context.Context, id int64, status model.TaskStatus, errMsg string) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE scan_tasks
		SET status = ?, error_message = ?, finished_at = CURRENT_TIMESTAMP
		WHERE id = ?
	`, string(status), errMsg, id)
	return err
}

func (s *Store) RecoverStuckTasks(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE scan_tasks
		SET status = 'failed', error_message = 'server restarted before completion', finished_at = CURRENT_TIMESTAMP
		WHERE status IN ('running', 'pending')
	`)
	return err
}

func (s *Store) InsertScanTaskLog(ctx context.Context, entry *model.ScanTaskLog) (*model.ScanTaskLog, error) {
	if entry.Level == "" {
		entry.Level = "info"
	}
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO scan_task_logs(task_id, level, action, rel_path, media_item_id, title, match_status, detail, duration_ms)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, entry.TaskID, entry.Level, entry.Action, entry.RelPath, entry.MediaItemID, entry.Title, entry.MatchStatus, entry.Detail, entry.DurationMs)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return entry, nil
	}
	var out model.ScanTaskLog
	var itemID sql.NullInt64
	if err := s.db.QueryRowContext(ctx, `
		SELECT id, task_id, level, action, rel_path, media_item_id, title, match_status, detail, duration_ms, created_at
		FROM scan_task_logs WHERE id = ?
	`, id).Scan(&out.ID, &out.TaskID, &out.Level, &out.Action, &out.RelPath, &itemID, &out.Title, &out.MatchStatus, &out.Detail, &out.DurationMs, &out.CreatedAt); err != nil {
		return entry, nil
	}
	if itemID.Valid {
		v := itemID.Int64
		out.MediaItemID = &v
	}
	return &out, nil
}

func (s *Store) ListScanTaskLogs(ctx context.Context, taskID int64, action, level, queryStr string, limit, offset int) ([]model.ScanTaskLog, int, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	if offset < 0 {
		offset = 0
	}

	conds := []string{"task_id = ?"}
	args := []any{taskID}

	if action = strings.TrimSpace(action); action != "" {
		conds = append(conds, "action = ?")
		args = append(args, action)
	}
	if level = strings.TrimSpace(level); level != "" {
		conds = append(conds, "level = ?")
		args = append(args, level)
	}
	if q := strings.TrimSpace(queryStr); q != "" {
		like := "%" + q + "%"
		conds = append(conds, "(rel_path LIKE ? OR title LIKE ? OR detail LIKE ?)")
		args = append(args, like, like, like)
	}

	where := strings.Join(conds, " AND ")
	var total int
	if err := s.db.QueryRowContext(ctx, fmt.Sprintf(`SELECT COUNT(*) FROM scan_task_logs WHERE %s`, where), args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	listArgs := append(append([]any{}, args...), limit, offset)
	rows, err := s.db.QueryContext(ctx, fmt.Sprintf(`
		SELECT id, task_id, level, action, rel_path, media_item_id, title, match_status, detail, duration_ms, created_at
		FROM scan_task_logs
		WHERE %s
		ORDER BY id DESC
		LIMIT ? OFFSET ?
	`, where), listArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	out := make([]model.ScanTaskLog, 0)
	for rows.Next() {
		var item model.ScanTaskLog
		var itemID sql.NullInt64
		if err := rows.Scan(
			&item.ID, &item.TaskID, &item.Level, &item.Action, &item.RelPath,
			&itemID, &item.Title, &item.MatchStatus, &item.Detail, &item.DurationMs, &item.CreatedAt,
		); err != nil {
			return nil, 0, err
		}
		if itemID.Valid {
			v := itemID.Int64
			item.MediaItemID = &v
		}
		out = append(out, item)
	}
	return out, total, rows.Err()
}

func (s *Store) SummarizeScanTaskLogs(ctx context.Context, taskID int64) (map[string]int, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT action, COUNT(*) FROM scan_task_logs WHERE task_id = ? GROUP BY action
	`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	summary := make(map[string]int)
	for rows.Next() {
		var action string
		var cnt int
		if err := rows.Scan(&action, &cnt); err == nil {
			summary[action] = cnt
		}
	}
	return summary, rows.Err()
}

func scanMediaSourceFromRows(rows *sql.Rows) (*model.MediaSource, error) {
	var src model.MediaSource
	var stype, srole, bdmvJSON string
	var probedAt sql.NullTime
	var missing int
	err := rows.Scan(
		&src.ID, &src.MediaItemID, &src.MountID, &src.RelPath, &stype, &srole, &src.Edition,
		&src.FileSize, &src.Fingerprint, &src.MtimeUnix, &src.Container, &src.DurationSec, &src.Bitrate,
		&src.Width, &src.Height, &src.VideoCodec, &src.HDRType, &bdmvJSON, &probedAt, &missing,
		&src.CreatedAt, &src.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	src.SourceType = model.SourceType(stype)
	src.SourceRole = model.SourceRole(srole)
	src.IsMissing = missing == 1
	if bdmvJSON != "" && bdmvJSON != "[]" {
		_ = unmarshalJSON(bdmvJSON, &src.BDMVFiles)
	}
	if probedAt.Valid {
		t := probedAt.Time
		src.ProbedAt = &t
	}
	return &src, nil
}

func scanHomeItem(rows *sql.Rows) (HomeItem, error) {
	var hi HomeItem
	var itype, lockedJSON, mstatus string
	var parentID, tmdbID sql.NullInt64
	var watched, fav int
	var lastPlayed sql.NullTime
	err := rows.Scan(
		&hi.Item.ID, &hi.Item.LibraryID, &itype, &parentID, &hi.Item.SeasonNumber, &hi.Item.EpisodeNumber,
		&hi.Item.Title, &hi.Item.OriginalTitle, &hi.Item.SortTitle, &hi.Item.Overview, &hi.Item.Tagline, &hi.Item.ReleaseDate,
		&hi.Item.Year, &hi.Item.RuntimeSec, &hi.Item.Rating, &tmdbID, &hi.Item.IMDBID, &hi.Item.PosterPath, &hi.Item.BackdropPath,
		&lockedJSON, &mstatus, &hi.Item.CreatedAt, &hi.Item.UpdatedAt,
		&hi.UserData.UserID, &hi.UserData.MediaItemID, &hi.UserData.PositionSec, &hi.UserData.DurationSec,
		&watched, &hi.UserData.WatchCount, &fav, &lastPlayed, &hi.UserData.UpdatedAt,
	)
	if err != nil {
		return hi, err
	}
	hi.Item.ItemType = model.ItemType(itype)
	hi.Item.MatchStatus = model.MatchStatus(mstatus)
	if parentID.Valid {
		v := parentID.Int64
		hi.Item.ParentID = &v
	}
	if tmdbID.Valid {
		v := tmdbID.Int64
		hi.Item.TMDBID = &v
	}
	_ = unmarshalJSON(lockedJSON, &hi.Item.LockedFields)
	hi.UserData.IsWatched = watched == 1
	hi.UserData.IsFavorite = fav == 1
	if lastPlayed.Valid {
		t := lastPlayed.Time
		hi.UserData.LastPlayedAt = &t
	}
	return hi, nil
}

func scanTaskRow(row *sql.Row) (*model.ScanTask, error) {
	var t model.ScanTask
	var libID sql.NullInt64
	var status string
	var started, finished sql.NullTime
	err := row.Scan(
		&t.ID, &t.TaskType, &libID, &t.TargetID, &status, &t.TotalFiles, &t.ProcessedFiles,
		&t.MatchedCount, &t.UnmatchedCount, &t.ErrorMessage, &t.PayloadJSON, &started, &finished, &t.CreatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	t.Status = model.TaskStatus(status)
	if libID.Valid {
		v := libID.Int64
		t.LibraryID = &v
	}
	if started.Valid {
		v := started.Time
		t.StartedAt = &v
	}
	if finished.Valid {
		v := finished.Time
		t.FinishedAt = &v
	}
	return &t, nil
}

func scanTaskFromRows(rows *sql.Rows) (*model.ScanTask, error) {
	var t model.ScanTask
	var libID sql.NullInt64
	var status string
	var started, finished sql.NullTime
	err := rows.Scan(
		&t.ID, &t.TaskType, &libID, &t.TargetID, &status, &t.TotalFiles, &t.ProcessedFiles,
		&t.MatchedCount, &t.UnmatchedCount, &t.ErrorMessage, &t.PayloadJSON, &started, &finished, &t.CreatedAt,
	)
	if err != nil {
		return nil, err
	}
	t.Status = model.TaskStatus(status)
	if libID.Valid {
		v := libID.Int64
		t.LibraryID = &v
	}
	if started.Valid {
		v := started.Time
		t.StartedAt = &v
	}
	if finished.Valid {
		v := finished.Time
		t.FinishedAt = &v
	}
	return &t, nil
}

func unmarshalJSON(s string, dst any) error {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return jsonUnmarshal(s, dst)
}

var _ = fmt.Sprint
var _ = time.Now
