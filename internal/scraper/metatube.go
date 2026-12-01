package scraper

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"log"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/metatube-community/metatube-sdk-go/collection/sets"
	"github.com/metatube-community/metatube-sdk-go/collection/slices"
	"github.com/metatube-community/metatube-sdk-go/common/comparer"
	"github.com/metatube-community/metatube-sdk-go/common/number"
	"github.com/metatube-community/metatube-sdk-go/database"
	"github.com/metatube-community/metatube-sdk-go/engine"
	"github.com/metatube-community/metatube-sdk-go/engine/providerid"
	mtmodel "github.com/metatube-community/metatube-sdk-go/model"
	mtprovider "github.com/metatube-community/metatube-sdk-go/provider"
	"gorm.io/datatypes"
)

const maxMetaTubeLogs = 500

var ErrMetaTubeDisabled = errors.New("MetaTube 刮削引擎未启用")

// MetaTubeConfig configures the embedded metatube-sdk-go engine.
type MetaTubeConfig struct {
	Enabled        bool
	ProxyURL       string
	RequestTimeout time.Duration
}

// MetaTubeLogEntry records a single MetaTube engine/provider execution log event.
type MetaTubeLogEntry struct {
	ID         int64     `json:"id"`
	Time       time.Time `json:"time"`
	Level      string    `json:"level"` // "info", "warn", "error"
	Action     string    `json:"action"`
	Target     string    `json:"target"`
	Provider   string    `json:"provider"`
	DurationMs int64     `json:"duration_ms"`
	Message    string    `json:"message"`
}

// MetaTubeTestProviderStatus reports per-provider connectivity and latency for a test query.
type MetaTubeTestProviderStatus struct {
	Provider   string `json:"provider"`
	Status     string `json:"status"` // "hit", "miss", "error"
	Hits       int    `json:"hits"`
	DurationMs int64  `json:"duration_ms"`
	Error      string `json:"error,omitempty"`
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

// MetaTubeClient wraps an embedded metatube-sdk-go Engine with structured diagnostic logs.
type MetaTubeClient struct {
	mu  sync.RWMutex
	cfg MetaTubeConfig
	eng *engine.Engine

	logMu     sync.Mutex
	logs      []MetaTubeLogEntry
	nextLogID int64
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
			c.appendLog("error", "config", "", "", 0, fmt.Sprintf("代理地址格式无效: %s", cfg.ProxyURL))
			return fmt.Errorf("invalid metatube proxy url %q", cfg.ProxyURL)
		}
		switch strings.ToLower(u.Scheme) {
		case "http", "https", "socks5", "socks5h":
		default:
			c.appendLog("error", "config", "", "", 0, fmt.Sprintf("不支持的代理协议: %s", u.Scheme))
			return fmt.Errorf("unsupported metatube proxy scheme %q", u.Scheme)
		}
	}

	c.mu.Lock()
	needReset := c.eng != nil && (c.cfg.ProxyURL != cfg.ProxyURL || c.cfg.RequestTimeout != cfg.RequestTimeout)
	changed := c.cfg.Enabled != cfg.Enabled || c.cfg.ProxyURL != cfg.ProxyURL || c.cfg.RequestTimeout != cfg.RequestTimeout
	c.cfg = cfg
	if needReset || !cfg.Enabled {
		c.eng = nil
	}
	c.mu.Unlock()

	if changed {
		c.appendLog("info", "config", "", "", 0, fmt.Sprintf("更新配置: enabled=%v, proxy=%s, timeout=%s", cfg.Enabled, maskProxyForLog(cfg.ProxyURL), cfg.RequestTimeout))
	}
	return nil
}

// Enabled reports whether automatic MetaTube scraping is enabled.
func (c *MetaTubeClient) Enabled() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.cfg.Enabled
}

