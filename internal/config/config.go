package config

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Config holds bootstrap runtime configuration for the server.
// Dynamic platform settings (TMDB key, proxy, scan cron, etc.) are stored in SQLite system_settings.
type Config struct {
	Host          string
	Port          int
	DiscoveryPort int
	DataDir       string
	DBPath        string
	ImagesDir     string
	FFprobePath   string
	FFmpegPath    string
	JWTSecret     string
	LogLevel      string
	CORSOrigins   string // comma-separated list of allowed CORS origins; empty = same-origin only
}

// Load reads configuration from environment variables with sensible defaults.
func Load() (*Config, error) {
	host := getEnv("QINGZHOU_HOST", "0.0.0.0")
	port := getEnvInt("QINGZHOU_PORT", 8090)
	discoveryPort := 8091
	if raw := strings.TrimSpace(os.Getenv("QINGZHOU_DISCOVERY_PORT")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil {
			if n <= 0 {
				discoveryPort = -1
			} else {
				discoveryPort = n
			}
		}
	}
	dataDir := getEnv("QINGZHOU_DATA_DIR", "./data")
	absDataDir, err := filepath.Abs(dataDir)
	if err != nil {
		return nil, fmt.Errorf("resolve data dir: %w", err)
	}

	dbPath := getEnv("QINGZHOU_DB_PATH", filepath.Join(absDataDir, "qingzhou.db"))
	imagesDir := getEnv("QINGZHOU_IMAGES_DIR", filepath.Join(absDataDir, "images"))
	ffprobePath := getEnv("QINGZHOU_FFPROBE_PATH", "ffprobe")
	ffmpegPath := getEnv("QINGZHOU_FFMPEG_PATH", "ffmpeg")
	logLevel := strings.ToLower(getEnv("QINGZHOU_LOG_LEVEL", "info"))
	corsOrigins := getEnv("QINGZHOU_CORS_ORIGINS", "")

	if err := ensureDirs(absDataDir, imagesDir, filepath.Dir(dbPath)); err != nil {
		return nil, err
	}

	jwtSecret := os.Getenv("QINGZHOU_JWT_SECRET")
	if jwtSecret == "" {
		jwtSecret, err = loadOrCreateSecret(filepath.Join(absDataDir, ".jwt_secret"))
		if err != nil {
			return nil, fmt.Errorf("load jwt secret: %w", err)
		}
	}

	return &Config{
		Host:          host,
		Port:          port,
		DiscoveryPort: discoveryPort,
		DataDir:       absDataDir,
		DBPath:        dbPath,
		ImagesDir:     imagesDir,
		FFprobePath:   ffprobePath,
		FFmpegPath:    ffmpegPath,
		JWTSecret:     jwtSecret,
		LogLevel:      logLevel,
		CORSOrigins:   corsOrigins,
	}, nil
}

// Address returns the listen address in host:port form.
func (c *Config) Address() string {
	return fmt.Sprintf("%s:%d", c.Host, c.Port)
}

func ensureDirs(dirs ...string) error {
	for _, dir := range dirs {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("create dir %s: %w", dir, err)
		}
	}
	return nil
}

func loadOrCreateSecret(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err == nil {
		secret := strings.TrimSpace(string(data))
		if len(secret) >= 32 {
			return secret, nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}

	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	secret := hex.EncodeToString(buf)
	if err := os.WriteFile(path, []byte(secret), 0o600); err != nil {
		return "", err
	}
	return secret, nil
}

func getEnv(key, fallback string) string {
	if val := strings.TrimSpace(os.Getenv(key)); val != "" {
		return val
	}
	return fallback
}

func getEnvInt(key string, fallback int) int {
	val := strings.TrimSpace(os.Getenv(key))
	if val == "" {
		return fallback
	}
	n, err := strconv.Atoi(val)
	if err != nil || n <= 0 {
		return fallback
	}
	return n
}
