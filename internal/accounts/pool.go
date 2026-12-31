package accounts

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ikhsan3adi/gemini-web2api/internal/config"
	"github.com/ikhsan3adi/gemini-web2api/internal/gemini"
	"github.com/ikhsan3adi/gemini-web2api/internal/models"
	"github.com/ikhsan3adi/gemini-web2api/internal/multimodal"
)

const (
	StrategyRoundRobin   = "round_robin"
	StrategyLeastUsed    = "least_used"
	StrategyFailover     = "failover"
	StrategyMostHeadroom = "most_headroom"

	SourceStore      = "store"
	SourceConfig     = "config"
	SourceCookieFile = "cookie_file"
	SourceAnonymous  = "anonymous"
)

var (
	ErrNotFound          = errors.New("account not found")
	ErrReadOnly          = errors.New("account comes from config or cookie_file and is read-only")
	ErrDuplicate         = errors.New("an account with this label or id already exists")
	ErrNoEnabledAccounts = errors.New("no enabled accounts available")
	ErrAllAccountsTried  = errors.New("all enabled accounts failed")
)

type accountStats struct {
	mu               sync.Mutex
	requests         int64
	successes        int64
	failures         int64
	consecutiveFails int
	inFlight         int
	lastUsedAt       time.Time
	lastOKAt         time.Time
	lastErrorAt      time.Time
	lastError        string
	cooldownUntil    time.Time
	throttled        int // answers still needed before the account is trusted again; 0 when Google does not throttle it

	usage              gemini.Usage
	usageAt            time.Time
	usageRequests      int64 // value of requests that the reading already covers
	usageTriedAt       time.Time
	usageTriedRequests int64
}

type Account struct {
	// Immutable after construction; updates replace the *Account entry in Pool.accounts.
	Record   AccountRecord
	Source   string
	ReadOnly bool
	Client   *gemini.Client
	Tokens   *multimodal.TokenCache

	stats *accountStats
}

type AccountView struct {
	ID                   string   `json:"id"`
	Label                string   `json:"label"`
	Source               string   `json:"source"`
	ReadOnly             bool     `json:"readonly"`
	Enabled              bool     `json:"enabled"`
	Status               string   `json:"status"`
	AuthUser             string   `json:"auth_user"`
	Proxy                string   `json:"proxy"`
	CookieFile           string   `json:"cookie_file"`
	CookieConfigured     bool     `json:"cookie_configured"`
	CookieCount          int      `json:"cookie_count"`
	HasSAPISID           bool     `json:"has_sapisid"`
	Has1PSID             bool     `json:"has_1psid"`
	CookiePreview        string   `json:"cookie_preview"`
	Note                 string   `json:"note"`
	Requests             int64    `json:"requests"`
	Successes            int64    `json:"successes"`
	Failures             int64    `json:"failures"`
	ConsecutiveFails     int      `json:"consecutive_fails"`
	InFlight             int      `json:"in_flight"`
	LastUsedAt           string   `json:"last_used_at"`
	LastOKAt             string   `json:"last_ok_at"`
	LastErrorAt          string   `json:"last_error_at"`
	LastError            string   `json:"last_error"`
	CooldownUntil        string   `json:"cooldown_until"`
	CooldownRemainingSec int64    `json:"cooldown_remaining_sec"`
	FiveHourUsed         *float64 `json:"five_hour_used"`
	FiveHourResetsAt     string   `json:"five_hour_resets_at"`
	WeeklyUsed           *float64 `json:"weekly_used"`
	WeeklyResetsAt       string   `json:"weekly_resets_at"`
	UsageCheckedAt       string   `json:"usage_checked_at"`
	DiscoveredModels     []string `json:"discovered_models"`
	CreatedAt            string   `json:"created_at"`
	UpdatedAt            string   `json:"updated_at"`
}

type PoolCounts struct {
	Total    int `json:"total"`
	Enabled  int `json:"enabled"`
	Healthy  int `json:"healthy"`
	Cooldown int `json:"cooldown"`
	Disabled int `json:"disabled"`
	Error    int `json:"error"`
}

type PoolStats struct {
	Requests  int64 `json:"requests"`
	Successes int64 `json:"successes"`
	Failures  int64 `json:"failures"`
}

type PoolView struct {
	Strategy     string     `json:"strategy"`
	CooldownSec  int        `json:"cooldown_sec"`
	StorePath    string     `json:"store_path"`
	AuthRequired bool       `json:"auth_required"`
	Counts       PoolCounts `json:"counts"`
	Stats        PoolStats  `json:"stats"`
	Version      string     `json:"version"`
}

type AccountInput struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Cookie     string `json:"cookie"`
	CookieFile string `json:"cookie_file"`
	AuthUser   string `json:"auth_user"`
	Proxy      string `json:"proxy"`
	Enabled    *bool  `json:"enabled"`
	Note       string `json:"note"`
}

type AccountPatch struct {
	Label      *string `json:"label"`
	Cookie     *string `json:"cookie"`
	CookieFile *string `json:"cookie_file"`
	AuthUser   *string `json:"auth_user"`
	Proxy      *string `json:"proxy"`
	Enabled    *bool   `json:"enabled"`
	Note       *string `json:"note"`
}

type SyncInput struct {
	ID          string          `json:"id"`
	Label       string          `json:"label"`
	Cookie      string          `json:"cookie"`
	AuthUser    string          `json:"auth_user"`
	AuthUserAlt json.RawMessage `json:"authuser"`
	Proxy       *string         `json:"proxy"`
	Note        *string         `json:"note"`
}

