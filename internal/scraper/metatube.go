package scraper

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/metatube-community/metatube-sdk-go/database"
	"github.com/metatube-community/metatube-sdk-go/engine"
	"github.com/metatube-community/metatube-sdk-go/engine/providerid"
	mtmodel "github.com/metatube-community/metatube-sdk-go/model"
	mtprovider "github.com/metatube-community/metatube-sdk-go/provider"
	"gorm.io/datatypes"
)

var ErrMetaTubeDisabled = errors.New("MetaTube 刮削引擎未启用")

// MetaTubeConfig configures the embedded metatube-sdk-go engine.
type MetaTubeConfig struct {
	Enabled        bool
	ProxyURL       string
	RequestTimeout time.Duration
}

// MetaTubeSearchResult represents a normalized JAV / catalog search candidate from MetaTube providers.
type MetaTubeSearchResult struct {
	ProviderID  string   `json:"provider_id"`
	Provider    string   `json:"provider"`
	ID          string   `json:"id"`
	Number      string   `json:"number"`
	Title       string   `json:"title"`
	ReleaseDate string   `json:"release_date"`
	Year        int      `json:"year"`
	CoverURL    string   `json:"cover_url"`
	ThumbURL    string   `json:"thumb_url"`
	Score       float64  `json:"score"`
	Actors      []string `json:"actors,omitempty"`
}

// MetaTubeMovieDetails holds detailed metadata fetched from a MetaTube provider.
type MetaTubeMovieDetails struct {
	ProviderID  string
	Number      string
	Title       string
	Summary     string
	ReleaseDate string
	Year        int
	RuntimeSec  int
	Score       float64
	Director    string
	Maker       string
	Label       string
	Series      string
	Actors      []string
	Genres      []string
	CoverURL    string
	ThumbURL    string
	Homepage    string
}

// MetaTubeActorDetails holds actor metadata from MetaTube providers.
type MetaTubeActorDetails struct {
	ProviderID string
	Name       string
	Summary    string
	Birthday   string
	Birthplace string
}

// MetaTubeClient wraps an embedded metatube-sdk-go Engine for single-binary JAV/adult catalog scraping.
type MetaTubeClient struct {
	mu  sync.RWMutex
	cfg MetaTubeConfig
	eng *engine.Engine
}

// NewMetaTubeClient initializes a MetaTubeClient (engine creation is deferred until first use).
func NewMetaTubeClient(cfg MetaTubeConfig) (*MetaTubeClient, error) {
	c := &MetaTubeClient{}
	if err := c.UpdateConfig(cfg); err != nil {
		return nil, err
	}
	return c, nil
}

// UpdateConfig validates proxy/timeout settings and resets the embedded engine when network config changes.
func (c *MetaTubeClient) UpdateConfig(cfg MetaTubeConfig) error {
	if cfg.RequestTimeout <= 0 {
		cfg.RequestTimeout = 30 * time.Second
	}
	cfg.ProxyURL = strings.TrimSpace(cfg.ProxyURL)
	if cfg.ProxyURL != "" {
		u, err := url.Parse(cfg.ProxyURL)
		if err != nil || u.Scheme == "" || u.Host == "" {
			return fmt.Errorf("invalid metatube proxy url %q", cfg.ProxyURL)
		}
		switch strings.ToLower(u.Scheme) {
		case "http", "https", "socks5", "socks5h":
		default:
			return fmt.Errorf("unsupported metatube proxy scheme %q", u.Scheme)
		}
	}

	c.mu.Lock()
	needReset := c.eng != nil && (c.cfg.ProxyURL != cfg.ProxyURL || c.cfg.RequestTimeout != cfg.RequestTimeout)
	c.cfg = cfg
	if needReset || !cfg.Enabled {
		c.eng = nil
	}
	c.mu.Unlock()
	return nil
}

// Enabled reports whether automatic MetaTube scraping is enabled.
func (c *MetaTubeClient) Enabled() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.cfg.Enabled
}

