package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParsePid(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		want    int
		wantErr bool
	}{
		{name: "plain", raw: "4242\n", want: 4242},
		{name: "no newline", raw: "4242", want: 4242},
		{name: "trimmed", raw: "  4242  \n", want: 4242},
		{name: "empty", raw: "", wantErr: true},
		{name: "not a number", raw: "abc\n", wantErr: true},
		{name: "zero", raw: "0\n", wantErr: true},
		{name: "negative", raw: "-5\n", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parsePid([]byte(tt.raw))
			if tt.wantErr {
				if err == nil {
					t.Fatalf("parsePid(%q) = %d, want error", tt.raw, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("parsePid(%q): %v", tt.raw, err)
			}
			if got != tt.want {
				t.Errorf("parsePid(%q) = %d, want %d", tt.raw, got, tt.want)
			}
		})
	}
}

func TestReadPidFileMissing(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "missing.pid")
	if _, err := readPidFile(pidFile); !os.IsNotExist(err) {
		t.Errorf("readPidFile = %v, want not-exist", err)
	}
}

func TestDefaultStateDir(t *testing.T) {
	t.Setenv("GEMINI_WEB2API_STATE_DIR", "/tmp/custom-state")
	if got := defaultStateDir(); got != "/tmp/custom-state" {
		t.Errorf("defaultStateDir = %q, want /tmp/custom-state", got)
	}

	t.Setenv("GEMINI_WEB2API_STATE_DIR", "")
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		t.Skip("no home directory")
	}
	want := filepath.Join(home, ".config", "gemini-web2api")
	if got := defaultStateDir(); got != want {
		t.Errorf("defaultStateDir = %q, want %q", got, want)
	}
}
