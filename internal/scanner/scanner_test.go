package scanner

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/qingzhou-dev/qingzhou-dock/internal/model"
	"github.com/qingzhou-dev/qingzhou-dock/internal/storage"
)

func TestScanBDMVExtrasISOAndSubtitles(t *testing.T) {
	root := t.TempDir()
	mkFile := func(rel, content string) {
		full := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Regular movie + sample + trailer + external subtitles
	mkFile("Dune.2021/Dune.2021.2160p.mkv", "main-movie-data")
	mkFile("Dune.2021/Dune.2021.sample.mkv", "sample-data")
	mkFile("Dune.2021/Dune.2021-trailer.mp4", "trailer-data")
	mkFile("Dune.2021/Dune.2021.2160p.chs&eng.ass", "ass-sub")
	mkFile("Dune.2021/Subs/english.srt", "srt-sub")

	// 2. Blu-ray BDMV folder (must not emit STREAM/*.m2ts as individual sources)
	mkFile("Avatar.2009.BDMV/BDMV/index.bdmv", "idx")
	mkFile("Avatar.2009.BDMV/BDMV/PLAYLIST/00000.mpls", "mpls")
	mkFile("Avatar.2009.BDMV/BDMV/STREAM/00001.m2ts", "m2ts-stream-1")
	mkFile("Avatar.2009.BDMV/BDMV/STREAM/00002.m2ts", "m2ts-stream-2")

	// 3. ISO image
	mkFile("Interstellar.2014.iso", "iso-bytes")

	drv, err := storage.NewLocalDriver(root)
	if err != nil {
		t.Fatal(err)
	}

	sources, err := Scan(context.Background(), drv, []string{""})
	if err != nil {
		t.Fatalf("Scan failed: %v", err)
	}

	if len(sources) != 5 {
		t.Fatalf("expected 5 discovered sources (BDMV dir + ISO + main + sample + trailer), got %d: %+v", len(sources), sources)
	}

	byPath := make(map[string]DiscoveredSource)
	for _, s := range sources {
		byPath[s.RelPath] = s
	}

	bdmv := byPath["Avatar.2009.BDMV"]
	if bdmv.SourceType != model.SourceBDMV || len(bdmv.BDMVFiles) != 4 {
		t.Fatalf("unexpected BDMV source: %+v", bdmv)
	}
	if _, leaked := byPath["Avatar.2009.BDMV/BDMV/STREAM/00001.m2ts"]; leaked {
		t.Fatalf("BDMV internal m2ts should not be emitted as standalone source")
	}

	iso := byPath["Interstellar.2014.iso"]
	if iso.SourceType != model.SourceISO {
		t.Fatalf("expected ISO source type, got %q", iso.SourceType)
	}

	dune := byPath["Dune.2021/Dune.2021.2160p.mkv"]
	if dune.SourceRole != model.RoleMain || len(dune.ExternalSubtitles) != 2 {
		t.Fatalf("unexpected main movie or subtitles: %+v", dune)
	}
	if byPath["Dune.2021/Dune.2021.sample.mkv"].SourceRole != model.RoleSample {
		t.Fatalf("expected sample role")
	}
	if byPath["Dune.2021/Dune.2021-trailer.mp4"].SourceRole != model.RoleTrailer {
		t.Fatalf("expected trailer role")
	}
}

func TestSubtitleMatchingIsolationAndMetadata(t *testing.T) {
	root := t.TempDir()
	mkFile := func(rel, content string) {
		full := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Season folder with multiple episodes and per-episode subtitles inside Subs/
	mkFile("Show/S01/Show.S01E01.mkv", "ep1")
	mkFile("Show/S01/Show.S01E02.mkv", "ep2")
	mkFile("Show/S01/Subs/Show.S01E01.chs.default.ass", "ep1-chs")
	mkFile("Show/S01/Subs/Show.S01E02.eng.srt", "ep2-eng")
	mkFile("Show/S01/Subs/orphan_generic.srt", "should-not-attach-to-all")

	// Prefix collision guard & word-boundary language parsing & VobSub .idx/.sub dedupe
	mkFile("Movies/Movie.mp4", "movie-1")
	mkFile("Movies/Movie.script.watch.srt", "false-sc-tc-guard")
	mkFile("Movies/Movie.idx", "idx")
	mkFile("Movies/Movie.sub", "sub")
	mkFile("Movies/Movie.2024.mkv", "movie-2")
	mkFile("Movies/Movie.2024.chs.srt", "movie-2-chs")

	// BDMV with external subtitle alongside folder
	mkFile("Disc/Avatar.2009.BDMV/BDMV/index.bdmv", "idx")
	mkFile("Disc/Avatar.2009.BDMV/BDMV/STREAM/00001.m2ts", "m2ts")
	mkFile("Disc/Avatar.2009.BDMV.cht.srt", "bdmv-cht")

	drv, err := storage.NewLocalDriver(root)
	if err != nil {
		t.Fatal(err)
	}
	sources, err := Scan(context.Background(), drv, []string{""})
	if err != nil {
		t.Fatalf("Scan failed: %v", err)
	}

	byPath := make(map[string]DiscoveredSource)
	for _, s := range sources {
		byPath[s.RelPath] = s
	}

	ep1 := byPath["Show/S01/Show.S01E01.mkv"]
	if len(ep1.ExternalSubtitles) != 1 || ep1.ExternalSubtitles[0].RelPath != "Show/S01/Subs/Show.S01E01.chs.default.ass" {
		t.Fatalf("ep1 got wrong subtitles: %+v", ep1.ExternalSubtitles)
	}
	if ep1.ExternalSubtitles[0].Language != "zh-hans" || !ep1.ExternalSubtitles[0].IsDefault {
		t.Fatalf("expected zh-hans + IsDefault=true for ep1 subtitle, got %+v", ep1.ExternalSubtitles[0])
	}

	ep2 := byPath["Show/S01/Show.S01E02.mkv"]
	if len(ep2.ExternalSubtitles) != 1 || ep2.ExternalSubtitles[0].RelPath != "Show/S01/Subs/Show.S01E02.eng.srt" {
		t.Fatalf("ep2 got wrong subtitles: %+v", ep2.ExternalSubtitles)
	}

	mv1 := byPath["Movies/Movie.mp4"]
	if len(mv1.ExternalSubtitles) != 2 {
		t.Fatalf("expected 2 subtitles on Movie.mp4 (script.watch.srt + idx, without Movie.2024.chs.srt or duplicate .sub), got %+v", mv1.ExternalSubtitles)
	}
	for _, sub := range mv1.ExternalSubtitles {
		if sub.RelPath == "Movies/Movie.script.watch.srt" && sub.Language != "" {
			t.Fatalf("expected empty language for script.watch.srt (no sc/tc false positive), got %q", sub.Language)
		}
		if sub.RelPath == "Movies/Movie.sub" {
			t.Fatalf("expected .sub companion to be deduped against .idx")
		}
	}

	bdmv := byPath["Disc/Avatar.2009.BDMV"]
	if len(bdmv.ExternalSubtitles) != 1 || bdmv.ExternalSubtitles[0].Language != "zh-hant" {
		t.Fatalf("expected 1 zh-hant subtitle on BDMV source, got %+v", bdmv.ExternalSubtitles)
	}
}
