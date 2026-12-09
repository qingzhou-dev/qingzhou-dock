package server

import (
	"io"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	rateWindowBuckets = 5
	rateWindowSec     = 3
	activeStreamTTL   = 90 * time.Second
)

type rateBucket struct {
	sec   int64
	bytes uint64
}

// rateMeter computes smoothed bytes-per-second over a sliding multi-second window
// without requiring background ticker goroutines.
type rateMeter struct {
	mu        sync.Mutex
	startedAt time.Time
	buckets   [rateWindowBuckets]rateBucket
}

func newRateMeter(now time.Time) rateMeter {
	return rateMeter{startedAt: now}
}

func (m *rateMeter) Add(n uint64, now time.Time) {
	if n == 0 {
		return
	}
	sec := now.Unix()
	idx := ((sec % rateWindowBuckets) + rateWindowBuckets) % rateWindowBuckets

	m.mu.Lock()
	if m.buckets[idx].sec != sec {
		m.buckets[idx] = rateBucket{sec: sec, bytes: n}
	} else {
		m.buckets[idx].bytes += n
	}
	m.mu.Unlock()
}

func (m *rateMeter) Rate(now time.Time) float64 {
	sec := now.Unix()
	minSec := sec - rateWindowSec + 1

	m.mu.Lock()
	var total uint64
	for _, b := range m.buckets {
		if b.sec >= minSec && b.sec <= sec {
			total += b.bytes
		}
	}
	elapsed := now.Sub(m.startedAt).Seconds()
	m.mu.Unlock()

	if total == 0 {
		return 0
	}
	window := float64(rateWindowSec)
	if elapsed < 1.0 {
		window = 1.0
	} else if elapsed < window {
		window = elapsed
	}
	return float64(total) / window
}

// TrafficSnapshot summarizes real-time application HTTP and media streaming throughput.
type TrafficSnapshot struct {
	HTTPInBytes       uint64  `json:"http_in_bytes"`
	HTTPOutBytes      uint64  `json:"http_out_bytes"`
	HTTPInBps         float64 `json:"http_in_bps"`
	HTTPOutBps        float64 `json:"http_out_bps"`
	StreamOutBytes    uint64  `json:"stream_out_bytes"`
	StreamOutBps      float64 `json:"stream_out_bps"`
	ActiveStreamCount int     `json:"active_stream_count"`
	ActiveConnections int64   `json:"active_connections"`
}

// ActiveStream describes an active or recently active client playback session.
type ActiveStream struct {
	SessionKey        string    `json:"session_key"`
	UserID            int64     `json:"user_id"`
	Username          string    `json:"username"`
	ClientIP          string    `json:"client_ip"`
	UserAgent         string    `json:"user_agent"`
	MediaItemID       int64     `json:"media_item_id"`
	Title             string    `json:"title"`
	OriginalTitle     string    `json:"original_title,omitempty"`
	ItemType          string    `json:"item_type,omitempty"`
	SeasonNumber      int       `json:"season_number,omitempty"`
	EpisodeNumber     int       `json:"episode_number,omitempty"`
	SourceID          int64     `json:"source_id"`
	RelPath           string    `json:"rel_path"`
	Resolution        string    `json:"resolution,omitempty"`
	VideoCodec        string    `json:"video_codec,omitempty"`
	FileSize          int64     `json:"file_size,omitempty"`
	PositionSec       int       `json:"position_sec"`
	DurationSec       int       `json:"duration_sec"`
	BytesSent         uint64    `json:"bytes_sent"`
	CurrentBps        float64   `json:"current_bps"`
	ActiveConnections int       `json:"active_connections"`
	Status            string    `json:"status"`
	StartedAt         time.Time `json:"started_at"`
	LastActiveAt      time.Time `json:"last_active_at"`
}

