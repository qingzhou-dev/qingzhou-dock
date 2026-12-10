package scraper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/proxy"
)

const (
	DefaultTMDBAPIBase   = "https://api.themoviedb.org/3"
	DefaultTMDBImageBase = "https://image.tmdb.org/t/p"
)

var ErrNoAPIKey = errors.New("未配置 TMDB API 密钥")

// TMDBConfig configures the TMDB metadata client.
type TMDBConfig struct {
	APIKey          string
	ProxyURL        string
	APIBaseURL      string
	ImageBaseURL    string
	PrimaryLang     string
	FallbackLang    string
	IncludeAdult    bool
	RequestsPerSec  int
	RequestTimeout  time.Duration
}

// SearchResult represents a TMDB search candidate.
type SearchResult struct {
	TMDBID        int64   `json:"tmdb_id"`
	MediaType     string  `json:"media_type"` // "movie" or "tv"
	Title         string  `json:"title"`
	OriginalTitle string  `json:"original_title"`
	Overview      string  `json:"overview"`
	ReleaseDate   string  `json:"release_date"`
	Year          int     `json:"year"`
	PosterPath    string  `json:"poster_path"`
	BackdropPath  string  `json:"backdrop_path"`
	Rating        float64 `json:"rating"`
}

// CreditInfo represents a cast or crew member from TMDB.
type CreditInfo struct {
	TMDBPersonID  int64
	Name          string
	OriginalName  string
	ProfilePath   string
	CreditType    string // "actor", "director", "writer"
	CharacterName string
	SortOrder     int
}

// GenreInfo represents a TMDB genre.
type GenreInfo struct {
	TMDBGenreID int64
	Name        string
}

// CollectionInfo represents a TMDB movie collection.
type CollectionInfo struct {
	TMDBCollectionID int64
	Name             string
	Overview         string
	PosterPath       string
	BackdropPath     string
}

// MovieDetails holds merged zh-CN -> en-US movie metadata.
type MovieDetails struct {
	TMDBID        int64
	IMDBID        string
	Title         string
	OriginalTitle string
	Overview      string
	Tagline       string
	ReleaseDate   string
	Year          int
	RuntimeSec    int
	Rating        float64
	PosterPath    string
	BackdropPath  string
	Genres        []GenreInfo
	Credits       []CreditInfo
	Collection    *CollectionInfo
}

// SeriesDetails holds merged zh-CN -> en-US TV/Anime series metadata.
type SeriesDetails struct {
	TMDBID        int64
	IMDBID        string
	Title         string
	OriginalTitle string
	Overview      string
	Tagline       string
	ReleaseDate   string
	Year          int
	Rating        float64
	PosterPath    string
	BackdropPath  string
	Genres        []GenreInfo
	Credits       []CreditInfo
	SeasonNumbers []int
}

// EpisodeDetails holds merged zh-CN -> en-US episode metadata.
type EpisodeDetails struct {
	TMDBID        int64
	SeasonNumber  int
	EpisodeNumber int
	Title         string
	Overview      string
	AirDate       string
	RuntimeSec    int
	Rating        float64
	StillPath     string
}

// SeasonDetails holds merged season metadata and its episodes.
type SeasonDetails struct {
	TMDBID       int64
	SeasonNumber int
	Title        string
	Overview     string
	AirDate      string
	PosterPath   string
	Episodes     []EpisodeDetails
}

// TMDBClient communicates with TMDB v3/v4 APIs with proxy and rate limiting support.
type TMDBClient struct {
	mu           sync.RWMutex
	cfg          TMDBConfig
	httpClient   *http.Client
	rateMu       sync.Mutex
	nextAllowed  time.Time
	minInterval  time.Duration
}

// NewTMDBClient initializes a TMDBClient.
func NewTMDBClient(cfg TMDBConfig) (*TMDBClient, error) {
	c := &TMDBClient{}
	if err := c.UpdateConfig(cfg); err != nil {
		return nil, err
	}
	return c, nil
}