type TestResult struct {
	OK               bool        `json:"ok"`
	LatencyMS        int64       `json:"latency_ms"`
	BL               string      `json:"bl"`
	HasXSRF          bool        `json:"has_xsrf"`
	DiscoveredModels []string    `json:"discovered_models"`
	Account          AccountView `json:"account"`
	Error            string      `json:"error"`
}

type Pool struct {
	mu          sync.RWMutex
	cfg         config.Config
	storePath   string
	strategy    string
	cooldownSec int
	logf        func(format string, args ...any)
	now         func() time.Time
	fetchUsage  func(context.Context, *Account) (gemini.Usage, error)

	accounts  []*Account
	anonymous *Account
	rrIndex   uint64

	changeMu sync.Mutex
	change   chan struct{}
}

func ValidStrategy(s string) bool {
	switch s {
	case StrategyRoundRobin, StrategyLeastUsed, StrategyFailover, StrategyMostHeadroom:
		return true
	default:
		return false
	}
}

func ValidateProxyURL(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid proxy URL: %w", err)
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "socks5", "socks5h":
	default:
		return fmt.Errorf("unsupported proxy scheme %q (use http, https, or socks5)", u.Scheme)
	}
	if u.Host == "" {
		return errors.New("proxy URL must include host")
	}
	return nil
}

func createTokenHTTPClient(proxyStr string) *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSHandshakeTimeout = 10 * time.Second
	if proxyStr != "" {
		if proxyURL, err := url.Parse(proxyStr); err == nil {
			transport.Proxy = http.ProxyURL(proxyURL)
		}
		transport.IdleConnTimeout = 20 * time.Second
	} else {
		transport.Proxy = http.ProxyFromEnvironment
		transport.IdleConnTimeout = 30 * time.Second
	}
	return &http.Client{
		Transport: transport,
		Timeout:   30 * time.Second,
	}
}

func buildRuntime(baseCfg config.Config, rec AccountRecord, logf func(string, ...any)) (*gemini.Client, *multimodal.TokenCache, error) {
	if err := ValidateProxyURL(rec.Proxy); err != nil {
		return nil, nil, err
	}

	accCfg := baseCfg
	if rec.AuthUser != "" {
		accCfg.AuthUser = rec.AuthUser
	}
	if rec.Proxy != "" {
		accCfg.Proxy = rec.Proxy
	}

	var inlineCache *gemini.CookieCache
	if strings.TrimSpace(rec.Cookie) != "" {
		accCfg.CookieFile = ""
		cache, err := gemini.NewInlineCookieCache(rec.Cookie)
		if err != nil {
			return nil, nil, fmt.Errorf("invalid cookie: %w", err)
		}
		inlineCache = cache
	} else {
		accCfg.CookieFile = rec.CookieFile
	}

	client := gemini.NewClient(accCfg)
	if inlineCache != nil {
		client.Cookies = inlineCache
	}
	if logf != nil {
		label := rec.Label
		if label == "" {
			label = rec.ID
		}
		client.Logf = func(format string, args ...any) {
			logf("[%s] "+format, append([]any{label}, args...)...)
		}
	}

	tokenClient := createTokenHTTPClient(accCfg.Proxy)
	tokens := multimodal.NewTokenCache(accCfg, client.Cookies, tokenClient)
	return client, tokens, nil
}

func NewPool(cfg config.Config, storePath string, logf func(string, ...any)) (*Pool, error) {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	strategy := cfg.AccountStrategy
	if !ValidStrategy(strategy) {
		strategy = StrategyRoundRobin
	}
	cooldownSec := cfg.AccountCooldownSec
	if cooldownSec < 0 {
		cooldownSec = 60
	}

	anonCfg := cfg
	anonCfg.CookieFile = ""
	anonClient := gemini.NewClient(anonCfg)
	anonTokens := multimodal.NewTokenCache(anonCfg, anonClient.Cookies, createTokenHTTPClient(anonCfg.Proxy))
	anon := &Account{
		Record: AccountRecord{
			ID:      "anonymous",
			Label:   "anonymous",
			Enabled: true,
		},
		Source:   SourceAnonymous,
		ReadOnly: true,
		Client:   anonClient,
		Tokens:   anonTokens,
		stats:    &accountStats{},
	}

	p := &Pool{
		cfg:         cfg,
		storePath:   storePath,
		strategy:    strategy,
		cooldownSec: cooldownSec,
		logf:        logf,
		now:         time.Now,
		fetchUsage: func(ctx context.Context, acc *Account) (gemini.Usage, error) {
			return acc.Client.FetchUsage(ctx)
		},
		anonymous: anon,
	}

	seenID := make(map[string]bool)
	seenLabel := make(map[string]bool)

	addEntry := func(rec AccountRecord, source string, readOnly bool) error {
		rec.ID = strings.TrimSpace(rec.ID)
		rec.Label = strings.TrimSpace(rec.Label)
		if rec.ID == "" {
			rec.ID = newAccountID()
		}
		if rec.Label == "" {
			rec.Label = rec.ID
		}
		lk := strings.ToLower(rec.Label)
		if seenID[rec.ID] || seenLabel[lk] {
			return nil
		}
		client, tokens, err := buildRuntime(cfg, rec, logf)
		if err != nil {
			return err
		}
		seenID[rec.ID] = true
		seenLabel[lk] = true
		p.accounts = append(p.accounts, &Account{
			Record:   rec,
			Source:   source,
			ReadOnly: readOnly,
			Client:   client,
			Tokens:   tokens,
			stats:    &accountStats{},
		})
		return nil
	}

	if strings.TrimSpace(storePath) != "" {
		sf, existed, err := loadStore(storePath)
		if err != nil {
			return nil, err
		}
		if existed && ValidStrategy(sf.Strategy) {
			p.strategy = sf.Strategy
		}
		for _, rec := range sf.Accounts {
			if err := addEntry(rec, SourceStore, false); err != nil {
				logf("Skipping invalid stored account %q: %v", rec.Label, err)
			}
		}
	}

	for i, ac := range cfg.Accounts {
		enabled := true
		if ac.Enabled != nil {
			enabled = *ac.Enabled
		}
		id := strings.TrimSpace(ac.ID)
		if id == "" {
			id = fmt.Sprintf("cfg_%d", i+1)
		}
		label := strings.TrimSpace(ac.Label)
		if label == "" {
			label = id
		}
		rec := AccountRecord{
			ID:         id,
			Label:      label,
			CookieFile: strings.TrimSpace(ac.CookieFile),
			Cookie:     strings.TrimSpace(ac.Cookie),
			AuthUser:   strings.TrimSpace(ac.AuthUser),
			Proxy:      strings.TrimSpace(ac.Proxy),
			Enabled:    enabled,
			Note:       strings.TrimSpace(ac.Note),
		}
		if err := addEntry(rec, SourceConfig, true); err != nil {
			logf("Skipping invalid config account %q: %v", rec.Label, err)
		}
	}

	if len(p.accounts) == 0 && strings.TrimSpace(cfg.CookieFile) != "" {
		rec := AccountRecord{
			ID:         "default",
			Label:      "default",
			CookieFile: strings.TrimSpace(cfg.CookieFile),
			AuthUser:   strings.TrimSpace(cfg.AuthUser),
			Proxy:      strings.TrimSpace(cfg.Proxy),
			Enabled:    true,
		}
		if err := addEntry(rec, SourceCookieFile, true); err != nil {
			logf("Failed to initialize default cookie account: %v", err)
		}
	}

	return p, nil
}

