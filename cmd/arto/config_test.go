package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfigCheck(t *testing.T) {
	t.Setenv("ARTO_TEST_DATABASE_SECRET", "postgres://arto:hunter2@db/arto")
	t.Setenv("ARTO_TEST_OTEL_SECRET", "otel-hunter3")
	dir := t.TempDir()
	file := filepath.Join(dir, "arto.toml")
	src := "base_url = \"https://arto.example.com\"\n[storage.data]\nbackend = \"postgres\"\nurl = \"${ARTO_TEST_DATABASE_SECRET}\"\n" +
		"[telemetry]\nenabled = true\notlp_endpoint = \"https://otel.example.com\"\notlp_headers = { \"x-api-key\" = \"${ARTO_TEST_OTEL_SECRET}\" }\n" +
		"[teams]\nenabled = true\n"
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	noLocal := func() (string, error) { t.Fatal("local data dir resolved for -config"); return "", nil }

	var out, errOut bytes.Buffer
	if code := runConfig([]string{"check", "-config", file}, &out, &errOut, noLocal); code != 0 {
		t.Fatalf("check = %d: %s", code, errOut.String())
	}
	for _, want := range []string{"# " + file + ": valid", `mode = "deployed"`, `url = "[redacted]"`, `base_url = "https://arto.example.com"`,
		`x-api-key = "[redacted]"`, "enabled = true", "[teams]\nenabled = true"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
	if s := out.String() + errOut.String(); strings.Contains(s, "hunter2") || strings.Contains(s, "otel-hunter3") {
		t.Errorf("check printed the secret:\n%s%s", out.String(), errOut.String())
	}

	// The local check reads <data dir>/config.toml and never writes it.
	data := t.TempDir()
	out.Reset()
	if code := runConfig([]string{"check"}, &out, &errOut, func() (string, error) { return data, nil }); code != 0 {
		t.Fatalf("local check = %d: %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "Not written yet") || !strings.Contains(out.String(), filepath.Join(data, "arto.db")) {
		t.Errorf("local check output:\n%s", out.String())
	}
	if _, err := os.Stat(filepath.Join(data, "config.toml")); !os.IsNotExist(err) {
		t.Errorf("local check wrote the config: %v", err)
	}
	if !strings.Contains(out.String(), "[teams]\nenabled = false") {
		t.Errorf("local check output lacks the teams default:\n%s", out.String())
	}

	// Local Arto has no teams: enabling them is an actionable error.
	if err := os.WriteFile(filepath.Join(data, "config.toml"), []byte("[teams]\nenabled = true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errOut.Reset()
	if code := runConfig([]string{"check"}, &out, &errOut, func() (string, error) { return data, nil }); code != 1 ||
		!strings.Contains(errOut.String(), "teams.enabled = true applies only to deployed mode") || out.Len() != 0 {
		t.Errorf("local teams check = %d: %s%s", code, out.String(), errOut.String())
	}

	// Invalid files fail with the reason.
	if err := os.WriteFile(file, []byte("[storage.data]\nbackend = \"postgres\"\nurl = \"${ARTO_TEST_UNSET_VARIABLE}\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	errOut.Reset()
	if code := runConfig([]string{"check", "-config", file}, &out, &errOut, noLocal); code != 1 ||
		!strings.Contains(errOut.String(), "storage.data.url references environment variable ARTO_TEST_UNSET_VARIABLE, which is not set") {
		t.Errorf("invalid check = %d: %s", code, errOut.String())
	}
}

func TestDeployedRequiresConfig(t *testing.T) {
	var errOut bytes.Buffer
	if _, code, ok := loadDeployed(nil, &errOut); ok || code != 2 || !strings.Contains(errOut.String(), "-config PATH is required") {
		t.Errorf("no -config: code %d ok %v: %s", code, ok, errOut.String())
	}
	errOut.Reset()
	if _, code, ok := loadDeployed([]string{"-database-url", "postgres://x"}, &errOut); ok || code != 2 {
		t.Errorf("removed flag accepted: code %d ok %v", code, ok)
	}
	if _, code, ok := loadDeployed([]string{"-h"}, &errOut); ok || code != 0 {
		t.Errorf("-h: code %d ok %v", code, ok)
	}
	file := filepath.Join(t.TempDir(), "arto.toml")
	if err := os.WriteFile(file, []byte("[server]\naddr = \"127.0.0.1:0\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if cfg, _, ok := loadDeployed([]string{"-config", file}, &errOut); !ok || cfg.Server.Addr != "127.0.0.1:0" {
		t.Errorf("load = %+v, %v", cfg, ok)
	}
}