// UpdateConfig atomically swaps client configuration and proxy transport.
func (c *TMDBClient) UpdateConfig(cfg TMDBConfig) error {
	cfg.APIBaseURL = NormalizeTMDBAPIBase(cfg.APIBaseURL)
	if strings.TrimSpace(cfg.ImageBaseURL) == "" {
		cfg.ImageBaseURL = DefaultTMDBImageBase
	}
	cfg.ImageBaseURL = strings.TrimRight(cfg.ImageBaseURL, "/")
	if cfg.PrimaryLang == "" {
		cfg.PrimaryLang = "zh-CN"
	}
	if cfg.FallbackLang == "" {
		cfg.FallbackLang = "en-US"
	}
	if cfg.RequestsPerSec <= 0 {
		cfg.RequestsPerSec = 20
	}
	if cfg.RequestTimeout <= 0 {
		cfg.RequestTimeout = 20 * time.Second
	}

	hc, err := BuildHTTPClient(cfg.ProxyURL, cfg.RequestTimeout)
	if err != nil {
		return err
	}

	c.mu.Lock()
	c.cfg = cfg
	c.httpClient = hc
	c.minInterval = time.Second / time.Duration(cfg.RequestsPerSec)
	c.mu.Unlock()
	return nil
}

// ImageURL builds a full TMDB image URL for a given path (e.g. "/abc.jpg") and size ("original", "w500").
func (c *TMDBClient) ImageURL(tmdbPath, size string) string {
	if tmdbPath == "" {
		return ""
	}
	if strings.HasPrefix(tmdbPath, "http://") || strings.HasPrefix(tmdbPath, "https://") {
		return tmdbPath
	}
	if size == "" {
		size = "original"
	}
	c.mu.RLock()
	base := c.cfg.ImageBaseURL
	c.mu.RUnlock()
	return fmt.Sprintf("%s/%s/%s", base, size, strings.TrimPrefix(tmdbPath, "/"))
}

// HTTPClient returns the configured HTTP client (including proxy settings) for image downloads.
func (c *TMDBClient) HTTPClient() *http.Client {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.httpClient
}

func (c *TMDBClient) includeAdultValue(override *bool) string {
	if override != nil {
		if *override {
			return "true"
		}
		return "false"
	}
	c.mu.RLock()
	v := c.cfg.IncludeAdult
	c.mu.RUnlock()
	if v {
		return "true"
	}
	return "false"
}

// SearchMovie searches TMDB movies using primary language and configured include_adult flag.
func (c *TMDBClient) SearchMovie(ctx context.Context, query string, year int) ([]SearchResult, error) {
	return c.SearchMovieOpts(ctx, query, year, nil)
}

// SearchMovieOpts searches TMDB movies with an optional per-request include_adult override.
func (c *TMDBClient) SearchMovieOpts(ctx context.Context, query string, year int, includeAdult *bool) ([]SearchResult, error) {
	c.mu.RLock()
	lang := c.cfg.PrimaryLang
	c.mu.RUnlock()

	params := url.Values{}
	params.Set("query", query)
	params.Set("language", lang)
	params.Set("include_adult", c.includeAdultValue(includeAdult))
	if year > 0 {
		params.Set("year", strconv.Itoa(year))
	}

	var resp struct {
		Results []struct {
			ID            int64   `json:"id"`
			Title         string  `json:"title"`
			OriginalTitle string  `json:"original_title"`
			Overview      string  `json:"overview"`
			ReleaseDate   string  `json:"release_date"`
			PosterPath    string  `json:"poster_path"`
			BackdropPath  string  `json:"backdrop_path"`
			VoteAverage   float64 `json:"vote_average"`
		} `json:"results"`
	}
	if err := c.getJSON(ctx, "/search/movie", params, &resp); err != nil {
		return nil, err
	}

	// Retry without year filter if exact year search returned empty.
	if len(resp.Results) == 0 && year > 0 {
		params.Del("year")
		if err := c.getJSON(ctx, "/search/movie", params, &resp); err != nil {
			return nil, err
		}
	}

	out := make([]SearchResult, 0, len(resp.Results))
	for _, r := range resp.Results {
		out = append(out, SearchResult{
			TMDBID:        r.ID,
			MediaType:     "movie",
			Title:         r.Title,
			OriginalTitle: r.OriginalTitle,
			Overview:      r.Overview,
			ReleaseDate:   r.ReleaseDate,
			Year:          extractYear(r.ReleaseDate),
			PosterPath:    r.PosterPath,
			BackdropPath:  r.BackdropPath,
			Rating:        r.VoteAverage,
		})
	}
	return out, nil
}

