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