func newAccountID() string {
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("acc_%d", time.Now().UnixNano())
	}
	return "acc_" + hex.EncodeToString(b)
}

func (p *Pool) PrimaryClient() *gemini.Client {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if len(p.accounts) > 0 {
		return p.accounts[0].Client
	}
	return p.anonymous.Client
}

func (p *Pool) PrimaryTokens() *multimodal.TokenCache {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if len(p.accounts) > 0 {
		return p.accounts[0].Tokens
	}
	return p.anonymous.Tokens
}

func (p *Pool) HasConfiguredAccounts() bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return len(p.accounts) > 0
}

func (p *Pool) EnabledCount() int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if len(p.accounts) == 0 {
		return 1
	}
	n := 0
	for _, acc := range p.accounts {
		if acc.Record.Enabled {
			n++
		}
	}
	return n
}

func (p *Pool) HasActiveCookies() bool {
	p.mu.RLock()
	list := make([]*Account, len(p.accounts))
	copy(list, p.accounts)
	anon := p.anonymous
	p.mu.RUnlock()

	if len(list) == 0 {
		if anon.Client != nil && anon.Client.Cookies != nil {
			info, err := anon.Client.Cookies.Load()
			return err == nil && info.Cookie != ""
		}
		return false
	}

	for _, acc := range list {
		if !acc.Record.Enabled || acc.Client == nil || acc.Client.Cookies == nil {
			continue
		}
		info, err := acc.Client.Cookies.Load()
		if err == nil && info.Cookie != "" {
			return true
		}
	}
	return false
}

func (p *Pool) Warmup() {
	p.mu.RLock()
	targets := make([]*Account, 0, len(p.accounts))
	for _, acc := range p.accounts {
		if acc.Record.Enabled {
			targets = append(targets, acc)
		}
	}
	if len(targets) == 0 {
		targets = append(targets, p.anonymous)
	}
	p.mu.RUnlock()

	const maxWorkers = 4
	sem := make(chan struct{}, maxWorkers)
	var wg sync.WaitGroup
	for _, acc := range targets {
		wg.Add(1)
		sem <- struct{}{}
		go func(a *Account) {
			defer wg.Done()
			defer func() { <-sem }()
			if newBL, changed, err := a.Client.UpdateBLIfNeeded(); err != nil {
				p.logf("[%s] BL auto-update failed (non-fatal): %v", a.Record.Label, err)
			} else if changed {
				p.logf("[%s] BL auto-updated: %s", a.Record.Label, newBL)
			}
			a.Client.EnsureModelsDiscovered()
		}(acc)
	}
	wg.Wait()
}

func (p *Pool) DiscoveredModels() []gemini.DiscoveredModel {
	p.mu.RLock()
	targets := make([]*Account, 0, len(p.accounts))
	for _, acc := range p.accounts {
		if acc.Record.Enabled {
			targets = append(targets, acc)
		}
	}
	if len(targets) == 0 {
		targets = append(targets, p.anonymous)
	}
	p.mu.RUnlock()

	seen := make(map[string]bool)
	var out []gemini.DiscoveredModel
	for _, acc := range targets {
		if acc.Client == nil {
			continue
		}
		for _, dm := range acc.Client.DiscoveredModels() {
			key := dm.ID
			if key == "" {
				key = dm.Category + ":" + dm.Display
			}
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, dm)
		}
	}
	return out
}