func (c *MetaTubeClient) getOrInitEngine() (*engine.Engine, error) {
	c.mu.RLock()
	eng := c.eng
	cfg := c.cfg
	c.mu.RUnlock()
	if eng != nil {
		return eng, nil
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.eng != nil {
		return c.eng, nil
	}
	cfg = c.cfg

	db, err := database.Open(&database.Config{
		DSN:                  "",
		DisableAutomaticPing: true,
	})
	if err != nil {
		return nil, fmt.Errorf("init metatube memory db: %w", err)
	}
	newEng := engine.New(db, engine.WithRequestTimeout(cfg.RequestTimeout))
	_ = newEng.DBAutoMigrate(true)

	if cfg.ProxyURL != "" {
		for _, p := range newEng.GetMovieProviders() {
			if ps, ok := p.(mtprovider.ProxySetter); ok {
				if err := ps.SetProxy(cfg.ProxyURL); err != nil {
					return nil, fmt.Errorf("set proxy on movie provider %s: %w", p.Name(), err)
				}
			}
		}
		for _, p := range newEng.GetActorProviders() {
			if ps, ok := p.(mtprovider.ProxySetter); ok {
				if err := ps.SetProxy(cfg.ProxyURL); err != nil {
					return nil, fmt.Errorf("set proxy on actor provider %s: %w", p.Name(), err)
				}
			}
		}
	}

	c.eng = newEng
	return c.eng, nil
}

// SearchMovie queries all enabled embedded MetaTube providers for a catalog code or keyword.
func (c *MetaTubeClient) SearchMovie(ctx context.Context, keyword string) ([]MetaTubeSearchResult, error) {
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return nil, nil
	}
	eng, err := c.getOrInitEngine()
	if err != nil {
		return nil, err
	}

	type result struct {
		items []*mtmodel.MovieSearchResult
		err   error
	}
	ch := make(chan result, 1)
	go func() {
		items, sErr := eng.SearchMovieAll(keyword, false)
		ch <- result{items: items, err: sErr}
	}()

	var res result
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case res = <-ch:
	}
	if res.err != nil {
		return nil, res.err
	}

	out := make([]MetaTubeSearchResult, 0, len(res.items))
	for _, r := range res.items {
		if r == nil || !r.IsValid() {
			continue
		}
		pid, pErr := providerid.New(r.Provider, r.ID)
		if pErr != nil {
			continue
		}
		relDate := formatMTDate(r.ReleaseDate)
		out = append(out, MetaTubeSearchResult{
			ProviderID:  pid.String(),
			Provider:    r.Provider,
			ID:          r.ID,
			Number:      r.Number,
			Title:       r.Title,
			ReleaseDate: relDate,
			Year:        extractYear(relDate),
			CoverURL:    r.CoverURL,
			ThumbURL:    r.ThumbURL,
			Score:       r.Score,
			Actors:      []string(r.Actors),
		})
	}
	return out, nil
}

// GetMovie fetches detailed movie metadata by MetaTube provider ID (e.g. "JavBus:SONE-979").
func (c *MetaTubeClient) GetMovie(ctx context.Context, rawProviderID string) (*MetaTubeMovieDetails, error) {
	pid, err := providerid.Parse(rawProviderID)
	if err != nil {
		return nil, err
	}
	eng, err := c.getOrInitEngine()
	if err != nil {
		return nil, err
	}

	type result struct {
		info *mtmodel.MovieInfo
		err  error
	}
	ch := make(chan result, 1)
	go func() {
		info, gErr := eng.GetMovieInfoByProviderID(pid, true)
		ch <- result{info: info, err: gErr}
	}()

	var res result
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case res = <-ch:
	}
	if res.err != nil {
		return nil, res.err
	}
	info := res.info
	relDate := formatMTDate(info.ReleaseDate)
	return &MetaTubeMovieDetails{
		ProviderID:  pid.String(),
		Number:      info.Number,
		Title:       info.Title,
		Summary:     info.Summary,
		ReleaseDate: relDate,
		Year:        extractYear(relDate),
		RuntimeSec:  info.Runtime * 60,
		Score:       info.Score,
		Director:    info.Director,
		Maker:       info.Maker,
		Label:       info.Label,
		Series:      info.Series,
		Actors:      []string(info.Actors),
		Genres:      []string(info.Genres),
		CoverURL:    info.CoverURL,
		ThumbURL:    info.ThumbURL,
		Homepage:    info.Homepage,
	}, nil
}

// GetMoviePrimaryPosterBytes downloads and crops the primary vertical poster (with face detection).
func (c *MetaTubeClient) GetMoviePrimaryPosterBytes(ctx context.Context, rawProviderID string) ([]byte, error) {
	pid, err := providerid.Parse(rawProviderID)
	if err != nil {
		return nil, err
	}
	eng, err := c.getOrInitEngine()
	if err != nil {
		return nil, err
	}
	return runImageToJPEG(ctx, func() (image.Image, error) {
		return eng.GetMoviePrimaryImage(pid, -1, -1)
	})
}