// SearchTV searches TMDB TV shows using primary language and configured include_adult flag.
func (c *TMDBClient) SearchTV(ctx context.Context, query string, year int) ([]SearchResult, error) {
	return c.SearchTVOpts(ctx, query, year, nil)
}

// SearchTVOpts searches TMDB TV shows with an optional per-request include_adult override.
func (c *TMDBClient) SearchTVOpts(ctx context.Context, query string, year int, includeAdult *bool) ([]SearchResult, error) {
	c.mu.RLock()
	lang := c.cfg.PrimaryLang
	c.mu.RUnlock()

	params := url.Values{}
	params.Set("query", query)
	params.Set("language", lang)
	params.Set("include_adult", c.includeAdultValue(includeAdult))
	if year > 0 {
		params.Set("first_air_date_year", strconv.Itoa(year))
	}

	var resp struct {
		Results []struct {
			ID           int64   `json:"id"`
			Name         string  `json:"name"`
			OriginalName string  `json:"original_name"`
			Overview     string  `json:"overview"`
			FirstAirDate string  `json:"first_air_date"`
			PosterPath   string  `json:"poster_path"`
			BackdropPath string  `json:"backdrop_path"`
			VoteAverage  float64 `json:"vote_average"`
		} `json:"results"`
	}
	if err := c.getJSON(ctx, "/search/tv", params, &resp); err != nil {
		return nil, err
	}
	if len(resp.Results) == 0 && year > 0 {
		params.Del("first_air_date_year")
		if err := c.getJSON(ctx, "/search/tv", params, &resp); err != nil {
			return nil, err
		}
	}

	out := make([]SearchResult, 0, len(resp.Results))
	for _, r := range resp.Results {
		out = append(out, SearchResult{
			TMDBID:        r.ID,
			MediaType:     "tv",
			Title:         r.Name,
			OriginalTitle: r.OriginalName,
			Overview:      r.Overview,
			ReleaseDate:   r.FirstAirDate,
			Year:          extractYear(r.FirstAirDate),
			PosterPath:    r.PosterPath,
			BackdropPath:  r.BackdropPath,
			Rating:        r.VoteAverage,
		})
	}
	return out, nil
}

type tmdbMovieRaw struct {
	ID                  int64   `json:"id"`
	IMDBID              string  `json:"imdb_id"`
	Title               string  `json:"title"`
	OriginalTitle       string  `json:"original_title"`
	Overview            string  `json:"overview"`
	Tagline             string  `json:"tagline"`
	ReleaseDate         string  `json:"release_date"`
	Runtime             int     `json:"runtime"`
	VoteAverage         float64 `json:"vote_average"`
	PosterPath          string  `json:"poster_path"`
	BackdropPath        string  `json:"backdrop_path"`
	BelongsToCollection *struct {
		ID           int64  `json:"id"`
		Name         string `json:"name"`
		Overview     string `json:"overview"`
		PosterPath   string `json:"poster_path"`
		BackdropPath string `json:"backdrop_path"`
	} `json:"belongs_to_collection"`
	Genres []struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	} `json:"genres"`
	Credits tmdbCreditsRaw `json:"credits"`
}

type tmdbCreditsRaw struct {
	Cast []struct {
		ID           int64  `json:"id"`
		Name         string `json:"name"`
		OriginalName string `json:"original_name"`
		ProfilePath  string `json:"profile_path"`
		Character    string `json:"character"`
		Order        int    `json:"order"`
	} `json:"cast"`
	Crew []struct {
		ID           int64  `json:"id"`
		Name         string `json:"name"`
		OriginalName string `json:"original_name"`
		ProfilePath  string `json:"profile_path"`
		Job          string `json:"job"`
	} `json:"crew"`
}