func (p *Pool) Select(preferredID string, exclude map[string]bool) (*Account, func(), error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	now := p.now()
	if len(p.accounts) == 0 {
		if exclude != nil && exclude[p.anonymous.Record.ID] {
			return nil, func() {}, ErrAllAccountsTried
		}
		if left := p.anonymous.restLeft(now); left > 0 {
			return nil, func() {}, &ThrottledError{RetryAfter: left}
		}
		return p.anonymous, p.acquireLocked(p.anonymous, now), nil
	}

	var preferred *Account
	if preferredID != "" && (exclude == nil || !exclude[preferredID]) {
		for _, acc := range p.accounts {
			if acc.Record.ID == preferredID && acc.Record.Enabled {
				acc.stats.mu.Lock()
				cooled := !acc.stats.cooldownUntil.IsZero() && now.Before(acc.stats.cooldownUntil)
				acc.stats.mu.Unlock()
				if !cooled && acc.restLeft(now) == 0 {
					preferred = acc
				}
				break
			}
		}
	}
	if preferred != nil && p.strategy != StrategyMostHeadroom {
		return preferred, p.acquireLocked(preferred, now), nil
	}

	var ready []*Account
	var cooled []*Account
	var restLeft time.Duration // of the throttled account that is usable first
	enabledTotal := 0
	for _, acc := range p.accounts {
		if !acc.Record.Enabled {
			continue
		}
		enabledTotal++
		if exclude != nil && exclude[acc.Record.ID] {
			continue
		}
		if left := acc.restLeft(now); left > 0 {
			if restLeft == 0 || left < restLeft {
				restLeft = left
			}
			continue
		}
		acc.stats.mu.Lock()
		inCooldown := !acc.stats.cooldownUntil.IsZero() && now.Before(acc.stats.cooldownUntil)
		acc.stats.mu.Unlock()
		if inCooldown {
			cooled = append(cooled, acc)
		} else {
			ready = append(ready, acc)
		}
	}

	if enabledTotal == 0 {
		return nil, func() {}, ErrNoEnabledAccounts
	}

	var chosen *Account
	if len(ready) > 0 {
		switch p.strategy {
		case StrategyFailover:
			chosen = ready[0]
		case StrategyLeastUsed:
			chosen = pickLeastUsed(ready)
		case StrategyMostHeadroom:
			chosen = pickMostHeadroom(ready, now, preferred == nil)
			if preferred != nil && !shouldMove(preferred, chosen, now) {
				chosen = preferred
			}
		default:
			idx := p.rrIndex % uint64(len(ready))
			p.rrIndex++
			chosen = ready[idx]
		}
	} else if len(cooled) > 0 {
		chosen = pickEarliestCooldown(cooled)
	} else if restLeft > 0 {
		return nil, func() {}, &ThrottledError{RetryAfter: restLeft}
	} else {
		return nil, func() {}, ErrAllAccountsTried
	}

	return chosen, p.acquireLocked(chosen, now), nil
}

func (p *Pool) acquireLocked(acc *Account, now time.Time) func() {
	st := acc.stats
	st.mu.Lock()
	st.inFlight++
	st.requests++
	st.lastUsedAt = now
	st.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			st.mu.Lock()
			if st.inFlight > 0 {
				st.inFlight--
			}
			st.mu.Unlock()
			p.announce()
		})
	}
}

func pickLeastUsed(candidates []*Account) *Account {
	best := candidates[0]
	best.stats.mu.Lock()
	bestInFlight, bestUsed := best.stats.inFlight, best.stats.lastUsedAt
	best.stats.mu.Unlock()

	for _, c := range candidates[1:] {
		c.stats.mu.Lock()
		inFlight, lastUsed := c.stats.inFlight, c.stats.lastUsedAt
		c.stats.mu.Unlock()
		if inFlight < bestInFlight || (inFlight == bestInFlight && lastUsed.Before(bestUsed)) {
			best = c
			bestInFlight = inFlight
			bestUsed = lastUsed
		}
	}
	return best
}

func pickEarliestCooldown(candidates []*Account) *Account {
	best := candidates[0]
	best.stats.mu.Lock()
	bestUntil := best.stats.cooldownUntil
	best.stats.mu.Unlock()

	for _, c := range candidates[1:] {
		c.stats.mu.Lock()
		until := c.stats.cooldownUntil
		c.stats.mu.Unlock()
		if until.Before(bestUntil) {
			best = c
			bestUntil = until
		}
	}
	return best
}

func ShouldFailover(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	var ue *gemini.UpstreamError
	if !errors.As(err, &ue) {
		return false
	}
	switch ue.Kind {
	case "transport", "downgrade":
		return true
	case "http":
		return ue.Status == http.StatusTooManyRequests ||
			ue.Status == http.StatusFound ||
			ue.Status == http.StatusMovedPermanently ||
			ue.Status == http.StatusUnauthorized ||
			ue.Status == http.StatusForbidden ||
			ue.Status >= http.StatusInternalServerError
	case "bard":
		// Upstream rejects per account: 1095 keeps coming back on one while others answer the same request.
		return strings.Contains(ue.Msg, "BardErrorInfo [")
	default:
		return false
	}
}

func (p *Pool) MarkSuccess(id string) {
	acc := p.getByID(id)
	if acc == nil {
		return
	}
	now := p.now()
	acc.stats.mu.Lock()
	acc.stats.successes++
	acc.stats.consecutiveFails = 0
	acc.stats.lastOKAt = now
	acc.stats.lastError = ""
	if acc.stats.throttled == 0 || !now.Before(acc.stats.cooldownUntil) { // else sent before the account was throttled
		acc.stats.cooldownUntil = time.Time{}
		acc.stats.throttled = max(0, acc.stats.throttled-1)
	}
	acc.stats.mu.Unlock()
}

