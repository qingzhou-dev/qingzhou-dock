package scraper

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestTMDBClientFallbackCreditsAndCollection(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lang := r.URL.Query().Get("language")
		switch r.URL.Path {
		case "/search/movie":
			_, _ = w.Write([]byte(`{"results":[{"id":27205,"title":"盗梦空间","original_title":"Inception","release_date":"2010-07-16","vote_average":8.4}]}`))
		case "/movie/27205":
			if lang == "zh-CN" {
				_, _ = w.Write([]byte(`{
					"id": 27205,
					"imdb_id": "tt1375666",
					"title": "盗梦空间",
					"original_title": "Inception",
					"overview": "",
					"tagline": "",
					"release_date": "2010-07-16",
					"runtime": 148,
					"vote_average": 8.4,
					"poster_path": "/poster.jpg",
					"belongs_to_collection": {"id": 999, "name": "Nolan Collection"},
					"genres": [{"id": 28, "name": "动作"}],
					"credits": {
						"cast": [{"id": 6193, "name": "莱昂纳多", "character": "Cobb", "order": 0}],
						"crew": [{"id": 525, "name": "Christopher Nolan", "job": "Director"}]
					}
				}`))
				return
			}
			_, _ = w.Write([]byte(`{
				"id": 27205,
				"title": "Inception",
				"overview": "English overview fallback",
				"tagline": "Your mind is the scene of the crime."
			}`))
		case "/tv/100/season/1":
			if lang == "zh-CN" {
				_, _ = w.Write([]byte(`{
					"id": 1001,
					"season_number": 1,
					"name": "第 1 季",
					"overview": "",
					"episodes": [{"id": 5001, "season_number": 1, "episode_number": 1, "name": "第一集", "overview": ""}]
				}`))
				return
			}
			_, _ = w.Write([]byte(`{
				"id": 1001,
				"season_number": 1,
				"name": "Season 1",
				"overview": "English season overview",
				"episodes": [{"id": 5001, "season_number": 1, "episode_number": 1, "name": "Pilot", "overview": "English ep overview"}]
			}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client, err := NewTMDBClient(TMDBConfig{
		APIKey:       "test-key",
		APIBaseURL:   srv.URL,
		PrimaryLang:  "zh-CN",
		FallbackLang: "en-US",
	})
	if err != nil {
		t.Fatalf("NewTMDBClient: %v", err)
	}

	results, err := client.SearchMovie(context.Background(), "Inception", 2010)
	if err != nil || len(results) != 1 || results[0].TMDBID != 27205 {
		t.Fatalf("unexpected SearchMovie result: %+v (%v)", results, err)
	}

	mv, err := client.GetMovie(context.Background(), 27205)
	if err != nil {
		t.Fatalf("GetMovie: %v", err)
	}
	if mv.Title != "盗梦空间" || mv.Overview != "English overview fallback" || mv.Tagline != "Your mind is the scene of the crime." {
		t.Fatalf("unexpected fallback merge: %+v", mv)
	}
	if mv.Collection == nil || mv.Collection.TMDBCollectionID != 999 {
		t.Fatalf("expected collection 999, got %+v", mv.Collection)
	}
	if len(mv.Credits) != 2 {
		t.Fatalf("expected 2 credits, got %+v", mv.Credits)
	}

	season, err := client.GetSeason(context.Background(), 100, 1)
	if err != nil {
		t.Fatalf("GetSeason: %v", err)
	}
	if season.Overview != "English season overview" || season.Episodes[0].Title != "第一集" || season.Episodes[0].Overview != "English ep overview" {
		t.Fatalf("unexpected season merge: %+v", season)
	}

	if got := NormalizeTMDBAPIBase("https://api.themoviedb.org/4"); got != DefaultTMDBAPIBase {
		t.Fatalf("expected /4 to normalize to %s, got %s", DefaultTMDBAPIBase, got)
	}
	if got := NormalizeTMDBAPIBase("https://api.themoviedb.org"); got != DefaultTMDBAPIBase {
		t.Fatalf("expected bare host to normalize to %s, got %s", DefaultTMDBAPIBase, got)
	}
}

func TestTMDBClientIncludeAdultParam(t *testing.T) {
	var seenMovieAdult, seenTVAdult string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/search/movie":
			seenMovieAdult = r.URL.Query().Get("include_adult")
			_, _ = w.Write([]byte(`{"results":[]}`))
		case "/search/tv":
			seenTVAdult = r.URL.Query().Get("include_adult")
			_, _ = w.Write([]byte(`{"results":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client, err := NewTMDBClient(TMDBConfig{
		APIKey:       "test-key",
		APIBaseURL:   srv.URL,
		IncludeAdult: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.SearchMovie(context.Background(), "ABP-123", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := client.SearchTV(context.Background(), "ABP-123", 0); err != nil {
		t.Fatal(err)
	}
	if seenMovieAdult != "true" || seenTVAdult != "true" {
		t.Fatalf("expected include_adult=true, got movie=%q tv=%q", seenMovieAdult, seenTVAdult)
	}

	overrideFalse := false
	if _, err := client.SearchMovieOpts(context.Background(), "Inception", 2010, &overrideFalse); err != nil {
		t.Fatal(err)
	}
	if seenMovieAdult != "false" {
		t.Fatalf("expected override include_adult=false, got %q", seenMovieAdult)
	}
}
