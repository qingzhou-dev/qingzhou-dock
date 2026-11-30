package repository

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/qingzhou-dev/qingzhou-dock/internal/model"
)

func TestStoreCoreWorkflows(t *testing.T) {
	db, err := OpenSQLite(filepath.Join(t.TempDir(), "store.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	st := NewStore(db)
	ctx := context.Background()

	// Users & permissions
	admin, err := st.CreateUser(ctx, "admin", "hash1", model.RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	kid, err := st.CreateUser(ctx, "kid", "hash2", model.RoleUser)
	if err != nil {
		t.Fatal(err)
	}

	mount, err := st.CreateMount(ctx, &model.StorageMount{
		Name: "nas", DriverType: model.DriverLocal, BasePath: "/tmp/nas",
	})
	if err != nil {
		t.Fatal(err)
	}
	movieLib, err := st.CreateLibrary(ctx, &model.Library{
		Name: "Movies", MediaType: model.MediaTypeMovie, MountID: mount.ID, RootPaths: []string{"movies"},
	})
	if err != nil {
		t.Fatal(err)
	}
	animeLib, err := st.CreateLibrary(ctx, &model.Library{
		Name: "Anime", MediaType: model.MediaTypeAnime, MountID: mount.ID, RootPaths: []string{"anime"},
	})
	if err != nil {
		t.Fatal(err)
	}

	// RBAC: Create role bound to animeLib, bind kid to role, verify union permissions
	animeRole, err := st.CreateRole(ctx, &model.Role{
		Name:        "anime_only",
		Description: "Can watch anime",
		LibraryIDs:  []int64{animeLib.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetUserRoles(ctx, kid.ID, []int64{animeRole.ID}); err != nil {
		t.Fatal(err)
	}
	adminLibs, _ := st.GetUserLibraryIDs(ctx, admin)
	kidLibs, _ := st.GetUserLibraryIDs(ctx, kid)
	if len(adminLibs) != 2 || len(kidLibs) != 1 || kidLibs[0] != animeLib.ID {
		t.Fatalf("unexpected RBAC library permissions: admin=%v kid=%v", adminLibs, kidLibs)
	}
	// Built-in admin role cannot be deleted
	sysAdminRole, err := st.GetRoleByName(ctx, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteRole(ctx, sysAdminRole.ID); err == nil {
		t.Fatalf("expected error deleting built-in system role")
	}

	// Locked field protection
	tmdb10 := int64(10)
	mv, err := st.CreateMediaItem(ctx, &model.MediaItem{
		LibraryID: movieLib.ID, ItemType: model.ItemMovie, Title: "Custom Title",
		Overview: "Old overview", TMDBID: &tmdb10, LockedFields: []string{"title"}, MatchStatus: model.MatchMatched,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.UpdateMediaItemMetadata(ctx, mv.ID, &model.MediaItem{
		Title: "TMDB Overwrite Attempt", Overview: "Updated overview", MatchStatus: model.MatchMatched,
	}); err != nil {
		t.Fatal(err)
	}
	mvAfter, _ := st.GetMediaItem(ctx, mv.ID)
	if mvAfter.Title != "Custom Title" || mvAfter.Overview != "Updated overview" {
		t.Fatalf("locked field protection failed: %+v", mvAfter)
	}

	// Series -> Season -> Episodes + Next Up
	seriesTMDB := int64(200)
	series, err := st.CreateMediaItem(ctx, &model.MediaItem{
		LibraryID: animeLib.ID, ItemType: model.ItemSeries, Title: "Frieren", TMDBID: &seriesTMDB, MatchStatus: model.MatchMatched,
	})
	if err != nil {
		t.Fatal(err)
	}
	season, err := st.CreateMediaItem(ctx, &model.MediaItem{
		LibraryID: animeLib.ID, ItemType: model.ItemSeason, ParentID: &series.ID, SeasonNumber: 1, Title: "Season 1", MatchStatus: model.MatchMatched,
	})
	if err != nil {
		t.Fatal(err)
	}
	ep1, _ := st.CreateMediaItem(ctx, &model.MediaItem{
		LibraryID: animeLib.ID, ItemType: model.ItemEpisode, ParentID: &season.ID, SeasonNumber: 1, EpisodeNumber: 1, Title: "Ep 1", MatchStatus: model.MatchMatched,
	})
	ep2, _ := st.CreateMediaItem(ctx, &model.MediaItem{
		LibraryID: animeLib.ID, ItemType: model.ItemEpisode, ParentID: &season.ID, SeasonNumber: 1, EpisodeNumber: 2, Title: "Ep 2", MatchStatus: model.MatchMatched,
	})
	_, _ = st.UpsertMediaSource(ctx, &model.MediaSource{MediaItemID: ep1.ID, MountID: mount.ID, RelPath: "anime/frieren/01.mkv", SourceType: model.SourceFile, SourceRole: model.RoleMain})
	_, _ = st.UpsertMediaSource(ctx, &model.MediaSource{MediaItemID: ep2.ID, MountID: mount.ID, RelPath: "anime/frieren/02.mkv", SourceType: model.SourceFile, SourceRole: model.RoleMain})

	// Mark ep1 95% watched -> auto-watched & Next Up should return ep2
	ud, err := st.UpsertPlaybackProgress(ctx, kid.ID, ep1.ID, 1350, 1400, 0.90)
	if err != nil || !ud.IsWatched {
		t.Fatalf("expected ep1 auto-watched, got %+v (%v)", ud, err)
	}
	nextUp, err := st.ListNextUp(ctx, kid.ID, kidLibs, 10)
	if err != nil || len(nextUp) != 1 || nextUp[0].Item.ID != ep2.ID {
		t.Fatalf("expected Next Up ep2, got %+v (%v)", nextUp, err)
	}
}
