package app

import (
	"github.com/flexdinesh/arto/internal/backends"
	"github.com/flexdinesh/arto/internal/media"
)

// newMedia builds the media service on the backends' blob store and queue.
// Blobs are kept while the database has upgrade snapshots a restore could
// bring back (SQLite only).
func newMedia(b *backends.Backends) *media.Service {
	return media.NewService(b.DB, media.Options{Blobs: b.Blobs, Jobs: b.Jobs, RetainBlobs: b.DB.HasUpgradeSnapshots})
}
