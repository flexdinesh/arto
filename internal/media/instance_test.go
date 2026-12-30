package media_test

import (
	"context"
	"testing"

	"github.com/flexdinesh/arto/internal/media"
)

func testInstanceStats(t *testing.T, f fixture) {
	ctx := context.Background()
	if st, err := f.svc.InstanceStats(ctx); err != nil || st != (media.InstanceStats{}) {
		t.Fatalf("empty instance = %+v %v", st, err)
	}

	a, _ := f.upload(t, f.alice, encode(t, "png", 2, 2), "a")
	f.upload(t, f.bob, encode(t, "png", 2, 2), "same bytes") // one shared blob
	b, _ := f.upload(t, f.bob, encode(t, "png", 3, 3), "b")
	gone, _ := f.upload(t, f.bob, encode(t, "png", 4, 4), "gone")
	if err := f.svc.Delete(ctx, f.bob, gone.ID); err != nil {
		t.Fatal(err)
	}

	st, err := f.svc.InstanceStats(ctx)
	want := media.InstanceStats{Images: 2, Bytes: a.Size + b.Size}
	if err != nil || st != want {
		t.Errorf("stats = %+v %v, want %+v", st, err, want)
	}
}
