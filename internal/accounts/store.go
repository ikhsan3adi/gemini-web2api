package accounts

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const storeVersion = 1

type AccountRecord struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	CookieFile string `json:"cookie_file,omitempty"`
	Cookie     string `json:"cookie,omitempty"`
	AuthUser   string `json:"auth_user,omitempty"`
	Proxy      string `json:"proxy,omitempty"`
	Enabled    bool   `json:"enabled"`
	Note       string `json:"note,omitempty"`
	CreatedAt  string `json:"created_at,omitempty"`
	UpdatedAt  string `json:"updated_at,omitempty"`
}

type storeFile struct {
	Version  int             `json:"version"`
	Strategy string          `json:"strategy,omitempty"`
	Accounts []AccountRecord `json:"accounts"`
}

func loadStore(path string) (storeFile, bool, error) {
	if strings.TrimSpace(path) == "" {
		return storeFile{Version: storeVersion}, false, nil
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return storeFile{Version: storeVersion}, false, nil
		}
		return storeFile{}, false, err
	}

	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return storeFile{Version: storeVersion}, true, nil
	}

	if trimmed[0] == '[' {
		var list []AccountRecord
		if err := json.Unmarshal(trimmed, &list); err != nil {
			return storeFile{}, true, fmt.Errorf("invalid accounts array in %s: %w", path, err)
		}
		return storeFile{Version: storeVersion, Accounts: list}, true, nil
	}

	var sf storeFile
	if err := json.Unmarshal(trimmed, &sf); err != nil {
		return storeFile{}, true, fmt.Errorf("invalid accounts store %s: %w", path, err)
	}
	if sf.Version == 0 {
		sf.Version = storeVersion
	}
	return sf, true, nil
}

func saveStoreAtomic(path string, sf storeFile) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("accounts store path is not configured")
	}

	dir := filepath.Dir(path)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("create accounts store directory: %w", err)
		}
	}

	sf.Version = storeVersion
	if sf.Accounts == nil {
		sf.Accounts = []AccountRecord{}
	}

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(sf); err != nil {
		return fmt.Errorf("encode accounts store: %w", err)
	}

	tmp, err := os.CreateTemp(dir, ".accounts-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp accounts file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if err := tmp.Chmod(0o600); err != nil {
		// Windows ignores Unix chmod bits; keep error non-fatal only if unsupported.
		_ = err
	}
	if _, err := tmp.Write(buf.Bytes()); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp accounts file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp accounts file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp accounts file: %w", err)
	}

	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("replace accounts store: %w", err)
	}
	cleanup = false
	_ = os.Chmod(path, 0o600)
	return nil
}
