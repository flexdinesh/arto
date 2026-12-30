package e2e

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSuppliedBinary(t *testing.T) {
	executable := filepath.Join(t.TempDir(), "app")
	if err := os.WriteFile(executable, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	notExecutable := filepath.Join(t.TempDir(), "data")
	if err := os.WriteFile(notExecutable, nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, web string
		valid     bool
	}{
		{"valid", executable, true},
		{"relative", "app", false},
		{"empty", "", false},
		{"missing", executable + "-missing", false},
		{"directory", filepath.Dir(executable), false},
		{"not executable", notExecutable, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("ARTO_E2E_WEB_BINARY", tc.web)
			got, supplied, err := suppliedBinary()
			if !supplied || (err == nil) != tc.valid {
				t.Fatalf("supplied=%v err=%v", supplied, err)
			}
			if tc.valid && got != tc.web {
				t.Errorf("binary = %q, want %q", got, tc.web)
			}
		})
	}
}