// GetMovie fetches movie details with primary language and merges missing fields from fallback language.
func (c *TMDBClient) GetMovie(ctx context.Context, tmdbID int64) (*MovieDetails, error) {
	c.mu.RLock()
	primary, fallback := c.cfg.PrimaryLang, c.cfg.FallbackLang
	c.mu.RUnlock()

	raw, err := c.fetchMovieRaw(ctx, tmdbID, primary, "credits")
	if err != nil {
		return nil, err
	}

	if fallback != "" && fallback != primary && (raw.Title == "" || raw.Overview == "" || raw.Tagline == "") {
		if fb, err := c.fetchMovieRaw(ctx, tmdbID, fallback, ""); err == nil {
			if raw.Title == "" {
				raw.Title = fb.Title
			}
			if raw.Overview == "" {
				raw.Overview = fb.Overview
			}
			if raw.Tagline == "" {
				raw.Tagline = fb.Tagline
			}
			if raw.PosterPath == "" {
				raw.PosterPath = fb.PosterPath
			}
			if raw.BackdropPath == "" {
				raw.BackdropPath = fb.BackdropPath
			}
		}
	}

	out := &MovieDetails{
		TMDBID:        raw.ID,
		IMDBID:        raw.IMDBID,
		Title:         raw.Title,
		OriginalTitle: raw.OriginalTitle,
		Overview:      raw.Overview,
		Tagline:       raw.Tagline,
		ReleaseDate:   raw.ReleaseDate,
		Year:          extractYear(raw.ReleaseDate),
		RuntimeSec:    raw.Runtime * 60,
		Rating:        raw.VoteAverage,
		PosterPath:    raw.PosterPath,
		BackdropPath:  raw.BackdropPath,
		Credits:       normalizeCredits(raw.Credits),
	}
	for _, g := range raw.Genres {
		out.Genres = append(out.Genres, GenreInfo{TMDBGenreID: g.ID, Name: g.Name})
	}
	if raw.BelongsToCollection != nil && raw.BelongsToCollection.ID > 0 {
		out.Collection = &CollectionInfo{
			TMDBCollectionID: raw.BelongsToCollection.ID,
			Name:             raw.BelongsToCollection.Name,
			Overview:         raw.BelongsToCollection.Overview,
			PosterPath:       raw.BelongsToCollection.PosterPath,
			BackdropPath:     raw.BelongsToCollection.BackdropPath,
		}
	}
	return out, nil
}

func (c *TMDBClient) fetchMovieRaw(ctx context.Context, tmdbID int64, lang, appendResp string) (*tmdbMovieRaw, error) {
	params := url.Values{}
	params.Set("language", lang)
	if appendResp != "" {
		params.Set("append_to_response", appendResp)
	}
	var raw tmdbMovieRaw
	if err := c.getJSON(ctx, fmt.Sprintf("/movie/%d", tmdbID), params, &raw); err != nil {
		return nil, err
	}
	return &raw, nil
}

type tmdbSeriesRaw struct {
	ID           int64   `json:"id"`
	Name         string  `json:"name"`
	OriginalName string  `json:"original_name"`
	Overview     string  `json:"overview"`
	Tagline      string  `json:"tagline"`
	FirstAirDate string  `json:"first_air_date"`
	VoteAverage  float64 `json:"vote_average"`
	PosterPath   string  `json:"poster_path"`
	BackdropPath string  `json:"backdrop_path"`
	Genres       []struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	} `json:"genres"`
	Seasons []struct {
		SeasonNumber int `json:"season_number"`
	} `json:"seasons"`
	ExternalIDs struct {
		IMDBID string `json:"imdb_id"`
	} `json:"external_ids"`
	Credits tmdbCreditsRaw `json:"credits"`
}

