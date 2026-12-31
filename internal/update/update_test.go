package update

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func pack(t *testing.T, content string) (name string, data []byte) {
	t.Helper()
	var buf bytes.Buffer
	if runtime.GOOS == "windows" {
		z := zip.NewWriter(&buf)
		f, err := z.Create("gemini-web2api.exe")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.Write([]byte(content))
		_ = z.Close()
		return fmt.Sprintf("gemini-web2api_1.7.0_%s_%s.zip", runtime.GOOS, runtime.GOARCH), buf.Bytes()
	}
	gz := gzip.NewWriter(&buf)
	w := tar.NewWriter(gz)
	_ = w.WriteHeader(&tar.Header{Name: "gemini-web2api", Typeflag: tar.TypeReg, Mode: 0o755, Size: int64(len(content))})
	_, _ = w.Write([]byte(content))
	_ = w.Close()
	_ = gz.Close()
	return fmt.Sprintf("gemini-web2api_1.7.0_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH), buf.Bytes()
}

// published serves release v1.7.0 holding "new binary" and returns an updater whose binary holds "old binary".
func published(t *testing.T, current string, checksum func(sum string) string) *Updater {
	t.Helper()
	name, data := pack(t, "new binary")
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	mux.HandleFunc("GET /repos/me/fork/releases/latest", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"tag_name": "v1.7.0", "assets": []asset{
			{Name: name, URL: srv.URL + "/archive"}, {Name: "checksums.txt", URL: srv.URL + "/sums"},
		}})
	})
	mux.HandleFunc("GET /archive", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(data) })
	mux.HandleFunc("GET /sums", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprintf(w, "%s  %s\n", checksum(fmt.Sprintf("%x", sha256.Sum256(data))), name)
	})

	exe := filepath.Join(t.TempDir(), "gemini-web2api.exe")
	if err := os.WriteFile(exe, []byte("old binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	return &Updater{Repo: "me/fork", Current: current, Exe: exe, api: srv.URL, client: srv.Client(),
		probe: func(context.Context, string) (string, error) { return "1.7.0", nil }}
}

func asPublished(sum string) string { return sum }

func content(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestOnlyANewerReleaseIsOffered(t *testing.T) {
	for current, offered := range map[string]bool{
		"1.6.0": true, "v1.6.0": true, "v1.7.0-0.20270101000000-abcdef123456": true,
		"1.7.0": false, "v1.8.0": false, "1.7.1-next": false,
	} {
		rel, err := published(t, current, asPublished).Check(t.Context())
		if err != nil || (rel != nil) != offered {
			t.Errorf("running %s: release %v, error %v; offered should be %v", current, rel, err, offered)
		}
	}
	if _, err := published(t, "dev", asPublished).Check(t.Context()); !errors.Is(err, ErrUnversioned) {
		t.Errorf("a dev build: %v", err)
	}
}

func TestInstallReplacesTheBinaryAndRollbackRestoresIt(t *testing.T) {
	u := published(t, "1.6.0", asPublished)
	rel, err := u.Check(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := u.Install(t.Context(), rel); err != nil {
		t.Fatal(err)
	}
	if got := content(t, u.Exe); got != "new binary" {
		t.Fatalf("installed %q", got)
	}
	if err := u.Rollback(); err != nil {
		t.Fatal(err)
	}
	if got := content(t, u.Exe); got != "old binary" {
		t.Fatalf("after the rollback %q", got)
	}
	if err := u.Shun(); err != nil {
		t.Fatal(err)
	}
	if rel, err := u.Check(t.Context()); rel != nil || err != nil {
		t.Fatalf("the version that did not start is offered again: %v, %v", rel, err)
	}
}

func TestABadDownloadLeavesTheRunningBinaryAlone(t *testing.T) {
	broken := func(context.Context, string) (string, error) { return "", errors.New("bad image") }
	other := func(context.Context, string) (string, error) { return "1.6.9", nil }
	for name, tt := range map[string]struct {
		checksum func(string) string
		probe    func(context.Context, string) (string, error)
		want     string
	}{
		"wrong checksum": {checksum: func(string) string { return strings.Repeat("0", 64) }, want: "checksum"},
		"does not run":   {checksum: asPublished, probe: broken, want: "bad image"},
		"other version":  {checksum: asPublished, probe: other, want: "1.6.9"},
	} {
		t.Run(name, func(t *testing.T) {
			u := published(t, "1.6.0", tt.checksum)
			if tt.probe != nil {
				u.probe = tt.probe
			}
			rel, err := u.Check(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if err := u.Install(t.Context(), rel); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error %v, want one about %q", err, tt.want)
			}
			if got := content(t, u.Exe); got != "old binary" {
				t.Errorf("the running binary became %q", got)
			}
			left, _ := filepath.Glob(filepath.Join(filepath.Dir(u.Exe), "*"))
			if len(left) != 1 {
				t.Errorf("left behind: %v", left)
			}
		})
	}
}