// StreamSessionInfo carries metadata used to open or update a playback session.
type StreamSessionInfo struct {
	UserID        int64
	Username      string
	ClientIP      string
	UserAgent     string
	MediaItemID   int64
	Title         string
	OriginalTitle string
	ItemType      string
	SeasonNumber  int
	EpisodeNumber int
	SourceID      int64
	RelPath       string
	Resolution    string
	VideoCodec    string
	FileSize      int64
	DurationSec   int
}

type sessionEntry struct {
	info              StreamSessionInfo
	positionSec       int
	durationSec       int
	bytesSent         uint64
	activeConnections int
	startedAt         time.Time
	lastActiveAt      time.Time
	rate              rateMeter
}

// TrafficTracker records application inbound/outbound traffic and active playback sessions.
type TrafficTracker struct {
	httpInBytes    atomic.Uint64
	httpOutBytes   atomic.Uint64
	streamOutBytes atomic.Uint64
	activeConns    atomic.Int64

	httpInMeter    rateMeter
	httpOutMeter   rateMeter
	streamOutMeter rateMeter

	mu       sync.Mutex
	sessions map[string]*sessionEntry
}

// NewTrafficTracker initializes an empty TrafficTracker.
func NewTrafficTracker() *TrafficTracker {
	now := time.Now()
	t := &TrafficTracker{
		httpInMeter:    newRateMeter(now),
		httpOutMeter:   newRateMeter(now),
		streamOutMeter: newRateMeter(now),
		sessions:       make(map[string]*sessionEntry),
	}
	go t.cleanupLoop()
	return t
}

// cleanupLoop periodically removes expired stream sessions to prevent unbounded map growth.
func (t *TrafficTracker) cleanupLoop() {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for range ticker.C {
		now := time.Now()
		t.mu.Lock()
		for key, entry := range t.sessions {
			if entry.activeConnections == 0 && now.Sub(entry.lastActiveAt) > activeStreamTTL {
				delete(t.sessions, key)
			}
		}
		t.mu.Unlock()
	}
}

func makeSessionKey(userID, mediaItemID int64, clientIP string) string {
	ip := strings.TrimSpace(clientIP)
	if ip == "" {
		ip = "unknown"
	}
	return strings.Join([]string{itoa64(userID), itoa64(mediaItemID), ip}, ":")
}

func itoa64(v int64) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

func extractClientIP(r *http.Request) string {
	addr := strings.TrimSpace(r.RemoteAddr)
	if addr == "" {
		return ""
	}
	if host, _, err := net.SplitHostPort(addr); err == nil {
		return host
	}
	return addr
}

// Middleware wraps HTTP request bodies and response writers to meter total ingress/egress bytes.
func (t *TrafficTracker) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body != nil && r.Body != http.NoBody {
			r.Body = &countingReadCloser{
				ReadCloser: r.Body,
				onRead:     t.recordHTTPIn,
			}
		}
		cw := &countingResponseWriter{
			ResponseWriter: w,
			onWrite:        t.recordHTTPOut,
		}
		next.ServeHTTP(cw, r)
	})
}

func (t *TrafficTracker) recordHTTPIn(n uint64) {
	if n == 0 {
		return
	}
	t.httpInBytes.Add(n)
	t.httpInMeter.Add(n, time.Now())
}

func (t *TrafficTracker) recordHTTPOut(n uint64) {
	if n == 0 {
		return
	}
	t.httpOutBytes.Add(n)
	t.httpOutMeter.Add(n, time.Now())
}

// BeginStream marks a media streaming connection as active and returns its session key.
func (t *TrafficTracker) BeginStream(info StreamSessionInfo) string {
	now := time.Now()
	key := makeSessionKey(info.UserID, info.MediaItemID, info.ClientIP)

	t.mu.Lock()
	entry := t.ensureSessionLocked(key, info, now)
	entry.activeConnections++
	entry.lastActiveAt = now
	t.mu.Unlock()

	t.activeConns.Add(1)
	return key
}