// GetSeries fetches TV/Anime series details with primary language and en-US fallback.
func (c *TMDBClient) GetSeries(ctx context.Context, tmdbID int64) (*SeriesDetails, error) {
	c.mu.RLock()
	primary, fallback := c.cfg.PrimaryLang, c.cfg.FallbackLang
	c.mu.RUnlock()

	raw, err := c.fetchSeriesRaw(ctx, tmdbID, primary, "credits,external_ids")
	if err != nil {
		return nil, err
	}
	if fallback != "" && fallback != primary && (raw.Name == "" || raw.Overview == "" || raw.Tagline == "") {
		if fb, err := c.fetchSeriesRaw(ctx, tmdbID, fallback, ""); err == nil {
			if raw.Name == "" {
				raw.Name = fb.Name
			}
			if raw.Overview == "" {
				raw.Overview = fb.Overview
			}
			if raw.Tagline == "" {
				raw.Tagline = fb.Tagline
			}
			if raw.PosterPath == "" {
				raw.PosterPath = fb.PosterPath
			}
			if raw.BackdropPath == "" {
				raw.BackdropPath = fb.BackdropPath
			}
		}
	}

	out := &SeriesDetails{
		TMDBID:        raw.ID,
		IMDBID:        raw.ExternalIDs.IMDBID,
		Title:         raw.Name,
		OriginalTitle: raw.OriginalName,
		Overview:      raw.Overview,
		Tagline:       raw.Tagline,
		ReleaseDate:   raw.FirstAirDate,
		Year:          extractYear(raw.FirstAirDate),
		Rating:        raw.VoteAverage,
		PosterPath:    raw.PosterPath,
		BackdropPath:  raw.BackdropPath,
		Credits:       normalizeCredits(raw.Credits),
	}
	for _, g := range raw.Genres {
		out.Genres = append(out.Genres, GenreInfo{TMDBGenreID: g.ID, Name: g.Name})
	}
	for _, s := range raw.Seasons {
		out.SeasonNumbers = append(out.SeasonNumbers, s.SeasonNumber)
	}
	return out, nil
}

func (c *TMDBClient) fetchSeriesRaw(ctx context.Context, tmdbID int64, lang, appendResp string) (*tmdbSeriesRaw, error) {
	params := url.Values{}
	params.Set("language", lang)
	if appendResp != "" {
		params.Set("append_to_response", appendResp)
	}
	var raw tmdbSeriesRaw
	if err := c.getJSON(ctx, fmt.Sprintf("/tv/%d", tmdbID), params, &raw); err != nil {
		return nil, err
	}
	return &raw, nil
}

type tmdbSeasonRaw struct {
	ID           int64  `json:"id"`
	SeasonNumber int    `json:"season_number"`
	Name         string `json:"name"`
	Overview     string `json:"overview"`
	AirDate      string `json:"air_date"`
	PosterPath   string `json:"poster_path"`
	Episodes     []struct {
		ID            int64   `json:"id"`
		SeasonNumber  int     `json:"season_number"`
		EpisodeNumber int     `json:"episode_number"`
		Name          string  `json:"name"`
		Overview      string  `json:"overview"`
		AirDate       string  `json:"air_date"`
		Runtime       int     `json:"runtime"`
		VoteAverage   float64 `json:"vote_average"`
		StillPath     string  `json:"still_path"`
	} `json:"episodes"`
}

// GetSeason fetches season & episode details with primary -> fallback language merge.
func (c *TMDBClient) GetSeason(ctx context.Context, seriesTMDBID int64, seasonNum int) (*SeasonDetails, error) {
	c.mu.RLock()
	primary, fallback := c.cfg.PrimaryLang, c.cfg.FallbackLang
	c.mu.RUnlock()

	raw, err := c.fetchSeasonRaw(ctx, seriesTMDBID, seasonNum, primary)
	if err != nil {
		return nil, err
	}

	needsFallback := raw.Name == "" || raw.Overview == ""
	if !needsFallback {
		for _, ep := range raw.Episodes {
			if ep.Name == "" || ep.Overview == "" {
				needsFallback = true
				break
			}
		}
	}

	var fbByEp map[int]struct {
		Name     string
		Overview string
	}
	if needsFallback && fallback != "" && fallback != primary {
		if fb, err := c.fetchSeasonRaw(ctx, seriesTMDBID, seasonNum, fallback); err == nil {
			if raw.Name == "" {
				raw.Name = fb.Name
			}
			if raw.Overview == "" {
				raw.Overview = fb.Overview
			}
			if raw.PosterPath == "" {
				raw.PosterPath = fb.PosterPath
			}
			fbByEp = make(map[int]struct {
				Name     string
				Overview string
			}, len(fb.Episodes))
			for _, ep := range fb.Episodes {
				fbByEp[ep.EpisodeNumber] = struct {
					Name     string
					Overview string
				}{Name: ep.Name, Overview: ep.Overview}
			}
		}
	}

	out := &SeasonDetails{
		TMDBID:       raw.ID,
		SeasonNumber: raw.SeasonNumber,
		Title:        raw.Name,
		Overview:     raw.Overview,
		AirDate:      raw.AirDate,
		PosterPath:   raw.PosterPath,
		Episodes:     make([]EpisodeDetails, 0, len(raw.Episodes)),
	}
	for _, ep := range raw.Episodes {
		title := ep.Name
		overview := ep.Overview
		if fb, ok := fbByEp[ep.EpisodeNumber]; ok {
			if title == "" {
				title = fb.Name
			}
			if overview == "" {
				overview = fb.Overview
			}
		}
		out.Episodes = append(out.Episodes, EpisodeDetails{
			TMDBID:        ep.ID,
			SeasonNumber:  ep.SeasonNumber,
			EpisodeNumber: ep.EpisodeNumber,
			Title:         title,
			Overview:      overview,
			AirDate:       ep.AirDate,
			RuntimeSec:    ep.Runtime * 60,
			Rating:        ep.VoteAverage,
			StillPath:     ep.StillPath,
		})
	}
	return out, nil
}

