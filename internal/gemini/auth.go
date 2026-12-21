package gemini

import (
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

type CookieInfo struct {
	Cookie    string
	SAPISID   string
	AuthUser  string
	XSRFToken string
	GeminiBL  string
}

const cookieVerifyInterval = time.Second

type CookieCache struct {
	mu          sync.Mutex
	file        string
	inline      bool
	mtime       time.Time
	size        int64
	hash        [32]byte
	info        CookieInfo
	verifiedAt  time.Time
	verifyEvery time.Duration
}

type CookieSummary struct {
	Configured bool
	Count      int
	HasSAPISID bool
	Has1PSID   bool
	Preview    string
}

func NewCookieCache(file string) *CookieCache {
	return &CookieCache{file: file, verifyEvery: cookieVerifyInterval}
}

func NewInlineCookieCache(raw string) (*CookieCache, error) {
	c := &CookieCache{inline: true}
	if strings.TrimSpace(raw) == "" {
		return c, nil
	}
	info, err := ParseCookieContent(raw)
	if err != nil {
		return nil, err
	}
	c.info = info
	return c, nil
}

func (c *CookieCache) UpdateInline(raw string) error {
	info, err := ParseCookieContent(raw)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.inline = true
	c.file = ""
	c.info = info
	c.verifiedAt = time.Now()
	return nil
}

func (c *CookieCache) File() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.file
}

func ParseCookieContent(content string) (CookieInfo, error) {
	return parseCookieContent(strings.TrimSpace(content))
}

func SummarizeCookieInfo(info CookieInfo) CookieSummary {
	if strings.TrimSpace(info.Cookie) == "" {
		return CookieSummary{}
	}
	var count int
	var hasSAPISID, has1PSID bool
	var names []string
	for _, pair := range strings.Split(info.Cookie, ";") {
		pair = strings.TrimSpace(pair)
		if pair == "" {
			continue
		}
		parts := strings.SplitN(pair, "=", 2)
		if len(parts) != 2 {
			continue
		}
		name := strings.TrimSpace(parts[0])
		val := strings.TrimSpace(parts[1])
		if name == "" || val == "" {
			continue
		}
		count++
		if name == "SAPISID" {
			hasSAPISID = true
		}
		if name == "__Secure-1PSID" {
			has1PSID = true
		}
		if len(names) < 2 {
			names = append(names, name)
		}
	}
	if info.SAPISID != "" {
		hasSAPISID = true
	}
	preview := fmt.Sprintf("%d cookies", count)
	if len(names) > 0 {
		preview = fmt.Sprintf("%s=... (%d cookies)", names[0], count)
	}
	return CookieSummary{
		Configured: count > 0,
		Count:      count,
		HasSAPISID: hasSAPISID,
		Has1PSID:   has1PSID,
		Preview:    preview,
	}
}

func (c *CookieCache) Load() (CookieInfo, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.inline {
		return c.info, nil
	}
	if c.file == "" {
		return CookieInfo{}, nil
	}

	stat, err := os.Stat(c.file)
	if err != nil {
		if c.info.Cookie != "" {
			log.Printf("Cookie load error: %v", err)
			return c.info, nil
		}
		return CookieInfo{}, err
	}

	if c.info.Cookie != "" && stat.ModTime().Equal(c.mtime) && stat.Size() == c.size &&
		c.verifyEvery > 0 && time.Since(c.verifiedAt) < c.verifyEvery {
		return c.info, nil
	}

	contentBytes, err := os.ReadFile(c.file)
	if err != nil {
		if c.info.Cookie != "" {
			log.Printf("Cookie load error: %v", err)
			return c.info, nil
		}
		return CookieInfo{}, err
	}

	sum := sha256.Sum256(contentBytes)
	if stat.ModTime().Equal(c.mtime) && stat.Size() == c.size && sum == c.hash && c.info.Cookie != "" {
		c.verifiedAt = time.Now()
		return c.info, nil
	}

	content := strings.TrimSpace(string(contentBytes))
	info, err := parseCookieContent(content)
	if err != nil {
		if c.info.Cookie != "" {
			log.Printf("Cookie load error: %v", err)
			return c.info, nil
		}
		return CookieInfo{}, err
	}

	c.mtime = stat.ModTime()
	c.size = stat.Size()
	c.hash = sum
	c.info = info
	c.verifiedAt = time.Now()

	return c.info, nil
}

