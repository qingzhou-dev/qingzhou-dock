package model

import "time"

type UserRole string

const (
	RoleAdmin UserRole = "admin"
	RoleUser  UserRole = "user"
)

type Role struct {
	ID           int64     `json:"id"`
	Name         string    `json:"name"`
	Description  string    `json:"description"`
	IsSystem     bool      `json:"is_system"`
	IsAdmin      bool      `json:"is_admin"`
	AllLibraries bool      `json:"all_libraries"`
	LibraryIDs   []int64   `json:"library_ids"`
	UserCount    int       `json:"user_count,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

type User struct {
	ID           int64     `json:"id"`
	Username     string    `json:"username"`
	PasswordHash string    `json:"-"`
	Role         UserRole  `json:"role"`
	Roles        []Role    `json:"roles,omitempty"`
	IsActive     bool      `json:"is_active"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

type DriverType string

const (
	DriverLocal  DriverType = "local"
	DriverWebDAV DriverType = "webdav"
	DriverAlist  DriverType = "alist"
)

type StorageMount struct {
	ID              int64      `json:"id"`
	Name            string     `json:"name"`
	DriverType      DriverType `json:"driver_type"`
	BasePath        string     `json:"base_path"`
	ConfigJSON      string     `json:"config_json"`
	RedirectEnabled bool       `json:"redirect_enabled"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

type MediaType string

const (
	MediaTypeMovie MediaType = "movie"
	MediaTypeTV    MediaType = "tv"
	MediaTypeAnime MediaType = "anime"
	MediaTypeMixed MediaType = "mixed"
)

type Library struct {
	ID                int64      `json:"id"`
	Name              string     `json:"name"`
	MediaType         MediaType  `json:"media_type"`
	MountID           int64      `json:"mount_id"`
	RootPaths         []string   `json:"root_paths"`
	ScanCron          string     `json:"scan_cron"`
	WatchEnabled      bool       `json:"watch_enabled"`
	ScraperConfigJSON string     `json:"scraper_config_json"`
	LastScannedAt     *time.Time `json:"last_scanned_at,omitempty"`
	CreatedAt         time.Time  `json:"created_at"`
	UpdatedAt         time.Time  `json:"updated_at"`
}

type ItemType string

const (
	ItemMovie   ItemType = "movie"
	ItemSeries  ItemType = "series"
	ItemSeason  ItemType = "season"
	ItemEpisode ItemType = "episode"
)

type MatchStatus string

const (
	MatchMatched   MatchStatus = "matched"
	MatchUnmatched MatchStatus = "unmatched"
	MatchManual    MatchStatus = "manual"
	MatchLocal     MatchStatus = "local"
)

type MediaItem struct {
	ID            int64       `json:"id"`
	LibraryID     int64       `json:"library_id"`
	ItemType      ItemType    `json:"item_type"`
	ParentID      *int64      `json:"parent_id,omitempty"`
	SeasonNumber  int         `json:"season_number"`
	EpisodeNumber int         `json:"episode_number"`
	Title         string      `json:"title"`
	OriginalTitle string      `json:"original_title"`
	SortTitle     string      `json:"sort_title"`
	Overview      string      `json:"overview"`
	Tagline       string      `json:"tagline"`
	ReleaseDate   string      `json:"release_date"`
	Year          int         `json:"year"`
	RuntimeSec    int         `json:"runtime_sec"`
	Rating        float64     `json:"rating"`
	TMDBID        *int64      `json:"tmdb_id,omitempty"`
	IMDBID        string      `json:"imdb_id"`
	PosterPath    string      `json:"poster_path"`
	BackdropPath  string      `json:"backdrop_path"`
	LockedFields  []string       `json:"locked_fields"`
	MatchStatus   MatchStatus    `json:"match_status"`
	UserData      *UserMediaData `json:"user_data,omitempty"`
	CreatedAt     time.Time      `json:"created_at"`
	UpdatedAt     time.Time      `json:"updated_at"`
}

type SourceType string

const (
	SourceFile SourceType = "file"
	SourceBDMV SourceType = "bdmv"
	SourceISO  SourceType = "iso"
)

type SourceRole string

const (
	RoleMain    SourceRole = "main"
	RoleExtra   SourceRole = "extra"
	RoleSample  SourceRole = "sample"
	RoleTrailer SourceRole = "trailer"
)

type BDMVFile struct {
	RelPath string `json:"rel_path"`
	Size    int64  `json:"size"`
}

type MediaSource struct {
	ID          int64      `json:"id"`
	MediaItemID int64      `json:"media_item_id"`
	MountID     int64      `json:"mount_id"`
	RelPath     string     `json:"rel_path"`
	SourceType  SourceType `json:"source_type"`
	SourceRole  SourceRole `json:"source_role"`
	Edition     string     `json:"edition"`
	FileSize    int64      `json:"file_size"`
	Fingerprint string     `json:"fingerprint"`
	MtimeUnix   int64      `json:"mtime_unix"`
	Container   string     `json:"container"`
	DurationSec int        `json:"duration_sec"`
	Bitrate     int64      `json:"bitrate"`
	Width       int        `json:"width"`
	Height      int        `json:"height"`
	VideoCodec  string     `json:"video_codec"`
	HDRType     string     `json:"hdr_type"`
	BDMVFiles   []BDMVFile `json:"bdmv_files,omitempty"`
	ProbedAt    *time.Time `json:"probed_at,omitempty"`
	IsMissing   bool       `json:"is_missing"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
}

type StreamType string

const (
	StreamVideo    StreamType = "video"
	StreamAudio    StreamType = "audio"
	StreamSubtitle StreamType = "subtitle"
)

type MediaStream struct {
	ID          int64      `json:"id"`
	SourceID    int64      `json:"source_id"`
	StreamIndex int        `json:"stream_index"`
	StreamType  StreamType `json:"stream_type"`
	Codec       string     `json:"codec"`
	Language    string     `json:"language"`
	Title       string     `json:"title"`
	Channels    int        `json:"channels"`
	IsDefault   bool       `json:"is_default"`
	IsExternal  bool       `json:"is_external"`
	RelPath     string     `json:"rel_path,omitempty"`
}

type Person struct {
	ID           int64     `json:"id"`
	TMDBPersonID int64     `json:"tmdb_person_id"`
	Name         string    `json:"name"`
	OriginalName string    `json:"original_name"`
	ProfilePath  string    `json:"profile_path"`
	Biography    string    `json:"biography"`
	Birthday     string    `json:"birthday"`
	PlaceOfBirth string    `json:"place_of_birth"`
	UpdatedAt    time.Time `json:"updated_at"`
}

type MediaCredit struct {
	ID            int64   `json:"id"`
	MediaItemID   int64   `json:"media_item_id"`
	PersonID      int64   `json:"person_id"`
	CreditType    string  `json:"credit_type"`
	CharacterName string  `json:"character_name"`
	SortOrder     int     `json:"sort_order"`
	Person        *Person `json:"person,omitempty"`
}

type Genre struct {
	ID          int64  `json:"id"`
	TMDBGenreID *int64 `json:"tmdb_genre_id,omitempty"`
	Name        string `json:"name"`
}

type Collection struct {
	ID               int64     `json:"id"`
	TMDBCollectionID int64     `json:"tmdb_collection_id"`
	Name             string    `json:"name"`
	Overview         string    `json:"overview"`
	PosterPath       string    `json:"poster_path"`
	BackdropPath     string    `json:"backdrop_path"`
	UpdatedAt        time.Time `json:"updated_at"`
}

type UserMediaData struct {
	UserID          int64      `json:"user_id"`
	MediaItemID     int64      `json:"media_item_id"`
	PositionSec     int        `json:"position_sec"`
	DurationSec     int        `json:"duration_sec"`
	IsWatched       bool       `json:"is_watched"`
	WatchCount      int        `json:"watch_count"`
	IsFavorite      bool       `json:"is_favorite"`
	WatchedEpisodes int        `json:"watched_episodes,omitempty"`
	TotalEpisodes   int        `json:"total_episodes,omitempty"`
	LastPlayedAt    *time.Time `json:"last_played_at,omitempty"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

type TaskStatus string

const (
	TaskPending   TaskStatus = "pending"
	TaskRunning   TaskStatus = "running"
	TaskCompleted TaskStatus = "completed"
	TaskFailed    TaskStatus = "failed"
	TaskCancelled TaskStatus = "cancelled"
)

type ScanTask struct {
	ID             int64      `json:"id"`
	TaskType       string     `json:"task_type"`
	LibraryID      *int64     `json:"library_id,omitempty"`
	TargetID       int64      `json:"target_id"`
	Status         TaskStatus `json:"status"`
	TotalFiles     int        `json:"total_files"`
	ProcessedFiles int        `json:"processed_files"`
	MatchedCount   int        `json:"matched_count"`
	UnmatchedCount int        `json:"unmatched_count"`
	CurrentFile    string     `json:"current_file,omitempty"`
	ErrorMessage   string     `json:"error_message"`
	PayloadJSON    string     `json:"payload_json"`
	StartedAt      *time.Time `json:"started_at,omitempty"`
	FinishedAt     *time.Time `json:"finished_at,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
}

type ScanTaskLog struct {
	ID          int64     `json:"id"`
	TaskID      int64     `json:"task_id"`
	Level       string    `json:"level"`
	Action      string    `json:"action"`
	RelPath     string    `json:"rel_path"`
	MediaItemID *int64    `json:"media_item_id,omitempty"`
	Title       string    `json:"title"`
	MatchStatus string    `json:"match_status"`
	Detail      string    `json:"detail"`
	DurationMs  int64     `json:"duration_ms"`
	CreatedAt   time.Time `json:"created_at"`
}

type AuditLog struct {
	ID         int64     `json:"id"`
	UserID     *int64    `json:"user_id,omitempty"`
	Username   string    `json:"username"`
	Category   string    `json:"category"`
	Action     string    `json:"action"`
	TargetType string    `json:"target_type"`
	TargetID   string    `json:"target_id"`
	Status     string    `json:"status"`
	Detail     string    `json:"detail"`
	IP         string    `json:"ip"`
	CreatedAt  time.Time `json:"created_at"`
}

type DownloadStatus string

const (
	DownloadQueued      DownloadStatus = "queued"
	DownloadDownloading DownloadStatus = "downloading"
	DownloadCompleted   DownloadStatus = "completed"
	DownloadScanned     DownloadStatus = "scanned"
	DownloadSkipped     DownloadStatus = "skipped"
	DownloadFailed      DownloadStatus = "failed"
)

type RSSFeed struct {
	ID              int64      `json:"id"`
	Name            string     `json:"name"`
	URL             string     `json:"url"`
	Enabled         bool       `json:"enabled"`
	LibraryID       *int64     `json:"library_id,omitempty"`
	QBCategory      string     `json:"qb_category"`
	QBSavePath      string     `json:"qb_save_path"`
	QBTags          string     `json:"qb_tags"`
	QBPaused        bool       `json:"qb_paused"`
	IncludeKeywords string     `json:"include_keywords"`
	ExcludeKeywords string     `json:"exclude_keywords"`
	ProxyURL        string     `json:"proxy_url"`
	UserAgent       string     `json:"user_agent"`
	PollIntervalMin int        `json:"poll_interval_min"`
	SkipInitial     bool       `json:"skip_initial"`
	InitialSynced   bool       `json:"initial_synced"`
	LastPolledAt    *time.Time `json:"last_polled_at,omitempty"`
	LastError       string     `json:"last_error"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

type DownloadJob struct {
	ID           int64          `json:"id"`
	FeedID       *int64         `json:"feed_id,omitempty"`
	LibraryID    *int64         `json:"library_id,omitempty"`
	ItemGUID     string         `json:"item_guid"`
	Title        string         `json:"title"`
	TorrentURL   string         `json:"-"`
	TorrentHash  string         `json:"torrent_hash"`
	QBCategory   string         `json:"qb_category"`
	QBTags       string         `json:"qb_tags"`
	SavePath     string         `json:"save_path"`
	TotalSize    int64          `json:"total_size"`
	Progress     float64        `json:"progress"`
	DlSpeed      int64          `json:"dl_speed"`
	UpSpeed      int64          `json:"up_speed"`
	EtaSec       int64          `json:"eta_sec"`
	QBState      string         `json:"qb_state"`
	Status       DownloadStatus `json:"status"`
	ErrorMessage string         `json:"error_message"`
	ScanTaskID   *int64         `json:"scan_task_id,omitempty"`
	CompletedAt  *time.Time     `json:"completed_at,omitempty"`
	ScannedAt    *time.Time     `json:"scanned_at,omitempty"`
	CreatedAt    time.Time      `json:"created_at"`
	UpdatedAt    time.Time      `json:"updated_at"`
}