// RecordStreamBytes counts media stream bytes served for the given session key.
func (t *TrafficTracker) RecordStreamBytes(sessionKey string, n uint64) {
	if n == 0 {
		return
	}
	now := time.Now()
	t.streamOutBytes.Add(n)
	t.streamOutMeter.Add(n, now)

	if sessionKey == "" {
		return
	}
	t.mu.Lock()
	if entry, ok := t.sessions[sessionKey]; ok {
		entry.bytesSent += n
		entry.lastActiveAt = now
		entry.rate.Add(n, now)
	}
	t.mu.Unlock()
}

// EndStream decrements the active connection count for an HTTP stream request.
func (t *TrafficTracker) EndStream(sessionKey string) {
	now := time.Now()
	t.activeConns.Add(-1)
	if sessionKey == "" {
		return
	}
	t.mu.Lock()
	if entry, ok := t.sessions[sessionKey]; ok {
		if entry.activeConnections > 0 {
			entry.activeConnections--
		}
		entry.lastActiveAt = now
	}
	t.mu.Unlock()
}

// UpdateProgress refreshes playback position and duration for an active or newly reported session.
func (t *TrafficTracker) UpdateProgress(info StreamSessionInfo, positionSec, durationSec int) {
	now := time.Now()
	key := makeSessionKey(info.UserID, info.MediaItemID, info.ClientIP)

	t.mu.Lock()
	entry, ok := t.sessions[key]
	if !ok {
		// Fall back to updating a matching user+item session even if client IP changed.
		for _, candidate := range t.sessions {
			if candidate.info.UserID == info.UserID && candidate.info.MediaItemID == info.MediaItemID {
				entry = candidate
				ok = true
				break
			}
		}
	}
	if !ok {
		entry = t.ensureSessionLocked(key, info, now)
	} else {
		mergeSessionInfo(&entry.info, info)
	}
	if positionSec >= 0 {
		entry.positionSec = positionSec
	}
	if durationSec > 0 {
		entry.durationSec = durationSec
	}
	entry.lastActiveAt = now
	t.mu.Unlock()
}

func (t *TrafficTracker) ensureSessionLocked(key string, info StreamSessionInfo, now time.Time) *sessionEntry {
	if existing, ok := t.sessions[key]; ok {
		mergeSessionInfo(&existing.info, info)
		if existing.durationSec == 0 && info.DurationSec > 0 {
			existing.durationSec = info.DurationSec
		}
		return existing
	}
	entry := &sessionEntry{
		info:         info,
		durationSec:  info.DurationSec,
		startedAt:    now,
		lastActiveAt: now,
		rate:         newRateMeter(now),
	}
	t.sessions[key] = entry
	return entry
}

func mergeSessionInfo(dst *StreamSessionInfo, src StreamSessionInfo) {
	if src.Username != "" {
		dst.Username = src.Username
	}
	if src.ClientIP != "" {
		dst.ClientIP = src.ClientIP
	}
	if src.UserAgent != "" {
		dst.UserAgent = src.UserAgent
	}
	if src.Title != "" {
		dst.Title = src.Title
	}
	if src.OriginalTitle != "" {
		dst.OriginalTitle = src.OriginalTitle
	}
	if src.ItemType != "" {
		dst.ItemType = src.ItemType
	}
	if src.SeasonNumber > 0 {
		dst.SeasonNumber = src.SeasonNumber
	}
	if src.EpisodeNumber > 0 {
		dst.EpisodeNumber = src.EpisodeNumber
	}
	if src.SourceID > 0 {
		dst.SourceID = src.SourceID
	}
	if src.RelPath != "" {
		dst.RelPath = src.RelPath
	}
	if src.Resolution != "" {
		dst.Resolution = src.Resolution
	}
	if src.VideoCodec != "" {
		dst.VideoCodec = src.VideoCodec
	}
	if src.FileSize > 0 {
		dst.FileSize = src.FileSize
	}
	if src.DurationSec > 0 {
		dst.DurationSec = src.DurationSec
	}
}