type browserCookie struct {
	Domain string `json:"domain"`
	Name   string `json:"name"`
	Value  string `json:"value"`
}

func isGoogleCookieDomain(domain string) bool {
	d := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(domain)), ".")
	return d == "" || d == "google.com" || strings.HasSuffix(d, ".google.com")
}

func parseCookieContent(content string) (CookieInfo, error) {
	var info CookieInfo

	switch {
	case strings.HasPrefix(content, "{"):
		var data struct {
			Cookie    string          `json:"cookie"`
			SAPISID   string          `json:"sapisid"`
			AuthUser  json.RawMessage `json:"auth_user"`
			XSRFToken *string         `json:"xsrf_token"`
			GeminiBL  *string         `json:"gemini_bl"`
		}
		if err := json.Unmarshal([]byte(content), &data); err != nil {
			return CookieInfo{}, fmt.Errorf("invalid cookie JSON object: %w", err)
		}
		info.Cookie = data.Cookie
		info.SAPISID = data.SAPISID
		if len(data.AuthUser) > 0 {
			u := strings.Trim(strings.TrimSpace(string(data.AuthUser)), `"`)
			if u != "null" {
				info.AuthUser = u
			}
		}
		if data.XSRFToken != nil {
			info.XSRFToken = *data.XSRFToken
		}
		if data.GeminiBL != nil {
			info.GeminiBL = *data.GeminiBL
		}
		if strings.TrimSpace(info.Cookie) == "" {
			var kv map[string]any
			if err := json.Unmarshal([]byte(content), &kv); err == nil && len(kv) > 0 {
				sanitizer := strings.NewReplacer("\r", "", "\n", "")
				keys := make([]string, 0, len(kv))
				for k := range kv {
					switch strings.ToLower(strings.TrimSpace(k)) {
					case "cookie", "auth_user", "xsrf_token", "gemini_bl":
						continue
					}
					keys = append(keys, k)
				}
				sort.Strings(keys)
				pairs := make([]string, 0, len(keys))
				for _, k := range keys {
					val, ok := kv[k].(string)
					if !ok || strings.TrimSpace(k) == "" {
						continue
					}
					pairs = append(pairs, strings.TrimSpace(k)+"="+sanitizer.Replace(val))
				}
				if len(pairs) > 0 {
					info.Cookie = strings.Join(pairs, "; ")
				}
			}
		}

	case strings.HasPrefix(content, "["):
		var cookies []browserCookie
		if err := json.Unmarshal([]byte(content), &cookies); err != nil {
			return CookieInfo{}, fmt.Errorf("invalid cookie JSON array: %w", err)
		}
		sanitizer := strings.NewReplacer("\r", "", "\n", "")
		pairs := make([]string, 0, len(cookies))
		idxByName := make(map[string]int, len(cookies))
		for _, bc := range cookies {
			if !isGoogleCookieDomain(bc.Domain) {
				continue
			}
			name := strings.TrimSpace(bc.Name)
			if name == "" {
				continue
			}
			val := sanitizer.Replace(bc.Value)
			pair := name + "=" + val
			if idx, exists := idxByName[name]; exists {
				pairs[idx] = pair
			} else {
				idxByName[name] = len(pairs)
				pairs = append(pairs, pair)
			}
		}
		info.Cookie = strings.Join(pairs, "; ")

	default:
		trimmed := strings.TrimSpace(content)
		if len(trimmed) >= 7 && strings.EqualFold(trimmed[:7], "cookie:") {
			trimmed = strings.TrimSpace(trimmed[7:])
		}
		info.Cookie = trimmed
	}

	if info.SAPISID == "" && info.Cookie != "" {
		for _, pair := range strings.Split(info.Cookie, ";") {
			parts := strings.SplitN(strings.TrimSpace(pair), "=", 2)
			if len(parts) == 2 && parts[0] == "SAPISID" {
				info.SAPISID = parts[1]
				break
			}
		}
	}

	return info, nil
}

func SAPISIDHash(sapisid string) string {
	if sapisid == "" {
		return ""
	}
	ts := time.Now().Unix()
	input := fmt.Sprintf("%d %s https://gemini.google.com", ts, sapisid)
	h := sha1.Sum([]byte(input))
	return fmt.Sprintf("SAPISIDHASH %d_%s", ts, hex.EncodeToString(h[:]))
}

func AccountPrefix(authUser string) string {
	if authUser == "" {
		return ""
	}
	return "/u/" + authUser
}
