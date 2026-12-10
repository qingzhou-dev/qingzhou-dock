package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os/signal"
	"syscall"
	"time"

	"github.com/qingzhou-dev/qingzhou-dock/internal/config"
	"github.com/qingzhou-dev/qingzhou-dock/internal/discovery"
	"github.com/qingzhou-dev/qingzhou-dock/internal/downloader"
	"github.com/qingzhou-dev/qingzhou-dock/internal/image"
	"github.com/qingzhou-dev/qingzhou-dock/internal/probe"
	"github.com/qingzhou-dev/qingzhou-dock/internal/qbittorrent"
	"github.com/qingzhou-dev/qingzhou-dock/internal/repository"
	"github.com/qingzhou-dev/qingzhou-dock/internal/scraper"
	"github.com/qingzhou-dev/qingzhou-dock/internal/server"
	"github.com/qingzhou-dev/qingzhou-dock/internal/task"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("load config: %v", err)
	}

	db, err := repository.OpenSQLite(cfg.DBPath)
	if err != nil {
		log.Fatalf("open database: %v", err)
	}
	defer db.Close()

	store := repository.NewStore(db)
	tmdbClient, err := scraper.NewTMDBClient(scraper.TMDBConfig{})
	if err != nil {
		log.Fatalf("init tmdb client: %v", err)
	}
	mtClient, err := scraper.NewMetaTubeClient(scraper.MetaTubeConfig{Enabled: true})
	if err != nil {
		log.Fatalf("init metatube client: %v", err)
	}
	imgCache, err := imagecache.NewCache(cfg.ImagesDir)
	if err != nil {
		log.Fatalf("init image cache: %v", err)
	}

	prober := probe.NewFFProbe(cfg.FFprobePath)
	if !prober.Available() {
		log.Printf("warning: ffprobe binary (%q) not found in PATH; media stream probing will be skipped until configured", cfg.FFprobePath)
	}
	extractor := probe.NewFFmpeg(cfg.FFmpegPath)
	if !extractor.Available() {
		log.Printf("warning: ffmpeg binary (%q) not found in PATH; automatic video frame cover extraction will be skipped until configured", cfg.FFmpegPath)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	taskMgr := task.NewManager(store, tmdbClient, imgCache, prober, extractor)
	taskMgr.SetMetaTube(mtClient)
	taskMgr.Start(ctx)
	defer taskMgr.Stop()

	qbClient, err := qbittorrent.NewClient(qbittorrent.Config{})
	if err != nil {
		log.Fatalf("init qbittorrent client: %v", err)
	}
	dlMgr := downloader.NewManager(store, qbClient, taskMgr)
	dlMgr.Start(ctx)
	defer dlMgr.Stop()

	if _, err := taskMgr.StartWatcher(ctx); err != nil {
		log.Printf("warning: fsnotify watcher failed to start: %v", err)
	}

	srv := server.New(store, taskMgr, tmdbClient, imgCache, cfg.JWTSecret, cfg.DataDir)
	srv.SetMetaTube(mtClient)
	srv.SetDownloader(dlMgr)
	if cfg.DiscoveryPort > 0 {
		if dAddr, dErr := discovery.StartUDPResponder(ctx, cfg.DiscoveryPort, cfg.Port, func(c context.Context) bool {
			n, err := store.CountUsers(c)
			return err == nil && n == 0
		}); dErr != nil {
			log.Printf("warning: udp lan discovery failed to start on port %d: %v", cfg.DiscoveryPort, dErr)
		} else if dAddr != nil {
			log.Printf("udp lan discovery listening on %s", dAddr.String())
		}
	}
	httpSrv := &http.Server{
		Addr:              cfg.Address(),
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	go func() {
		log.Printf("qingzhou-dock listening on http://%s (data: %s)", cfg.Address(), cfg.DataDir)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("http server failed: %v", err)
		}
	}()

	<-ctx.Done()
	log.Println("shutting down qingzhou-dock...")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutdownCtx)
}
