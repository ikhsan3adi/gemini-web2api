// Package update replaces the running binary with the newest release of the project.
package update

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"runtime"
	"strings"
	"time"

	"golang.org/x/mod/semver"
)

const (
	DefaultRepo = "ikhsan3adi/gemini-web2api"

	binaryName       = "gemini-web2api"
	checksumsName    = "checksums.txt"
	maxDownloadBytes = 200 << 20
	downloadTimeout  = 10 * time.Minute
	versionTimeout   = 30 * time.Second
)

// ErrUnversioned means the running build carries no release version to compare with.
var ErrUnversioned = errors.New("this build has no release version")

type asset struct {
	Name string `json:"name"`
	URL  string `json:"browser_download_url"`
}

// Release is a published version newer than the running one.
type Release struct {
	Version string
	assets  []asset
}

// Updater looks for releases of Repo and installs them over Exe.
type Updater struct {
	Repo    string
	Current string
	Exe     string

	api    string
	client *http.Client
	// installed is the version Install put in place.
	installed string
	// probe runs a downloaded binary and returns the version it reports.
	probe func(ctx context.Context, exe string) (string, error)
}

func New(repo, current string) (*Updater, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	if repo == "" {
		repo = DefaultRepo
	}
	return &Updater{
		Repo:    repo,
		Current: current,
		Exe:     exe,
		api:     "https://api.github.com",
		client:  &http.Client{Timeout: downloadTimeout},
		probe:   reportedVersion,
	}, nil
}

// broken is the file beside the binary that names a version which did not start. It is not installed again.
func (u *Updater) broken() string { return u.Exe + ".broken" }

// Forgive lets a version that did not start be installed once more.
func (u *Updater) Forgive() { _ = os.Remove(u.broken()) }

func canonical(version string) string {
	return semver.Canonical("v" + strings.TrimPrefix(strings.TrimSpace(version), "v"))
}

// Check returns the latest release when it is newer than the running build, and nil otherwise.
func (u *Updater) Check(ctx context.Context) (*Release, error) {
	current := canonical(u.Current)
	if current == "" {
		return nil, ErrUnversioned
	}
	body, err := u.get(ctx, u.api+"/repos/"+u.Repo+"/releases/latest")
	if err != nil {
		return nil, err
	}
	var latest struct {
		TagName string  `json:"tag_name"`
		Assets  []asset `json:"assets"`
	}
	if err := json.Unmarshal(body, &latest); err != nil {
		return nil, fmt.Errorf("release list: %w", err)
	}
	version := canonical(latest.TagName)
	if version == "" {
		return nil, fmt.Errorf("release tag %q is not a version", latest.TagName)
	}
	if semver.Compare(version, current) <= 0 {
		return nil, nil
	}
	if bad, err := os.ReadFile(u.broken()); err == nil && string(bad) == version {
		return nil, nil
	}
	return &Release{Version: version, assets: latest.Assets}, nil
}

// Install downloads the release for this platform, checks it against the published checksums and
// puts it in the place of Exe. The previous binary stays beside it as Exe.old.
func (u *Updater) Install(ctx context.Context, rel *Release) error {
	archive, err := rel.archive(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return err
	}
	sums, err := rel.named(checksumsName)
	if err != nil {
		return err
	}
	list, err := u.get(ctx, sums.URL)
	if err != nil {
		return err
	}
	data, err := u.get(ctx, archive.URL)
	if err != nil {
		return err
	}
	if err := verify(list, archive.Name, data); err != nil {
		return err
	}
	binary, err := extract(archive.Name, data)
	if err != nil {
		return err
	}

	fresh := u.Exe + ".new"
	if runtime.GOOS == "windows" {
		fresh += ".exe"
	}
	if err := os.WriteFile(fresh, binary, 0o755); err != nil {
		return err
	}
	defer func() { _ = os.Remove(fresh) }()

	got, err := u.probe(ctx, fresh)
	if err != nil {
		return fmt.Errorf("the downloaded binary does not run: %w", err)
	}
	if canonical(got) != rel.Version {
		return fmt.Errorf("the downloaded binary reports version %q, not %s", got, rel.Version)
	}
	if err := u.swap(fresh); err != nil {
		return err
	}
	u.installed = rel.Version
	return nil
}

// swap works on a running binary: every supported system lets it be renamed, though not overwritten.
func (u *Updater) swap(fresh string) error {
	old := u.Exe + ".old"
	if err := os.Remove(old); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Rename(u.Exe, old); err != nil {
		return err
	}
	if err := os.Rename(fresh, u.Exe); err != nil {
		return errors.Join(err, os.Rename(old, u.Exe))
	}
	return nil
}

// Shun keeps the version Install put in place from being installed again.
func (u *Updater) Shun() error { return os.WriteFile(u.broken(), []byte(u.installed), 0o600) }

// Rollback puts the binary Install replaced back.
func (u *Updater) Rollback() error {
	bad := u.Exe + ".bad"
	_ = os.Remove(bad)
	if err := os.Rename(u.Exe, bad); err != nil {
		return err
	}
	if err := os.Rename(u.Exe+".old", u.Exe); err != nil {
		return errors.Join(err, os.Rename(bad, u.Exe))
	}
	return nil
}

func (r *Release) named(name string) (asset, error) {
	for _, a := range r.assets {
		if a.Name == name {
			return a, nil
		}
	}
	return asset{}, fmt.Errorf("release %s has no %s", r.Version, name)
}

func (r *Release) archive(goos, goarch string) (asset, error) {
	ext := ".tar.gz"
	if goos == "windows" {
		ext = ".zip"
	}
	return r.named(fmt.Sprintf("%s_%s_%s_%s%s", binaryName, strings.TrimPrefix(r.Version, "v"), goos, goarch, ext))
}

func (u *Updater) get(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", binaryName+"/"+u.Current)
	resp, err := u.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: HTTP %d", url, resp.StatusCode)
	}
	return readLimited(resp.Body)
}

func readLimited(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxDownloadBytes+1))
	if err == nil && len(data) > maxDownloadBytes {
		err = errors.New("larger than any release")
	}
	return data, err
}

func verify(list []byte, name string, data []byte) error {
	sum := sha256.Sum256(data)
	for line := range strings.Lines(string(list)) {
		fields := strings.Fields(line)
		if len(fields) != 2 || strings.TrimPrefix(fields[1], "*") != name {
			continue
		}
		if !strings.EqualFold(fields[0], hex.EncodeToString(sum[:])) {
			return fmt.Errorf("%s does not match its published checksum", name)
		}
		return nil
	}
	return fmt.Errorf("no published checksum for %s", name)
}

func extract(name string, data []byte) ([]byte, error) {
	if strings.HasSuffix(name, ".zip") {
		z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return nil, err
		}
		for _, f := range z.File {
			if path.Base(f.Name) != binaryName+".exe" {
				continue
			}
			r, err := f.Open()
			if err != nil {
				return nil, err
			}
			defer func() { _ = r.Close() }()
			return readLimited(r)
		}
		return nil, fmt.Errorf("%s holds no binary", name)
	}

	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	defer func() { _ = gz.Close() }()
	t := tar.NewReader(gz)
	for {
		h, err := t.Next()
		if errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("%s holds no binary", name)
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag == tar.TypeReg && path.Base(h.Name) == binaryName {
			return readLimited(t)
		}
	}
}

func reportedVersion(ctx context.Context, exe string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, versionTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, exe, "-version").Output()
	if err != nil {
		return "", err
	}
	return strings.TrimPrefix(strings.TrimSpace(string(out)), binaryName+" "), nil
}
