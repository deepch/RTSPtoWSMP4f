package main

import (
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestLoadConfigFromFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cams.json")
	os.WriteFile(path, []byte(`{"server": {"http_port": ":9000"}, "streams": {"cam": {"url": "rtsp://x"}}}`), 0o600)
	cfg, err := loadConfig([]string{"-config", path}, io.Discard)
	if err != nil || cfg.Server.HTTPPort != ":9000" || cfg.Streams["cam"].URL != "rtsp://x" {
		t.Fatalf("loadConfig = %+v, %v", cfg, err)
	}
}

func TestLoadConfigExplicitMissingFile(t *testing.T) {
	if _, err := loadConfig([]string{"-config", filepath.Join(t.TempDir(), "nope.json")}, io.Discard); err == nil {
		t.Fatal("missing -config file accepted")
	}
}

func TestLoadConfigFromFlags(t *testing.T) {
	t.Chdir(t.TempDir()) // no config.json here
	cfg, err := loadConfig([]string{"-listen", "8090"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server.HTTPPort != ":8090" || len(cfg.Streams) != 0 {
		t.Fatalf("config = %+v", cfg)
	}
}

func TestEmbeddedWeb(t *testing.T) {
	for _, f := range []string{"web/templates/player.tmpl", "web/templates/grid.tmpl", "web/static/js/app.js", "web/static/css/app.css"} {
		if _, err := webFS.Open(f); err != nil {
			t.Errorf("%s not embedded: %v", f, err)
		}
	}
}
