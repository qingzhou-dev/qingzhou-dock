package repository

const initialSchemaSQL = `
CREATE TABLE IF NOT EXISTS users (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	username TEXT NOT NULL UNIQUE,
	password_hash TEXT NOT NULL,
	role TEXT NOT NULL DEFAULT 'user' CHECK(role IN ('admin', 'user')),
	is_active INTEGER NOT NULL DEFAULT 1,
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS storage_mounts (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	name TEXT NOT NULL UNIQUE,
	driver_type TEXT NOT NULL DEFAULT 'local' CHECK(driver_type IN ('local', 'webdav', 'alist')),
	base_path TEXT NOT NULL,
	config_json TEXT NOT NULL DEFAULT '{}',
	redirect_enabled INTEGER NOT NULL DEFAULT 0,
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS libraries (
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

CREATE TABLE IF NOT EXISTS user_library_permissions (
	user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	library_id INTEGER NOT NULL REFERENCES libraries(id) ON DELETE CASCADE,
	can_access INTEGER NOT NULL DEFAULT 1,
	PRIMARY KEY (user_id, library_id)
);

CREATE TABLE IF NOT EXISTS roles (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	name TEXT NOT NULL UNIQUE,
	description TEXT NOT NULL DEFAULT '',
	is_system INTEGER NOT NULL DEFAULT 0,
	is_admin INTEGER NOT NULL DEFAULT 0,
	all_libraries INTEGER NOT NULL DEFAULT 0,
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS user_roles (
	user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	role_id INTEGER NOT NULL REFERENCES roles(id) ON DELETE CASCADE,
	PRIMARY KEY (user_id, role_id)
);

CREATE TABLE IF NOT EXISTS role_library_permissions (
	role_id INTEGER NOT NULL REFERENCES roles(id) ON DELETE CASCADE,
	library_id INTEGER NOT NULL REFERENCES libraries(id) ON DELETE CASCADE,
	PRIMARY KEY (role_id, library_id)
);

CREATE TABLE IF NOT EXISTS media_items (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	library_id INTEGER NOT NULL REFERENCES libraries(id) ON DELETE CASCADE,
	item_type TEXT NOT NULL CHECK(item_type IN ('movie', 'series', 'season', 'episode')),
	parent_id INTEGER REFERENCES media_items(id) ON DELETE CASCADE,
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

CREATE INDEX IF NOT EXISTS idx_media_items_library_type ON media_items(library_id, item_type);
CREATE INDEX IF NOT EXISTS idx_media_items_parent ON media_items(parent_id, season_number, episode_number);
CREATE INDEX IF NOT EXISTS idx_media_items_tmdb ON media_items(library_id, item_type, tmdb_id);
CREATE INDEX IF NOT EXISTS idx_media_items_match_status ON media_items(library_id, match_status);

CREATE VIRTUAL TABLE IF NOT EXISTS media_items_fts USING fts5(
	title,
	original_title,
	overview,
	content='media_items',
	content_rowid='id'
);

CREATE TRIGGER IF NOT EXISTS media_items_ai AFTER INSERT ON media_items BEGIN
	INSERT INTO media_items_fts(rowid, title, original_title, overview)
	VALUES (new.id, new.title, new.original_title, new.overview);
END;

CREATE TRIGGER IF NOT EXISTS media_items_ad AFTER DELETE ON media_items BEGIN
	INSERT INTO media_items_fts(media_items_fts, rowid, title, original_title, overview)
	VALUES ('delete', old.id, old.title, old.original_title, old.overview);
END;

CREATE TRIGGER IF NOT EXISTS media_items_au AFTER UPDATE ON media_items BEGIN
	INSERT INTO media_items_fts(media_items_fts, rowid, title, original_title, overview)
	VALUES ('delete', old.id, old.title, old.original_title, old.overview);
	INSERT INTO media_items_fts(rowid, title, original_title, overview)
	VALUES (new.id, new.title, new.original_title, new.overview);
END;

CREATE TABLE IF NOT EXISTS media_sources (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	media_item_id INTEGER NOT NULL REFERENCES media_items(id) ON DELETE CASCADE,
	mount_id INTEGER NOT NULL REFERENCES storage_mounts(id) ON DELETE CASCADE,
	rel_path TEXT NOT NULL,
	source_type TEXT NOT NULL DEFAULT 'file' CHECK(source_type IN ('file', 'bdmv', 'iso')),
	source_role TEXT NOT NULL DEFAULT 'main' CHECK(source_role IN ('main', 'extra', 'sample', 'trailer')),
	edition TEXT NOT NULL DEFAULT '',
	file_size INTEGER NOT NULL DEFAULT 0,
	fingerprint TEXT NOT NULL DEFAULT '',
	mtime_unix INTEGER NOT NULL DEFAULT 0,
	container TEXT NOT NULL DEFAULT '',
	duration_sec INTEGER NOT NULL DEFAULT 0,
	bitrate INTEGER NOT NULL DEFAULT 0,
	width INTEGER NOT NULL DEFAULT 0,
	height INTEGER NOT NULL DEFAULT 0,
	video_codec TEXT NOT NULL DEFAULT '',
	hdr_type TEXT NOT NULL DEFAULT '',
	bdmv_files_json TEXT NOT NULL DEFAULT '[]',
	probed_at DATETIME,
	is_missing INTEGER NOT NULL DEFAULT 0,
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	UNIQUE(mount_id, rel_path)
);

CREATE INDEX IF NOT EXISTS idx_media_sources_item ON media_sources(media_item_id);
CREATE INDEX IF NOT EXISTS idx_media_sources_fingerprint ON media_sources(fingerprint);

CREATE TABLE IF NOT EXISTS media_streams (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	source_id INTEGER NOT NULL REFERENCES media_sources(id) ON DELETE CASCADE,
	stream_index INTEGER NOT NULL DEFAULT 0,
	stream_type TEXT NOT NULL CHECK(stream_type IN ('video', 'audio', 'subtitle')),
	codec TEXT NOT NULL DEFAULT '',
	language TEXT NOT NULL DEFAULT '',
	title TEXT NOT NULL DEFAULT '',
	channels INTEGER NOT NULL DEFAULT 0,
	is_default INTEGER NOT NULL DEFAULT 0,
	is_external INTEGER NOT NULL DEFAULT 0,
	rel_path TEXT NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS idx_media_streams_source ON media_streams(source_id, stream_type);

CREATE TABLE IF NOT EXISTS playback_tokens (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	source_id INTEGER NOT NULL REFERENCES media_sources(id) ON DELETE CASCADE,
	token_hash TEXT NOT NULL UNIQUE,
	expires_at DATETIME NOT NULL,
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS persons (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	tmdb_person_id INTEGER NOT NULL UNIQUE,
	name TEXT NOT NULL,
	original_name TEXT NOT NULL DEFAULT '',
	profile_path TEXT NOT NULL DEFAULT '',
	biography TEXT NOT NULL DEFAULT '',
	birthday TEXT NOT NULL DEFAULT '',
	place_of_birth TEXT NOT NULL DEFAULT '',
	updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS media_credits (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	media_item_id INTEGER NOT NULL REFERENCES media_items(id) ON DELETE CASCADE,
	person_id INTEGER NOT NULL REFERENCES persons(id) ON DELETE CASCADE,
	credit_type TEXT NOT NULL CHECK(credit_type IN ('actor', 'director', 'writer')),
	character_name TEXT NOT NULL DEFAULT '',
	sort_order INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_media_credits_item ON media_credits(media_item_id, credit_type, sort_order);
CREATE INDEX IF NOT EXISTS idx_media_credits_person ON media_credits(person_id);

CREATE TABLE IF NOT EXISTS genres (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	tmdb_genre_id INTEGER UNIQUE,
	name TEXT NOT NULL UNIQUE
);

CREATE TABLE IF NOT EXISTS media_genres (
	media_item_id INTEGER NOT NULL REFERENCES media_items(id) ON DELETE CASCADE,
	genre_id INTEGER NOT NULL REFERENCES genres(id) ON DELETE CASCADE,
	PRIMARY KEY (media_item_id, genre_id)
);

CREATE TABLE IF NOT EXISTS collections (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	tmdb_collection_id INTEGER NOT NULL UNIQUE,
	name TEXT NOT NULL,
	overview TEXT NOT NULL DEFAULT '',
	poster_path TEXT NOT NULL DEFAULT '',
	backdrop_path TEXT NOT NULL DEFAULT '',
	updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS collection_items (
	collection_id INTEGER NOT NULL REFERENCES collections(id) ON DELETE CASCADE,
	media_item_id INTEGER NOT NULL REFERENCES media_items(id) ON DELETE CASCADE,
	sort_order INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (collection_id, media_item_id)
);

CREATE TABLE IF NOT EXISTS user_media_data (
	user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	media_item_id INTEGER NOT NULL REFERENCES media_items(id) ON DELETE CASCADE,
	position_sec INTEGER NOT NULL DEFAULT 0,
	duration_sec INTEGER NOT NULL DEFAULT 0,
	is_watched INTEGER NOT NULL DEFAULT 0,
	watch_count INTEGER NOT NULL DEFAULT 0,
	is_favorite INTEGER NOT NULL DEFAULT 0,
	last_played_at DATETIME,
	updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	PRIMARY KEY (user_id, media_item_id)
);

CREATE INDEX IF NOT EXISTS idx_user_media_data_user_recent ON user_media_data(user_id, last_played_at DESC);

CREATE TABLE IF NOT EXISTS system_settings (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL,
	updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS scan_tasks (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	task_type TEXT NOT NULL,
	library_id INTEGER REFERENCES libraries(id) ON DELETE SET NULL,
	target_id INTEGER NOT NULL DEFAULT 0,
	status TEXT NOT NULL DEFAULT 'pending' CHECK(status IN ('pending', 'running', 'completed', 'failed', 'cancelled')),
	total_files INTEGER NOT NULL DEFAULT 0,
	processed_files INTEGER NOT NULL DEFAULT 0,
	matched_count INTEGER NOT NULL DEFAULT 0,
	unmatched_count INTEGER NOT NULL DEFAULT 0,
	error_message TEXT NOT NULL DEFAULT '',
	payload_json TEXT NOT NULL DEFAULT '{}',
	started_at DATETIME,
	finished_at DATETIME,
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_scan_tasks_status ON scan_tasks(status, created_at DESC);

CREATE TABLE IF NOT EXISTS scan_task_logs (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	task_id INTEGER NOT NULL REFERENCES scan_tasks(id) ON DELETE CASCADE,
	level TEXT NOT NULL DEFAULT 'info' CHECK(level IN ('info', 'warn', 'error')),
	action TEXT NOT NULL,
	rel_path TEXT NOT NULL DEFAULT '',
	media_item_id INTEGER,
	title TEXT NOT NULL DEFAULT '',
	match_status TEXT NOT NULL DEFAULT '',
	detail TEXT NOT NULL DEFAULT '',
	duration_ms INTEGER NOT NULL DEFAULT 0,
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_scan_task_logs_task ON scan_task_logs(task_id, id DESC);
CREATE INDEX IF NOT EXISTS idx_scan_task_logs_action ON scan_task_logs(task_id, action);

CREATE TABLE IF NOT EXISTS audit_logs (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	user_id INTEGER REFERENCES users(id) ON DELETE SET NULL,
	username TEXT NOT NULL DEFAULT '',
	category TEXT NOT NULL,
	action TEXT NOT NULL,
	target_type TEXT NOT NULL DEFAULT '',
	target_id TEXT NOT NULL DEFAULT '',
	status TEXT NOT NULL DEFAULT 'success' CHECK(status IN ('success', 'failed')),
	detail TEXT NOT NULL DEFAULT '',
	ip TEXT NOT NULL DEFAULT '',
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_audit_logs_created ON audit_logs(created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_audit_logs_category ON audit_logs(category, action);
CREATE INDEX IF NOT EXISTS idx_audit_logs_user ON audit_logs(user_id, created_at DESC);

CREATE TABLE IF NOT EXISTS rss_feeds (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	name TEXT NOT NULL,
	url TEXT NOT NULL,
	enabled INTEGER NOT NULL DEFAULT 1,
	library_id INTEGER REFERENCES libraries(id) ON DELETE SET NULL,
	qb_category TEXT NOT NULL DEFAULT '',
	qb_save_path TEXT NOT NULL DEFAULT '',
	qb_tags TEXT NOT NULL DEFAULT 'qingzhou',
	qb_paused INTEGER NOT NULL DEFAULT 0,
	include_keywords TEXT NOT NULL DEFAULT '',
	exclude_keywords TEXT NOT NULL DEFAULT '',
	proxy_url TEXT NOT NULL DEFAULT '',
	user_agent TEXT NOT NULL DEFAULT '',
	poll_interval_min INTEGER NOT NULL DEFAULT 5,
	skip_initial INTEGER NOT NULL DEFAULT 0,
	initial_synced INTEGER NOT NULL DEFAULT 0,
	last_polled_at DATETIME,
	last_error TEXT NOT NULL DEFAULT '',
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS download_jobs (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	feed_id INTEGER REFERENCES rss_feeds(id) ON DELETE SET NULL,
	library_id INTEGER REFERENCES libraries(id) ON DELETE SET NULL,
	item_guid TEXT NOT NULL DEFAULT '',
	title TEXT NOT NULL,
	torrent_url TEXT NOT NULL DEFAULT '',
	torrent_hash TEXT NOT NULL DEFAULT '',
	qb_category TEXT NOT NULL DEFAULT '',
	qb_tags TEXT NOT NULL DEFAULT '',
	save_path TEXT NOT NULL DEFAULT '',
	total_size INTEGER NOT NULL DEFAULT 0,
	progress REAL NOT NULL DEFAULT 0,
	dl_speed INTEGER NOT NULL DEFAULT 0,
	up_speed INTEGER NOT NULL DEFAULT 0,
	eta_sec INTEGER NOT NULL DEFAULT 0,
	qb_state TEXT NOT NULL DEFAULT '',
	status TEXT NOT NULL DEFAULT 'queued' CHECK(status IN ('queued', 'downloading', 'completed', 'scanned', 'skipped', 'failed')),
	error_message TEXT NOT NULL DEFAULT '',
	scan_task_id INTEGER,
	completed_at DATETIME,
	scanned_at DATETIME,
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_download_jobs_feed_guid ON download_jobs(feed_id, item_guid);
CREATE INDEX IF NOT EXISTS idx_download_jobs_hash ON download_jobs(torrent_hash);
CREATE INDEX IF NOT EXISTS idx_download_jobs_status ON download_jobs(status, created_at DESC);
`