// StatusInfo returns current MetaTube runtime state without forcing engine initialization unless already active.
func (c *MetaTubeClient) StatusInfo() (enabled bool, proxyMasked string, providers []string) {
	c.mu.RLock()
	enabled = c.cfg.Enabled
	proxyMasked = maskProxyForLog(c.cfg.ProxyURL)
	eng := c.eng
	c.mu.RUnlock()

	if eng != nil {
		for name := range eng.GetMovieProviders() {
			providers = append(providers, name)
		}
		sort.Strings(providers)
	}
	return enabled, proxyMasked, providers
}

// ListLogs returns captured MetaTube diagnostic logs ordered newest-first.
func (c *MetaTubeClient) ListLogs(limit int, levelFilter string) []MetaTubeLogEntry {
	if limit <= 0 || limit > maxMetaTubeLogs {
		limit = 200
	}
	levelFilter = strings.ToLower(strings.TrimSpace(levelFilter))

	c.logMu.Lock()
	defer c.logMu.Unlock()

	out := make([]MetaTubeLogEntry, 0, minInt(limit, len(c.logs)))
	for i := len(c.logs) - 1; i >= 0; i-- {
		entry := c.logs[i]
		if levelFilter != "" {
			if levelFilter == "warn_error" {
				if entry.Level != "warn" && entry.Level != "error" {
					continue
				}
			} else if entry.Level != levelFilter {
				continue
			}
		}
		out = append(out, entry)
		if len(out) >= limit {
			break
		}
	}
	return out
}

// ClearLogs clears the in-memory MetaTube diagnostic log ring buffer.
func (c *MetaTubeClient) ClearLogs() {
	c.logMu.Lock()
	c.logs = nil
	c.logMu.Unlock()
}

func (c *MetaTubeClient) appendLog(level, action, target, provider string, dur time.Duration, msg string) {
	c.logMu.Lock()
	c.nextLogID++
	entry := MetaTubeLogEntry{
		ID:         c.nextLogID,
		Time:       time.Now().UTC(),
		Level:      level,
		Action:     action,
		Target:     target,
		Provider:   provider,
		DurationMs: dur.Milliseconds(),
		Message:    msg,
	}
	c.logs = append(c.logs, entry)
	if len(c.logs) > maxMetaTubeLogs {
		c.logs = c.logs[len(c.logs)-maxMetaTubeLogs:]
	}
	c.logMu.Unlock()

	if level == "error" || level == "warn" {
		log.Printf("[metatube:%s] action=%s target=%q provider=%q (%dms): %s", level, action, target, provider, dur.Milliseconds(), msg)
	}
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

	started := time.Now()
	db, err := database.Open(&database.Config{
		DSN:                  "",
		DisableAutomaticPing: true,
	})
	if err != nil {
		c.appendLog("error", "init", "", "", time.Since(started), fmt.Sprintf("初始化内存数据库失败: %v", err))
		return nil, fmt.Errorf("init metatube memory db: %w", err)
	}
	newEng := engine.New(db, engine.WithRequestTimeout(cfg.RequestTimeout))
	_ = newEng.DBAutoMigrate(true)

	if cfg.ProxyURL != "" {
		for _, p := range newEng.GetMovieProviders() {
			if ps, ok := p.(mtprovider.ProxySetter); ok {
				if err := ps.SetProxy(cfg.ProxyURL); err != nil {
					c.appendLog("error", "init", "", p.Name(), time.Since(started), fmt.Sprintf("设置代理失败: %v", err))
					return nil, fmt.Errorf("set proxy on movie provider %s: %w", p.Name(), err)
				}
			}
		}
		for _, p := range newEng.GetActorProviders() {
			if ps, ok := p.(mtprovider.ProxySetter); ok {
				if err := ps.SetProxy(cfg.ProxyURL); err != nil {
					c.appendLog("error", "init", "", p.Name(), time.Since(started), fmt.Sprintf("设置演员数据源代理失败: %v", err))
					return nil, fmt.Errorf("set proxy on actor provider %s: %w", p.Name(), err)
				}
			}
		}
	}

	c.eng = newEng
	c.appendLog("info", "init", "", "", time.Since(started), fmt.Sprintf("引擎初始化完成: %d 个影视源, %d 个演员源, proxy=%s", len(newEng.GetMovieProviders()), len(newEng.GetActorProviders()), maskProxyForLog(cfg.ProxyURL)))
	return c.eng, nil
}

