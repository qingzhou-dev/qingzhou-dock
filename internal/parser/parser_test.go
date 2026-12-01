package parser

import (
	"testing"

	"github.com/qingzhou-dev/qingzhou-dock/internal/model"
)

func TestParseMovieTVAnimeAndTags(t *testing.T) {
	m := Parse(model.MediaTypeMovie, "Inception.2010.2160p.UHD.BluRay.x265-Wiki.mkv")
	if m.Title != "Inception" || m.Year != 2010 || m.Resolution != "2160p" {
		t.Fatalf("unexpected movie parse: %+v", m)
	}

	tagged := Parse(model.MediaTypeMovie, "流浪地球2 (2023) {tmdb-842675}/流浪地球2.mkv")
	if tagged.TMDBID == nil || *tagged.TMDBID != 842675 {
		t.Fatalf("expected TMDB ID 842675, got %+v", tagged)
	}

	tv := Parse(model.MediaTypeTV, "Breaking Bad (2008)/Season 2/S02E05.1080p.WEB-DL.mkv")
	if tv.Title != "Breaking Bad" || tv.Year != 2008 || tv.Season != 2 || tv.Episode != 5 {
		t.Fatalf("unexpected tv parse: %+v", tv)
	}

	anime := Parse(model.MediaTypeAnime, "[SweetSub] Sousou no Frieren - 14 [1080p][HEVC].mkv")
	if anime.Title != "Sousou no Frieren" || anime.Season != 1 || anime.Episode != 14 {
		t.Fatalf("unexpected anime parse: %+v", anime)
	}

	cnEp := Parse(model.MediaTypeAnime, "葬送的芙莉莲/第03集.mp4")
	if cnEp.Title != "葬送的芙莉莲" || cnEp.Episode != 3 || cnEp.Season != 1 {
		t.Fatalf("unexpected chinese episode parse: %+v", cnEp)
	}

	codes := []struct {
		path string
		want string
	}{
		{"ABP-123.mp4", "ABP-123"},
		{"SSIS-456-C.mp4", "SSIS-456"},
		{"hhd800.com@IPX-888.mkv", "IPX-888"},
		{"JUQ-2023.mp4", "JUQ-2023"},
		{"FC2-PPV-1234567.mp4", "FC2-PPV-1234567"},
		{"[ThZu.Cc]HEYZO-1234.mp4", "HEYZO-1234"},
		{"CARIB-010120-001.mp4", "CARIB-010120-001"},
	}
	for _, tc := range codes {
		got := Parse(model.MediaTypeMovie, tc.path)
		if got.Title != tc.want || got.Code != tc.want || got.Year != 0 {
			t.Fatalf("code parse %q: got Title=%q Code=%q Year=%d, want %q", tc.path, got.Title, got.Code, got.Year, tc.want)
		}
	}
}
