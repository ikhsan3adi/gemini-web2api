package gemini

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"time"
)

// ErrNoUsage means the usage page carried no limits: signed out, or its format changed.
var ErrNoUsage = errors.New("usage page carries no limits")

// UsageWindow is one rolling limit of an account. Used is a fraction, 1 when the limit is reached.
type UsageWindow struct {
	Used     float64
	ResetsAt time.Time
}

// Usage holds the limits shown on gemini.google.com/usage.
type Usage struct {
	FiveHour UsageWindow
	Weekly   UsageWindow
}

// The page embeds its data as JSON inside a script string, so quotes may carry any number of backslashes.
var reUsagePool = regexp.MustCompile(`poolType\\*":\\*"(GXU_FIVE_HOURLY|GXU_WEEKLY)\\*",\\*"percentageUsed\\*":([0-9.eE+-]+)[^{}]*(?:\{\\*"windowRefreshesAt\\*":\\*"([^"\\]+))?`)

// FetchUsage reads how much of its five-hour and weekly limits the account has used.
func (c *Client) FetchUsage(ctx context.Context) (Usage, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	info, err := c.Cookies.Load()
	if err != nil {
		return Usage{}, err
	}
	if info.Cookie == "" {
		return Usage{}, ErrNoUsage
	}
	authUser := c.Cfg.AuthUser
	if authUser == "" {
		authUser = info.AuthUser
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("https://gemini.google.com%s/usage", AccountPrefix(authUser)), nil)
	if err != nil {
		return Usage{}, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36")
	req.Header.Set("Cookie", info.Cookie)

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return Usage{}, fmt.Errorf("usage request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return Usage{}, fmt.Errorf("usage page returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return Usage{}, fmt.Errorf("usage read failed: %w", err)
	}
	return parseUsage(body)
}

func parseUsage(page []byte) (Usage, error) {
	var u Usage
	var haveFiveHour, haveWeekly bool
	for _, m := range reUsagePool.FindAllSubmatch(page, -1) {
		used, err := strconv.ParseFloat(string(m[2]), 64)
		if err != nil {
			continue
		}
		w := UsageWindow{Used: used}
		if t, err := time.Parse(time.RFC3339Nano, string(m[3])); err == nil {
			w.ResetsAt = t
		}
		if string(m[1]) == "GXU_WEEKLY" {
			u.Weekly, haveWeekly = w, true
		} else {
			u.FiveHour, haveFiveHour = w, true
		}
	}
	if !haveFiveHour || !haveWeekly {
		return Usage{}, ErrNoUsage
	}
	return u, nil
}