// SearchMovie queries all enabled embedded MetaTube providers for a catalog code or keyword.
func (c *MetaTubeClient) SearchMovie(ctx context.Context, keyword string) ([]MetaTubeSearchResult, error) {
	results, _, err := c.searchMovieWithTrace(ctx, keyword, "search")
	return results, err
}

// TestConnection executes a live diagnostic search across all MetaTube providers and returns per-provider status.
func (c *MetaTubeClient) TestConnection(ctx context.Context, keyword string) ([]MetaTubeSearchResult, []MetaTubeTestProviderStatus, error) {
	if strings.TrimSpace(keyword) == "" {
		keyword = "SONE-979"
	}
	return c.searchMovieWithTrace(ctx, keyword, "test")
}

func (c *MetaTubeClient) searchMovieWithTrace(ctx context.Context, keyword, action string) ([]MetaTubeSearchResult, []MetaTubeTestProviderStatus, error) {
	keyword = number.Trim(strings.TrimSpace(keyword))
	if keyword == "" {
		return nil, nil, nil
	}
	eng, err := c.getOrInitEngine()
	if err != nil {
		return nil, nil, err
	}

	started := time.Now()
	providers := eng.GetMovieProviders()
	type provResp struct {
		name  string
		items []*mtmodel.MovieSearchResult
		dur   time.Duration
		err   error
	}
	ch := make(chan provResp, len(providers))
	var wg sync.WaitGroup
	for name := range providers {
		wg.Add(1)
		go func(pName string) {
			defer wg.Done()
			pStart := time.Now()
			items, sErr := eng.SearchMovie(keyword, pName, false)
			ch <- provResp{name: pName, items: items, dur: time.Since(pStart), err: sErr}
		}(name)
	}
	go func() {
		wg.Wait()
		close(ch)
	}()

	var rawResults []*mtmodel.MovieSearchResult
	statuses := make([]MetaTubeTestProviderStatus, 0, len(providers))
	var hitProviders []string
	var errProviders []string

	collecting := true
	for collecting {
		select {
		case <-ctx.Done():
			c.appendLog("warn", action, keyword, "", time.Since(started), fmt.Sprintf("检索被取消或超时: %v", ctx.Err()))
			return nil, nil, ctx.Err()
		case r, ok := <-ch:
			if !ok {
				collecting = false
				break
			}
			st := MetaTubeTestProviderStatus{
				Provider:   r.name,
				DurationMs: r.dur.Milliseconds(),
			}
			if r.err != nil {
				if errors.Is(r.err, mtprovider.ErrInfoNotFound) ||
					errors.Is(r.err, mtprovider.ErrInvalidKeyword) ||
					errors.Is(r.err, mtprovider.ErrInvalidID) ||
					errors.Is(r.err, mtprovider.ErrInvalidURL) {
					st.Status = "miss"
				} else {
					st.Status = "error"
					st.Error = r.err.Error()
					errProviders = append(errProviders, fmt.Sprintf("%s: %s", r.name, r.err.Error()))
					c.appendLog("error", action, keyword, r.name, r.dur, r.err.Error())
				}
			} else if len(r.items) == 0 {
				st.Status = "miss"
			} else {
				st.Status = "hit"
				st.Hits = len(r.items)
				hitProviders = append(hitProviders, fmt.Sprintf("%s(%d)", r.name, len(r.items)))
				rawResults = append(rawResults, r.items...)
			}
			statuses = append(statuses, st)
		}
	}

	sort.Slice(statuses, func(i, j int) bool {
		if statuses[i].Hits != statuses[j].Hits {
			return statuses[i].Hits > statuses[j].Hits
		}
		if statuses[i].Status != statuses[j].Status {
			return statuses[i].Status < statuses[j].Status
		}
		return statuses[i].Provider < statuses[j].Provider
	})

	// Deduplicate and rank identically to metatube-sdk-go Engine.SearchMovieAll.
	msr := sets.NewOrderedSetWithHash(func(v *mtmodel.MovieSearchResult) string { return v.Provider + v.ID })
	msr.Add(rawResults...)
	deduped := msr.AsSlice()

	ps := new(slices.WeightedSlice[*mtmodel.MovieSearchResult, float64])
	for _, r := range deduped {
		if r == nil || !r.IsValid() {
			continue
		}
		prov, pErr := eng.GetMovieProviderByName(r.Provider)
		if pErr != nil {
			continue
		}
		priority := comparer.Compare(keyword, r.Number) * prov.Priority()
		ps.Append(r, priority)
	}
	ranked := ps.SortFunc(sort.Stable).Slice()

	out := make([]MetaTubeSearchResult, 0, len(ranked))
	for _, r := range ranked {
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

	totalDur := time.Since(started)
	sort.Strings(hitProviders)
	level := "info"
	if len(out) == 0 && len(errProviders) > 0 {
		level = "error"
	} else if len(out) == 0 {
		level = "warn"
	}
	summary := fmt.Sprintf("检索完成: 返回 %d 条", len(out))
	if len(hitProviders) > 0 {
		summary += " | 命中源: " + strings.Join(hitProviders, ", ")
	}
	if len(errProviders) > 0 {
		summary += fmt.Sprintf(" | 异常源 %d 个", len(errProviders))
	}
	c.appendLog(level, action, keyword, "", totalDur, summary)

	return out, statuses, nil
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

	started := time.Now()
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
		c.appendLog("warn", "detail", rawProviderID, pid.Provider, time.Since(started), fmt.Sprintf("拉取详情取消/超时: %v", ctx.Err()))
		return nil, ctx.Err()
	case res = <-ch:
	}
	if res.err != nil {
		c.appendLog("error", "detail", rawProviderID, pid.Provider, time.Since(started), res.err.Error())
		return nil, res.err
	}
	info := res.info
	c.appendLog("info", "detail", rawProviderID, pid.Provider, time.Since(started), fmt.Sprintf("获取详情成功: %s (演员 %d 位, 分类 %d 个)", info.Title, len(info.Actors), len(info.Genres)))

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
	started := time.Now()
	data, err := runImageToJPEG(ctx, func() (image.Image, error) {
		return eng.GetMoviePrimaryImage(pid, -1, -1)
	})
	if err != nil {
		c.appendLog("warn", "image", rawProviderID, pid.Provider, time.Since(started), fmt.Sprintf("竖版封面裁剪下载失败: %v", err))
		return nil, err
	}
	return data, nil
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
	started := time.Now()
	data, err := runImageToJPEG(ctx, func() (image.Image, error) {
		return eng.GetMovieBackdropImage(pid)
	})
	if err != nil {
		c.appendLog("warn", "image", rawProviderID, pid.Provider, time.Since(started), fmt.Sprintf("横版背景图下载失败: %v", err))
		return nil, err
	}
	return data, nil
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

	started := time.Now()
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
		if res.err != nil && !errors.Is(res.err, mtprovider.ErrInfoNotFound) {
			c.appendLog("warn", "actor", name, "", time.Since(started), fmt.Sprintf("演员检索失败: %v", res.err))
		}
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
	provName := ""
	if rawProviderID != "" {
		if pid, pErr := providerid.Parse(rawProviderID); pErr == nil {
			if mp, mErr := eng.GetMovieProviderByName(pid.Provider); mErr == nil {
				prov = mp
				provName = pid.Provider
			}
		}
	}

	started := time.Now()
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
		if r.err != nil {
			c.appendLog("warn", "image", rawURL, provName, time.Since(started), fmt.Sprintf("预览图代理拉取失败: %v", r.err))
		}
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

func maskProxyForLog(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "(直连)"
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "(invalid)"
	}
	if u.User != nil {
		u.User = url.User("***")
	}
	return u.String()
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
