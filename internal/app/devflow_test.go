package app

import (
	"os"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/store/storetest"
)

// Dev and tests run the same Postgres: compose.dev.yml pins the image the
// test server uses.
func TestDevDatabaseMatchesTestImage(t *testing.T) {
	t.Parallel()
	b, err := os.ReadFile("../../compose.dev.yml")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "image: "+storetest.PostgresImage+" ") {
		t.Errorf("compose.dev.yml must use image %s (storetest.PostgresImage)", storetest.PostgresImage)
	}
}
