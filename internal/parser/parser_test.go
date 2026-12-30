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

func TestParseBilingualCJKReleases(t *testing.T) {
	cases := []struct {
		name      string
		mediaType model.MediaType
		path      string
		wantTitle string
		wantAlt   string
		wantYear  int
		wantS     int
		wantE     int
	}{
		{
			name:      "tv bilingual release with dots",
			mediaType: model.MediaTypeTV,
			path:      "走马上任.Let's.Go.2026.S01.2160p.WEB-DL.H265.AAC.Clean-AilMWeb/走马上任.Let's.Go.2026.S01E01.2160p.WEB-DL.H265.AAC.Clean-AilMWeb.mkv",
			wantTitle: "走马上任",
			wantAlt:   "Let's Go",
			wantYear:  2026,
			wantS:     1,
			wantE:     1,
		},
		{
			name:      "tv bilingual folder fallback",
			mediaType: model.MediaTypeTV,
			path:      "走马上任.Let's.Go.2026.S01.2160p.WEB-DL.H265.AAC.Clean-AilMWeb/S01E02.mkv",
			wantTitle: "走马上任",
			wantAlt:   "Let's Go",
			wantYear:  2026,
			wantS:     1,
			wantE:     2,
		},
		{
			name:      "movie bilingual with trailing digit",
			mediaType: model.MediaTypeMovie,
			path:      "流浪地球2.The.Wandering.Earth.II.2023.2160p.WEB-DL.mkv",
			wantTitle: "流浪地球2",
			wantAlt:   "The Wandering Earth II",
			wantYear:  2023,
		},
		{
			name:      "tv bilingual with chinese season marker",
			mediaType: model.MediaTypeTV,
			path:      "庆余年.第二季.Joy.of.Life.2024.S02E01.2160p.mkv",
			wantTitle: "庆余年",
			wantAlt:   "Joy of Life",
			wantYear:  2024,
			wantS:     2,
			wantE:     1,
		},
		{
			name:      "cjk only title preserved without alt",
			mediaType: model.MediaTypeTV,
			path:      "走马上任.2026.S01E01.2160p.WEB-DL.mkv",
			wantTitle: "走马上任",
			wantAlt:   "",
			wantYear:  2026,
			wantS:     1,
			wantE:     1,
		},
		{
			name:      "cjk noise prefix ignored",
			mediaType: model.MediaTypeMovie,
			path:      "中文字幕.Inception.2010.1080p.mkv",
			wantTitle: "Inception",
			wantAlt:   "",
			wantYear:  2010,
		},
		{
			name:      "movie bilingual hyphenated english",
			mediaType: model.MediaTypeTV,
			path:      "三体.Three-Body.2023.S01E01.2160p.WEB-DL.mkv",
			wantTitle: "三体",
			wantAlt:   "Three-Body",
			wantYear:  2023,
			wantS:     1,
			wantE:     1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Parse(tc.mediaType, tc.path)
			if got.Title != tc.wantTitle || got.AltTitle != tc.wantAlt || got.Year != tc.wantYear || got.Season != tc.wantS || got.Episode != tc.wantE {
				t.Fatalf("Parse(%q) = %+v, want Title=%q Alt=%q Year=%d S=%d E=%d",
					tc.path, got, tc.wantTitle, tc.wantAlt, tc.wantYear, tc.wantS, tc.wantE)
			}
		})
	}
}

func TestParseMixedLibraryDetection(t *testing.T) {
	movie := Parse(model.MediaTypeMixed, "流浪地球2.The.Wandering.Earth.II.2023.2160p.WEB-DL.mkv")
	if movie.IsEpisodic() || movie.Title != "流浪地球2" || movie.AltTitle != "The Wandering Earth II" {
		t.Fatalf("expected non-episodic movie in mixed lib, got %+v", movie)
	}

	tv := Parse(model.MediaTypeMixed, "走马上任.Let's.Go.2026.S01.2160p.WEB-DL.H265.AAC.Clean-AilMWeb/走马上任.Let's.Go.2026.S01E01.2160p.WEB-DL.H265.AAC.Clean-AilMWeb.mkv")
	if !tv.IsEpisodic() || tv.Title != "走马上任" || tv.AltTitle != "Let's Go" || tv.Season != 1 || tv.Episode != 1 {
		t.Fatalf("expected episodic tv in mixed lib, got %+v", tv)
	}

	cnEp := Parse(model.MediaTypeMixed, "葬送的芙莉莲/第03集.mp4")
	if !cnEp.IsEpisodic() || cnEp.Title != "葬送的芙莉莲" || cnEp.Season != 1 || cnEp.Episode != 3 {
		t.Fatalf("expected chinese episode in mixed lib, got %+v", cnEp)
	}

	jav := Parse(model.MediaTypeMixed, "ABP-123.mp4")
	if jav.IsEpisodic() || jav.Code != "ABP-123" || jav.Title != "ABP-123" {
		t.Fatalf("expected catalog code movie in mixed lib, got %+v", jav)
	}

	// File has only English title while parent folder has matching bilingual CJK title.
	leon := Parse(model.MediaTypeMixed, "这个杀手不太冷.Leon.1994.Extended.Remastered.BluRay.1080p.x265.10bit.2Audio.MNHD-FRDS/Leon.1994.Extended.Remastered.BluRay.1080p.x265.10bit.2Audio.MNHD-FRDS.mkv")
	if leon.IsEpisodic() || leon.Title != "这个杀手不太冷" || leon.AltTitle != "Leon" || leon.Year != 1994 {
		t.Fatalf("expected CJK title promoted from bilingual folder for Leon, got %+v", leon)
	}

	// TV file has only English title while parent folder has matching bilingual CJK title.
	tvEnFile := Parse(model.MediaTypeMixed, "走马上任.Let's.Go.2026.S01.2160p.WEB-DL/Let's.Go.2026.S01E01.2160p.WEB-DL.mkv")
	if !tvEnFile.IsEpisodic() || tvEnFile.Title != "走马上任" || tvEnFile.AltTitle != "Let's Go" || tvEnFile.Year != 2026 {
		t.Fatalf("expected CJK title promoted from bilingual folder for TV, got %+v", tvEnFile)
	}

	// Generic Chinese category folder must NOT override the movie's English title.
	catFolder := Parse(model.MediaTypeMixed, "电影/Inception.2010.2160p.mkv")
	if catFolder.Title != "Inception" || catFolder.AltTitle != "" || catFolder.Year != 2010 {
		t.Fatalf("expected generic folder ignored, got %+v", catFolder)
	}
}
