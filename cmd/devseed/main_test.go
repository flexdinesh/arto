package main

import (
	"context"
	"testing"

	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/store"
	"github.com/flexdinesh/arto/internal/store/storetest"
)

// The seed goes through the domain services, so a validation change that
// breaks it fails here; running it twice covers the sign-in path. It stays on
// Postgres: devseed only takes -database-url (the shared dev Postgres).
func TestRunTwice(t *testing.T) {
	ctx := context.Background()
	dbURL := storetest.URL(t)
	files := t.TempDir() + "/files"
	for i := range 2 {
		if err := run(ctx, []string{"-database-url", dbURL, "-files-dir", files, "-count", "3"}); err != nil {
			t.Fatalf("run %d: %v", i+1, err)
		}
	}
	db, err := store.Open(ctx, dbURL, store.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	owner, err := identity.NewService(db, identity.Options{}).Login(ctx, devEmail, devPassword)
	if err != nil {
		t.Fatalf("dev admin login: %v", err)
	}
	page, err := posts.NewService(db, posts.NewPostgresIndex(db), posts.Options{}).AdminList(ctx, posts.AdminQuery{Actor: posts.Actor{UserID: owner.ID, TeamID: store.DefaultTeamID}})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 6 {
		t.Errorf("posts = %d, want 6 after two runs of 3", page.Total)
	}
	// The sample images' bytes are in the files directory.
	var stored int
	if err := db.Read.QueryRowContext(ctx, `SELECT count(*) FROM images`).Scan(&stored); err != nil || stored != 2 {
		t.Errorf("images in the blob store = %d, %v; want 2", stored, err)
	}
}