func (p *Pool) MarkFailure(id string, err error) {
	if errors.Is(err, context.Canceled) {
		return
	}
	acc := p.getByID(id)
	if acc == nil || err == nil {
		return
	}
	now := p.now()
	p.mu.RLock()
	baseSec := p.cooldownSec
	p.mu.RUnlock()

	acc.stats.mu.Lock()
	acc.stats.failures++
	acc.stats.consecutiveFails++
	acc.stats.lastErrorAt = now
	acc.stats.lastError = err.Error()
	if IsThrottled(err) {
		acc.stats.throttled = throttleAnswers
		acc.stats.cooldownUntil = now.Add(throttleRest)
	} else if until := now.Add(computeCooldown(baseSec, acc.stats.consecutiveFails, err)); until.After(now) && until.After(acc.stats.cooldownUntil) {
		acc.stats.cooldownUntil = until
	}
	acc.stats.mu.Unlock()
}

func computeCooldown(baseSec int, consecutive int, err error) time.Duration {
	if baseSec <= 0 {
		return 0
	}
	var ue *gemini.UpstreamError
	if !errors.As(err, &ue) {
		return 0
	}
	maxSec := baseSec * 10
	if maxSec < 600 {
		maxSec = 600
	}
	switch ue.Kind {
	case "http":
		switch {
		case ue.Status == http.StatusTooManyRequests || ue.Status == http.StatusFound || ue.Status == http.StatusMovedPermanently:
			shift := consecutive - 1
			if shift < 0 {
				shift = 0
			}
			if shift > 4 {
				shift = 4
			}
			sec := int(float64(baseSec) * math.Pow(2, float64(shift)))
			if sec > maxSec {
				sec = maxSec
			}
			return time.Duration(sec) * time.Second
		case ue.Status == http.StatusUnauthorized || ue.Status == http.StatusForbidden:
			sec := 300
			if baseSec > sec {
				sec = baseSec
			}
			return time.Duration(sec) * time.Second
		case ue.Status >= http.StatusInternalServerError:
			step := min(baseSec, 30)
			return time.Duration(step*min(consecutive, 5)) * time.Second
		}
	case "transport":
		step := min(baseSec, 30)
		return time.Duration(step*min(consecutive, 5)) * time.Second
	case "bard", "downgrade":
		if ShouldFailover(err) {
			return time.Duration(min(baseSec*consecutive, maxSec)) * time.Second
		}
	}
	return 0
}

func (p *Pool) getByID(id string) *Account {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if id == p.anonymous.Record.ID {
		return p.anonymous
	}
	for _, acc := range p.accounts {
		if acc.Record.ID == id {
			return acc
		}
	}
	return nil
}

func (p *Pool) FindByIDOrLabel(ref string) (*Account, bool) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil, false
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	for _, acc := range p.accounts {
		if acc.Record.ID == ref || strings.EqualFold(acc.Record.Label, ref) {
			return acc, true
		}
	}
	return nil, false
}

func (p *Pool) viewOf(acc *Account, now time.Time) AccountView {
	var summary gemini.CookieSummary
	if acc.Client != nil && acc.Client.Cookies != nil {
		if info, err := acc.Client.Cookies.Load(); err == nil {
			summary = gemini.SummarizeCookieInfo(info)
		}
	}

	var discovered []string
	if acc.Client != nil {
		seen := make(map[string]bool)
		for _, dm := range acc.Client.DiscoveredModels() {
			name, ok := models.DynamicNameFromModel(dm.Category, dm.Display)
			if !ok {
				name = dm.Display
			}
			if name != "" && !seen[name] {
				seen[name] = true
				discovered = append(discovered, name)
			}
		}
		sort.Strings(discovered)
	}
	if discovered == nil {
		discovered = []string{}
	}

	acc.stats.mu.Lock()
	reqs := acc.stats.requests
	oks := acc.stats.successes
	fails := acc.stats.failures
	consec := acc.stats.consecutiveFails
	inFlight := acc.stats.inFlight
	lastUsed := acc.stats.lastUsedAt
	lastOK := acc.stats.lastOKAt
	lastErrAt := acc.stats.lastErrorAt
	lastErr := acc.stats.lastError
	cdUntil := acc.stats.cooldownUntil
	usage, usageAt := acc.stats.usage, acc.stats.usageAt
	acc.stats.mu.Unlock()

	var fiveHourUsed, weeklyUsed *float64
	if !usageAt.IsZero() {
		fiveHourUsed, weeklyUsed = &usage.FiveHour.Used, &usage.Weekly.Used
	}

	var cdRem int64
	if !cdUntil.IsZero() && now.Before(cdUntil) {
		cdRem = int64(math.Ceil(cdUntil.Sub(now).Seconds()))
	}

	status := "idle"
	switch {
	case !acc.Record.Enabled:
		status = "disabled"
	case cdRem > 0:
		status = "cooldown"
	case consec >= 3 || (lastErr != "" && lastOK.Before(lastErrAt)):
		status = "error"
	case !lastOK.IsZero() || summary.Configured:
		status = "healthy"
	}

	fmtTime := func(t time.Time) string {
		if t.IsZero() {
			return ""
		}
		return t.UTC().Format(time.RFC3339)
	}

	return AccountView{
		ID:                   acc.Record.ID,
		Label:                acc.Record.Label,
		Source:               acc.Source,
		ReadOnly:             acc.ReadOnly,
		Enabled:              acc.Record.Enabled,
		Status:               status,
		AuthUser:             acc.Record.AuthUser,
		Proxy:                acc.Record.Proxy,
		CookieFile:           acc.Record.CookieFile,
		CookieConfigured:     summary.Configured,
		CookieCount:          summary.Count,
		HasSAPISID:           summary.HasSAPISID,
		Has1PSID:             summary.Has1PSID,
		CookiePreview:        summary.Preview,
		Note:                 acc.Record.Note,
		Requests:             reqs,
		Successes:            oks,
		Failures:             fails,
		ConsecutiveFails:     consec,
		InFlight:             inFlight,
		LastUsedAt:           fmtTime(lastUsed),
		LastOKAt:             fmtTime(lastOK),
		LastErrorAt:          fmtTime(lastErrAt),
		LastError:            lastErr,
		CooldownUntil:        fmtTime(cdUntil),
		CooldownRemainingSec: cdRem,
		FiveHourUsed:         fiveHourUsed,
		FiveHourResetsAt:     fmtTime(usage.FiveHour.ResetsAt),
		WeeklyUsed:           weeklyUsed,
		WeeklyResetsAt:       fmtTime(usage.Weekly.ResetsAt),
		UsageCheckedAt:       fmtTime(usageAt),
		DiscoveredModels:     discovered,
		CreatedAt:            acc.Record.CreatedAt,
		UpdatedAt:            acc.Record.UpdatedAt,
	}
}