func (c *TMDBClient) fetchSeasonRaw(ctx context.Context, seriesTMDBID int64, seasonNum int, lang string) (*tmdbSeasonRaw, error) {
	params := url.Values{}
	params.Set("language", lang)
	var raw tmdbSeasonRaw
	if err := c.getJSON(ctx, fmt.Sprintf("/tv/%d/season/%d", seriesTMDBID, seasonNum), params, &raw); err != nil {
		return nil, err
	}
	return &raw, nil
}

// PersonDetails holds merged zh-CN -> en-US TMDB person metadata.
type PersonDetails struct {
	TMDBPersonID int64
	Name         string
	Biography    string
	Birthday     string
	PlaceOfBirth string
	ProfilePath  string
}

type tmdbPersonRaw struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	Biography    string `json:"biography"`
	Birthday     string `json:"birthday"`
	PlaceOfBirth string `json:"place_of_birth"`
	ProfilePath  string `json:"profile_path"`
}

// GetPerson fetches full TMDB person details with primary -> fallback language merge.
func (c *TMDBClient) GetPerson(ctx context.Context, tmdbPersonID int64) (*PersonDetails, error) {
	c.mu.RLock()
	primary, fallback := c.cfg.PrimaryLang, c.cfg.FallbackLang
	c.mu.RUnlock()

	raw, err := c.fetchPersonRaw(ctx, tmdbPersonID, primary)
	if err != nil {
		return nil, err
	}
	if fallback != "" && fallback != primary && (raw.Biography == "" || raw.Name == "" || raw.PlaceOfBirth == "") {
		if fb, err := c.fetchPersonRaw(ctx, tmdbPersonID, fallback); err == nil {
			if raw.Name == "" {
				raw.Name = fb.Name
			}
			if raw.Biography == "" {
				raw.Biography = fb.Biography
			}
			if raw.Birthday == "" {
				raw.Birthday = fb.Birthday
			}
			if raw.PlaceOfBirth == "" {
				raw.PlaceOfBirth = fb.PlaceOfBirth
			}
			if raw.ProfilePath == "" {
				raw.ProfilePath = fb.ProfilePath
			}
		}
	}

	return &PersonDetails{
		TMDBPersonID: raw.ID,
		Name:         raw.Name,
		Biography:    raw.Biography,
		Birthday:     raw.Birthday,
		PlaceOfBirth: raw.PlaceOfBirth,
		ProfilePath:  raw.ProfilePath,
	}, nil
}

func (c *TMDBClient) fetchPersonRaw(ctx context.Context, tmdbPersonID int64, lang string) (*tmdbPersonRaw, error) {
	params := url.Values{}
	params.Set("language", lang)
	var raw tmdbPersonRaw
	if err := c.getJSON(ctx, fmt.Sprintf("/person/%d", tmdbPersonID), params, &raw); err != nil {
		return nil, err
	}
	return &raw, nil
}