// GetMovieBackdropBytes downloads and crops the wide backdrop image.
func (c *MetaTubeClient) GetMovieBackdropBytes(ctx context.Context, rawProviderID string) ([]byte, error) {
	pid, err := providerid.Parse(rawProviderID)
	if err != nil {
		return nil, err
	}
	eng, err := c.getOrInitEngine()
	if err != nil {
		return nil, err
	}
	return runImageToJPEG(ctx, func() (image.Image, error) {
		return eng.GetMovieBackdropImage(pid)
	})
}

// LookupActorAvatarAndProfile searches MetaTube actor providers for an actor portrait and profile.
func (c *MetaTubeClient) LookupActorAvatarAndProfile(ctx context.Context, name string) (*MetaTubeActorDetails, []byte, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, nil, nil
	}
	eng, err := c.getOrInitEngine()
	if err != nil {
		return nil, nil, err
	}

	type searchRes struct {
		items []*mtmodel.ActorSearchResult
		err   error
	}
	ch := make(chan searchRes, 1)
	go func() {
		items, sErr := eng.SearchActorAll(name, false)
		ch <- searchRes{items: items, err: sErr}
	}()

	var res searchRes
	select {
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	case res = <-ch:
	}
	if res.err != nil || len(res.items) == 0 {
		return nil, nil, res.err
	}

	best := res.items[0]
	for _, r := range res.items {
		if r != nil && strings.EqualFold(strings.TrimSpace(r.Name), name) {
			best = r
			break
		}
	}
	if best == nil {
		return nil, nil, nil
	}
	pid, err := providerid.New(best.Provider, best.ID)
	if err != nil {
		return nil, nil, err
	}

	var details MetaTubeActorDetails
	details.ProviderID = pid.String()
	details.Name = best.Name

	type infoRes struct {
		info *mtmodel.ActorInfo
		img  image.Image
	}
	iCh := make(chan infoRes, 1)
	go func() {
		info, _ := eng.GetActorInfoByProviderID(pid, true)
		img, _ := eng.GetActorPrimaryImage(pid)
		iCh <- infoRes{info: info, img: img}
	}()
	var ir infoRes
	select {
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	case ir = <-iCh:
	}
	if ir.info != nil {
		details.Name = ir.info.Name
		details.Summary = ir.info.Summary
		details.Birthday = formatMTDate(ir.info.Birthday)
		details.Birthplace = ir.info.Nationality
	}
	var avatarBytes []byte
	if ir.img != nil {
		avatarBytes, _ = encodeJPEG(ir.img)
	}
	return &details, avatarBytes, nil
}

// FetchRawImage fetches raw image bytes via the matching MetaTube provider (with Referer & proxy).
func (c *MetaTubeClient) FetchRawImage(ctx context.Context, rawProviderID, rawURL string) ([]byte, string, error) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return nil, "", errors.New("image url is required")
	}
	eng, err := c.getOrInitEngine()
	if err != nil {
		return nil, "", err
	}

	var prov mtprovider.Provider
	if rawProviderID != "" {
		if pid, pErr := providerid.Parse(rawProviderID); pErr == nil {
			if mp, mErr := eng.GetMovieProviderByName(pid.Provider); mErr == nil {
				prov = mp
			}
		}
	}

	type fetchRes struct {
		data []byte
		ct   string
		err  error
	}
	ch := make(chan fetchRes, 1)
	go func() {
		resp, fErr := eng.Fetch(rawURL, prov)
		if fErr != nil {
			ch <- fetchRes{err: fErr}
			return
		}
		defer resp.Body.Close()
		data, rErr := io.ReadAll(io.LimitReader(resp.Body, 10<<20))
		ch <- fetchRes{data: data, ct: resp.Header.Get("Content-Type"), err: rErr}
	}()

	select {
	case <-ctx.Done():
		return nil, "", ctx.Err()
	case r := <-ch:
		return r.data, r.ct, r.err
	}
}

func runImageToJPEG(ctx context.Context, fn func() (image.Image, error)) ([]byte, error) {
	type res struct {
		img image.Image
		err error
	}
	ch := make(chan res, 1)
	go func() {
		img, err := fn()
		ch <- res{img: img, err: err}
	}()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case r := <-ch:
		if r.err != nil {
			return nil, r.err
		}
		if r.img == nil {
			return nil, errors.New("empty image")
		}
		return encodeJPEG(r.img)
	}
}

func encodeJPEG(img image.Image) ([]byte, error) {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func formatMTDate(d datatypes.Date) string {
	t := time.Time(d)
	if t.IsZero() {
		return ""
	}
	return t.Format("2006-01-02")
}