func (p *Pool) List() []AccountView {
	p.mu.RLock()
	list := make([]*Account, len(p.accounts))
	copy(list, p.accounts)
	p.mu.RUnlock()

	now := p.now()
	out := make([]AccountView, 0, len(list))
	for _, acc := range list {
		out = append(out, p.viewOf(acc, now))
	}
	return out
}

func (p *Pool) PoolStatus(version string, authRequired bool) PoolView {
	views := p.List()

	p.mu.RLock()
	strategy := p.strategy
	cooldownSec := p.cooldownSec
	storePath := p.storePath
	p.mu.RUnlock()

	var counts PoolCounts
	var stats PoolStats
	counts.Total = len(views)
	for _, v := range views {
		if v.Enabled {
			counts.Enabled++
		}
		switch v.Status {
		case "healthy", "idle":
			if v.Enabled {
				counts.Healthy++
			}
		case "cooldown":
			counts.Cooldown++
		case "disabled":
			counts.Disabled++
		case "error":
			counts.Error++
		}
		stats.Requests += v.Requests
		stats.Successes += v.Successes
		stats.Failures += v.Failures
	}

	return PoolView{
		Strategy:     strategy,
		CooldownSec:  cooldownSec,
		StorePath:    storePath,
		AuthRequired: authRequired,
		Counts:       counts,
		Stats:        stats,
		Version:      version,
	}
}

func (p *Pool) persistLocked() error {
	if strings.TrimSpace(p.storePath) == "" {
		return errors.New("accounts_file is not configured")
	}
	var records []AccountRecord
	for _, acc := range p.accounts {
		if acc.Source == SourceStore {
			records = append(records, acc.Record)
		}
	}
	return saveStoreAtomic(p.storePath, storeFile{
		Version:  storeVersion,
		Strategy: p.strategy,
		Accounts: records,
	})
}