func (c *TMDBClient) getJSON(ctx context.Context, endpoint string, params url.Values, dst any) error {
	c.mu.RLock()
	apiKey := strings.TrimSpace(c.cfg.APIKey)
	baseURL := c.cfg.APIBaseURL
	hc := c.httpClient
	c.mu.RUnlock()

	if apiKey == "" {
		return ErrNoAPIKey
	}
	if err := c.waitRateLimit(ctx); err != nil {
		return err
	}

	isBearer := len(apiKey) > 64 || strings.Count(apiKey, ".") >= 2
	if !isBearer {
		params.Set("api_key", apiKey)
	}

	reqURL := fmt.Sprintf("%s%s?%s", baseURL, endpoint, params.Encode())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if isBearer {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}

	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("tmdb request %s: %w", endpoint, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("tmdb %s status %d: %s", endpoint, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return json.NewDecoder(resp.Body).Decode(dst)
}

func (c *TMDBClient) waitRateLimit(ctx context.Context) error {
	c.rateMu.Lock()
	now := time.Now()
	wait := time.Duration(0)
	if now.Before(c.nextAllowed) {
		wait = c.nextAllowed.Sub(now)
	}
	c.nextAllowed = now.Add(wait).Add(c.minInterval)
	c.rateMu.Unlock()

	if wait <= 0 {
		return nil
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// BuildHTTPClient creates an HTTP client supporting HTTP(S) and SOCKS5 proxies.
func BuildHTTPClient(proxyRaw string, timeout time.Duration) (*http.Client, error) {
	transport := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
	}

	trimmed := strings.TrimSpace(proxyRaw)
	if trimmed != "" {
		u, err := url.Parse(trimmed)
		if err != nil {
			return nil, fmt.Errorf("解析代理地址失败：%w", err)
		}
		switch strings.ToLower(u.Scheme) {
		case "http", "https":
			transport.Proxy = http.ProxyURL(u)
		case "socks5", "socks5h":
			var auth *proxy.Auth
			if u.User != nil {
				pw, _ := u.User.Password()
				auth = &proxy.Auth{User: u.User.Username(), Password: pw}
			}
			dialer, err := proxy.SOCKS5("tcp", u.Host, auth, proxy.Direct)
			if err != nil {
				return nil, fmt.Errorf("初始化 SOCKS5 代理失败：%w", err)
			}
			transport.Proxy = nil
			transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
				return dialer.Dial(network, addr)
			}
		default:
			return nil, fmt.Errorf("不支持的代理协议 %q", u.Scheme)
		}
	}

	return &http.Client{
		Transport: transport,
		Timeout:   timeout,
	}, nil
}

func normalizeCredits(raw tmdbCreditsRaw) []CreditInfo {
	var out []CreditInfo
	const maxCast = 20
	for i, c := range raw.Cast {
		if i >= maxCast {
			break
		}
		out = append(out, CreditInfo{
			TMDBPersonID:  c.ID,
			Name:          c.Name,
			OriginalName:  c.OriginalName,
			ProfilePath:   c.ProfilePath,
			CreditType:    "actor",
			CharacterName: c.Character,
			SortOrder:     c.Order,
		})
	}
	seenCrew := make(map[string]bool)
	for _, c := range raw.Crew {
		var cType string
		switch strings.ToLower(c.Job) {
		case "director":
			cType = "director"
		case "writer", "screenplay", "story":
			cType = "writer"
		default:
			continue
		}
		key := fmt.Sprintf("%s:%d", cType, c.ID)
		if seenCrew[key] {
			continue
		}
		seenCrew[key] = true
		out = append(out, CreditInfo{
			TMDBPersonID: c.ID,
			Name:         c.Name,
			OriginalName: c.OriginalName,
			ProfilePath:  c.ProfilePath,
			CreditType:   cType,
		})
	}
	return out
}

// NormalizeTMDBAPIBase ensures TMDB official hosts use /3 (v4 Read Access Tokens also authenticate against /3).
func NormalizeTMDBAPIBase(raw string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	if trimmed == "" {
		return DefaultTMDBAPIBase
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return trimmed
	}
	host := strings.ToLower(u.Hostname())
	if host == "api.themoviedb.org" || host == "api.tmdb.org" {
		if u.Path == "" || u.Path == "/" || u.Path == "/4" {
			u.Path = "/3"
			return strings.TrimRight(u.String(), "/")
		}
	}
	return trimmed
}

func extractYear(dateStr string) int {
	if len(dateStr) < 4 {
		return 0
	}
	y, err := strconv.Atoi(dateStr[:4])
	if err != nil {
		return 0
	}
	return y
}