// Snapshot returns current application throughput metrics and active playback sessions.
func (t *TrafficTracker) Snapshot() (TrafficSnapshot, []ActiveStream) {
	now := time.Now()
	streams := make([]ActiveStream, 0)

	t.mu.Lock()
	for key, entry := range t.sessions {
		if entry.activeConnections == 0 && now.Sub(entry.lastActiveAt) > activeStreamTTL {
			delete(t.sessions, key)
			continue
		}
		status := "playing"
		if entry.activeConnections > 0 || now.Sub(entry.lastActiveAt) <= 5*time.Second {
			status = "streaming"
		}
		streams = append(streams, ActiveStream{
			SessionKey:        key,
			UserID:            entry.info.UserID,
			Username:          entry.info.Username,
			ClientIP:          entry.info.ClientIP,
			UserAgent:         entry.info.UserAgent,
			MediaItemID:       entry.info.MediaItemID,
			Title:             entry.info.Title,
			OriginalTitle:     entry.info.OriginalTitle,
			ItemType:          entry.info.ItemType,
			SeasonNumber:      entry.info.SeasonNumber,
			EpisodeNumber:     entry.info.EpisodeNumber,
			SourceID:          entry.info.SourceID,
			RelPath:           entry.info.RelPath,
			Resolution:        entry.info.Resolution,
			VideoCodec:        entry.info.VideoCodec,
			FileSize:          entry.info.FileSize,
			PositionSec:       entry.positionSec,
			DurationSec:       entry.durationSec,
			BytesSent:         entry.bytesSent,
			CurrentBps:        entry.rate.Rate(now),
			ActiveConnections: entry.activeConnections,
			Status:            status,
			StartedAt:         entry.startedAt,
			LastActiveAt:      entry.lastActiveAt,
		})
	}
	t.mu.Unlock()

	sort.Slice(streams, func(i, j int) bool {
		if streams[i].ActiveConnections != streams[j].ActiveConnections {
			return streams[i].ActiveConnections > streams[j].ActiveConnections
		}
		return streams[i].LastActiveAt.After(streams[j].LastActiveAt)
	})

	conns := t.activeConns.Load()
	if conns < 0 {
		conns = 0
	}

	snap := TrafficSnapshot{
		HTTPInBytes:       t.httpInBytes.Load(),
		HTTPOutBytes:      t.httpOutBytes.Load(),
		HTTPInBps:         t.httpInMeter.Rate(now),
		HTTPOutBps:        t.httpOutMeter.Rate(now),
		StreamOutBytes:    t.streamOutBytes.Load(),
		StreamOutBps:      t.streamOutMeter.Rate(now),
		ActiveStreamCount: len(streams),
		ActiveConnections: conns,
	}
	return snap, streams
}

type countingReadCloser struct {
	io.ReadCloser
	onRead func(uint64)
}

func (c *countingReadCloser) Read(p []byte) (int, error) {
	n, err := c.ReadCloser.Read(p)
	if n > 0 && c.onRead != nil {
		c.onRead(uint64(n))
	}
	return n, err
}

// countingResponseWriter intentionally omits io.ReaderFrom so http.ServeContent routes
// payload bytes through Write, guaranteeing accurate byte and bitrate accounting while
// preserving http.Flusher and ResponseWriter Unwrap for SSE and http.ResponseController.
type countingResponseWriter struct {
	http.ResponseWriter
	onWrite func(uint64)
}

func (w *countingResponseWriter) Write(p []byte) (int, error) {
	n, err := w.ResponseWriter.Write(p)
	if n > 0 && w.onWrite != nil {
		w.onWrite(uint64(n))
	}
	return n, err
}

func (w *countingResponseWriter) Flush() {
	if fl, ok := w.ResponseWriter.(http.Flusher); ok {
		fl.Flush()
	}
}

func (w *countingResponseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}