func (p *Pool) SetStrategy(strategy string) error {
	strategy = strings.TrimSpace(strategy)
	if !ValidStrategy(strategy) {
		return fmt.Errorf("invalid strategy %q (valid: round_robin, least_used, failover, most_headroom)", strategy)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	prev := p.strategy
	p.strategy = strategy
	if strings.TrimSpace(p.storePath) != "" {
		if err := p.persistLocked(); err != nil {
			p.strategy = prev
			return err
		}
	}
	return nil
}

func (p *Pool) Add(in AccountInput) (AccountView, error) {
	label := strings.TrimSpace(in.Label)
	if label == "" {
		return AccountView{}, errors.New("label is required")
	}
	rawCookie := strings.TrimSpace(in.Cookie)
	cookieFile := strings.TrimSpace(in.CookieFile)
	if rawCookie == "" && cookieFile == "" {
		return AccountView{}, errors.New("either cookie or cookie_file is required")
	}
	if rawCookie != "" {
		info, err := gemini.ParseCookieContent(rawCookie)
		if err != nil {
			return AccountView{}, fmt.Errorf("invalid cookie format: %w", err)
		}
		if strings.TrimSpace(info.Cookie) == "" {
			return AccountView{}, errors.New("cookie contains no valid Google cookies")
		}
		if strings.TrimSpace(in.AuthUser) == "" && info.AuthUser != "" {
			in.AuthUser = info.AuthUser
		}
	}
	if err := ValidateProxyURL(in.Proxy); err != nil {
		return AccountView{}, err
	}

	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	id := strings.TrimSpace(in.ID)
	if id == "" {
		id = newAccountID()
	}

	nowStr := p.now().UTC().Format(time.RFC3339)
	rec := AccountRecord{
		ID:         id,
		Label:      label,
		Cookie:     rawCookie,
		CookieFile: cookieFile,
		AuthUser:   strings.TrimSpace(in.AuthUser),
		Proxy:      strings.TrimSpace(in.Proxy),
		Enabled:    enabled,
		Note:       strings.TrimSpace(in.Note),
		CreatedAt:  nowStr,
		UpdatedAt:  nowStr,
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	for _, existing := range p.accounts {
		if existing.Record.ID == rec.ID || strings.EqualFold(existing.Record.Label, rec.Label) {
			return AccountView{}, ErrDuplicate
		}
	}

	client, tokens, err := buildRuntime(p.cfg, rec, p.logf)
	if err != nil {
		return AccountView{}, err
	}

	acc := &Account{
		Record:   rec,
		Source:   SourceStore,
		ReadOnly: false,
		Client:   client,
		Tokens:   tokens,
		stats:    &accountStats{},
	}

	p.accounts = append(p.accounts, acc)
	if err := p.persistLocked(); err != nil {
		p.accounts = p.accounts[:len(p.accounts)-1]
		return AccountView{}, err
	}
	p.announce()

	return p.viewOf(acc, p.now()), nil
}

func (p *Pool) Update(id string, patch AccountPatch) (AccountView, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	targetIdx := -1
	var target *Account
	for i, acc := range p.accounts {
		if acc.Record.ID == id {
			targetIdx = i
			target = acc
			break
		}
	}
	if target == nil {
		return AccountView{}, ErrNotFound
	}
	if target.ReadOnly {
		return AccountView{}, ErrReadOnly
	}

	next := target.Record
	if patch.Label != nil {
		lbl := strings.TrimSpace(*patch.Label)
		if lbl == "" {
			return AccountView{}, errors.New("label cannot be empty")
		}
		for _, other := range p.accounts {
			if other != target && strings.EqualFold(other.Record.Label, lbl) {
				return AccountView{}, ErrDuplicate
			}
		}
		next.Label = lbl
	}

	cookieChanged := false
	cookieAuthUser := ""
	if patch.Cookie != nil && strings.TrimSpace(*patch.Cookie) != "" {
		raw := strings.TrimSpace(*patch.Cookie)
		info, err := gemini.ParseCookieContent(raw)
		if err != nil {
			return AccountView{}, fmt.Errorf("invalid cookie format: %w", err)
		}
		if strings.TrimSpace(info.Cookie) == "" {
			return AccountView{}, errors.New("cookie contains no valid Google cookies")
		}
		next.Cookie = raw
		next.CookieFile = ""
		cookieChanged = true
		cookieAuthUser = info.AuthUser
	}
	if patch.CookieFile != nil && strings.TrimSpace(*patch.CookieFile) != "" {
		next.CookieFile = strings.TrimSpace(*patch.CookieFile)
		if patch.Cookie == nil || strings.TrimSpace(*patch.Cookie) == "" {
			next.Cookie = ""
		}
		cookieChanged = true
	}
	if patch.AuthUser != nil {
		next.AuthUser = strings.TrimSpace(*patch.AuthUser)
	} else if cookieChanged && cookieAuthUser != "" {
		// A rotated cookie may belong to another Google account, so take the index it names.
		next.AuthUser = cookieAuthUser
	}
	if patch.Proxy != nil {
		proxy := strings.TrimSpace(*patch.Proxy)
		if err := ValidateProxyURL(proxy); err != nil {
			return AccountView{}, err
		}
		next.Proxy = proxy
	}
	if patch.Enabled != nil {
		next.Enabled = *patch.Enabled
	}
	if patch.Note != nil {
		next.Note = strings.TrimSpace(*patch.Note)
	}
	next.UpdatedAt = p.now().UTC().Format(time.RFC3339)

	needsRebuild := next.Proxy != target.Record.Proxy ||
		next.AuthUser != target.Record.AuthUser ||
		next.CookieFile != target.Record.CookieFile ||
		next.Label != target.Record.Label

	nextClient := target.Client
	nextTokens := target.Tokens
	if needsRebuild {
		var err error
		nextClient, nextTokens, err = buildRuntime(p.cfg, next, p.logf)
		if err != nil {
			return AccountView{}, err
		}
	}

	// Copy-on-write: replace the Account pointer instead of mutating fields read concurrently.
	updatedAcc := &Account{
		Record:   next,
		Source:   target.Source,
		ReadOnly: target.ReadOnly,
		Client:   nextClient,
		Tokens:   nextTokens,
		stats:    target.stats,
	}

	p.accounts[targetIdx] = updatedAcc
	if err := p.persistLocked(); err != nil {
		p.accounts[targetIdx] = target
		return AccountView{}, err
	}

	if !needsRebuild && cookieChanged && next.Cookie != "" && updatedAcc.Client != nil && updatedAcc.Client.Cookies != nil {
		_ = updatedAcc.Client.Cookies.UpdateInline(next.Cookie)
		updatedAcc.Client.ResetDiscovery()
	}

	if cookieChanged {
		updatedAcc.stats.mu.Lock()
		updatedAcc.stats.consecutiveFails = 0
		updatedAcc.stats.cooldownUntil = time.Time{}
		updatedAcc.stats.lastError = ""
		updatedAcc.stats.mu.Unlock()
	}
	p.announce()

	return p.viewOf(updatedAcc, p.now()), nil
}

func parseAuthUserRaw(primary string, alt json.RawMessage) string {
	if s := strings.TrimSpace(primary); s != "" {
		return s
	}
	if len(alt) == 0 {
		return ""
	}
	s := strings.Trim(strings.TrimSpace(string(alt)), `"`)
	if s == "null" {
		return ""
	}
	return s
}

func (p *Pool) SyncCookie(in SyncInput) (AccountView, bool, error) {
	rawCookie := strings.TrimSpace(in.Cookie)
	if rawCookie == "" {
		return AccountView{}, false, errors.New("cookie is required")
	}
	if _, err := gemini.ParseCookieContent(rawCookie); err != nil {
		return AccountView{}, false, fmt.Errorf("invalid cookie format: %w", err)
	}
	label := strings.TrimSpace(in.Label)
	id := strings.TrimSpace(in.ID)
	if label == "" && id == "" {
		label = "default"
	}
	authUser := parseAuthUserRaw(in.AuthUser, in.AuthUserAlt)

	var matchID string
	p.mu.RLock()
	for _, acc := range p.accounts {
		if acc.ReadOnly {
			continue
		}
		if (id != "" && acc.Record.ID == id) || (label != "" && strings.EqualFold(acc.Record.Label, label)) {
			matchID = acc.Record.ID
			break
		}
	}
	p.mu.RUnlock()

	if matchID != "" {
		enabled := true
		patch := AccountPatch{
			Cookie:  &rawCookie,
			Enabled: &enabled,
			Proxy:   in.Proxy,
			Note:    in.Note,
		}
		if authUser != "" {
			patch.AuthUser = &authUser
		}
		view, err := p.Update(matchID, patch)
		return view, false, err
	}

	if label == "" {
		label = id
	}
	enabled := true
	proxy := ""
	if in.Proxy != nil {
		proxy = *in.Proxy
	}
	note := ""
	if in.Note != nil {
		note = *in.Note
	}
	view, err := p.Add(AccountInput{
		ID:       id,
		Label:    label,
		Cookie:   rawCookie,
		AuthUser: authUser,
		Proxy:    proxy,
		Enabled:  &enabled,
		Note:     note,
	})
	return view, true, err
}

func (p *Pool) Delete(id string) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	idx := -1
	for i, acc := range p.accounts {
		if acc.Record.ID == id {
			idx = i
			break
		}
	}
	if idx == -1 {
		return ErrNotFound
	}
	if p.accounts[idx].ReadOnly {
		return ErrReadOnly
	}

	removed := p.accounts[idx]
	p.accounts = append(p.accounts[:idx], p.accounts[idx+1:]...)
	if err := p.persistLocked(); err != nil {
		p.accounts = append(p.accounts[:idx], append([]*Account{removed}, p.accounts[idx:]...)...)
		return err
	}
	return nil
}

func (p *Pool) Reset(id string) (AccountView, error) {
	acc := p.getByID(id)
	if acc == nil || acc == p.anonymous {
		return AccountView{}, ErrNotFound
	}
	acc.stats.mu.Lock()
	acc.stats.consecutiveFails = 0
	acc.stats.cooldownUntil = time.Time{}
	acc.stats.throttled = 0
	acc.stats.lastError = ""
	acc.stats.mu.Unlock()
	p.announce()
	return p.viewOf(acc, p.now()), nil
}

// testTimeout bounds a live account check so a slow account cannot hold the caller open.
const testTimeout = 45 * time.Second

func (p *Pool) Test(id string) (TestResult, error) {
	return p.TestContext(context.Background(), id)
}

// TestContext is Test bounded by the caller's context as well as the test's own timeout.
func (p *Pool) TestContext(parent context.Context, id string) (TestResult, error) {
	acc := p.getByID(id)
	if acc == nil || acc == p.anonymous {
		return TestResult{}, ErrNotFound
	}

	ctx, cancel := context.WithTimeout(parent, testTimeout)
	defer cancel()

	start := time.Now()
	acc.Client.ResetDiscovery()

	bl, _, blErr := acc.Client.UpdateBLIfNeededContext(ctx)
	if bl == "" {
		bl = acc.Client.CurrentBL()
	}
	hasXSRF := acc.Client.CurrentXSRF() != ""

	var discErr error
	var discovered []gemini.DiscoveredModel
	if blErr == nil {
		discovered, discErr = acc.Client.DiscoverModelsContext(ctx)
	}

	elapsed := time.Since(start).Milliseconds()

	var errMsg string
	ok := true
	if blErr != nil {
		ok = false
		errMsg = blErr.Error()
	} else if discErr != nil {
		ok = false
		errMsg = discErr.Error()
	}

	now := p.now()
	acc.stats.mu.Lock()
	if ok {
		acc.stats.lastOKAt = now
		acc.stats.lastError = ""
		acc.stats.consecutiveFails = 0
		if acc.stats.throttled == 0 {
			acc.stats.cooldownUntil = time.Time{}
		}
	} else {
		acc.stats.lastErrorAt = now
		acc.stats.lastError = errMsg
	}
	acc.stats.mu.Unlock()

	names := make([]string, 0, len(discovered))
	seen := make(map[string]bool)
	for _, dm := range discovered {
		name, mapped := models.DynamicNameFromModel(dm.Category, dm.Display)
		if !mapped {
			name = dm.Display
		}
		if name != "" && !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	sort.Strings(names)

	return TestResult{
		OK:               ok,
		LatencyMS:        elapsed,
		BL:               bl,
		HasXSRF:          hasXSRF,
		DiscoveredModels: names,
		Account:          p.viewOf(acc, now),
		Error:            errMsg,
	}, nil
}

// ImportPath imports a single cookie file or every *.json file in a directory.
func (p *Pool) ImportPath(targetPath, proxy string) ([]AccountView, []string, error) {
	info, err := os.Stat(targetPath)
	if err != nil {
		return nil, nil, err
	}

	var files []string
	if info.IsDir() {
		entries, err := os.ReadDir(targetPath)
		if err != nil {
			return nil, nil, err
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			if strings.EqualFold(filepath.Ext(e.Name()), ".json") {
				files = append(files, filepath.Join(targetPath, e.Name()))
			}
		}
		sort.Strings(files)
	} else {
		files = []string{targetPath}
	}

	var added []AccountView
	var skipped []string
	for _, f := range files {
		rawBytes, readErr := os.ReadFile(f)
		if readErr != nil {
			skipped = append(skipped, fmt.Sprintf("%s: %v", f, readErr))
			continue
		}
		base := strings.TrimSuffix(filepath.Base(f), filepath.Ext(f))
		label := strings.TrimSpace(base)
		if label == "" {
			label = "imported"
		}
		enabled := true
		view, addErr := p.Add(AccountInput{
			Label:   label,
			Cookie:  strings.TrimSpace(string(rawBytes)),
			Proxy:   proxy,
			Enabled: &enabled,
		})
		if addErr != nil {
			skipped = append(skipped, fmt.Sprintf("%s: %v", f, addErr))
			continue
		}
		added = append(added, view)
	}
	return added, skipped, nil
}
