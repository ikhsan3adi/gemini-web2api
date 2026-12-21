package gemini

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/ikhsan3adi/gemini-web2api/internal/config"
)

type UpstreamError struct {
	Status int
	Kind   string
	Msg    string
}

func (e *UpstreamError) Error() string {
	return e.Msg
}

type Requester interface {
	Do(req *http.Request) (*http.Response, error)
}

type ModelOptions struct {
	ModelName   string
	ModelID     int
	ThinkMode   int
	ModelHeader string
	Extra       map[int]any
}

type Client struct {
	Cfg     config.Config
	HTTP    Requester
	Cookies *CookieCache
	Logf    func(format string, args ...any)
	blMu    sync.Mutex
	bl      string
	xsrf    string

	modelsMu      sync.RWMutex
	discovered    []DiscoveredModel
	accountCap    int
	accountCapFld int
	discMu        sync.Mutex
	lastDiscFail  time.Time

	noHangMu        sync.Mutex
	noHangSlotVal   int
	noHangConfirmed bool
}

func NewClient(cfg config.Config) *Client {
	var req Requester
	if cfg.Impersonate != "" {
		tlsAdapter, err := getTLSClient(cfg.Impersonate, cfg.Proxy, cfg.RequestTimeoutSec)
		if err != nil {
			log.Printf("Failed to create TLS client for profile %s: %v, falling back to stdlib", cfg.Impersonate, err)
		} else {
			req = tlsAdapter
		}
	}

	if req == nil {
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.DisableCompression = true
		transport.TLSHandshakeTimeout = 10 * time.Second
		if cfg.Proxy != "" {
			if proxyURL, err := url.Parse(cfg.Proxy); err == nil {
				transport.Proxy = http.ProxyURL(proxyURL)
			}
			// Keep proxy pool idle lifetime short to avoid reusing half-open SOCKS5/HTTP tunnel sockets.
			transport.IdleConnTimeout = 20 * time.Second
		} else {
			transport.Proxy = http.ProxyFromEnvironment
			transport.IdleConnTimeout = 30 * time.Second
		}
		if cfg.RequestTimeoutSec > 0 {
			transport.ResponseHeaderTimeout = time.Duration(cfg.RequestTimeoutSec) * time.Second
		}

		req = &http.Client{
			Transport: transport,
			Timeout:   time.Duration(cfg.RequestTimeoutSec) * time.Second,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}

	logFn := func(format string, args ...any) {
		if cfg.LogRequests {
			log.Printf(format, args...)
		}
	}

	return &Client{
		Cfg:           cfg,
		HTTP:          req,
		Cookies:       NewCookieCache(cfg.CookieFile),
		Logf:          logFn,
		bl:            cfg.GeminiBL,
		noHangSlotVal: cfg.NoHangSlot,
	}
}

func (c *Client) preferredNoHangSlot() (slot int, alternate int, confirmed bool) {
	c.noHangMu.Lock()
	defer c.noHangMu.Unlock()
	if c.noHangConfirmed {
		alt := c.Cfg.NoHangSlotFallback
		if c.noHangSlotVal == alt {
			alt = c.Cfg.NoHangSlot
		}
		return c.noHangSlotVal, alt, true
	}
	return c.Cfg.NoHangSlot, c.Cfg.NoHangSlotFallback, false
}

func (c *Client) recordNoHangSlot(slot int) {
	c.noHangMu.Lock()
	c.noHangSlotVal = slot
	c.noHangConfirmed = true
	c.noHangMu.Unlock()
}

// CurrentBL returns the current BL value, preferring the mutable field over config.
func (c *Client) CurrentBL() string {
	c.blMu.Lock()
	defer c.blMu.Unlock()
	if c.bl != "" {
		return c.bl
	}
	return c.Cfg.GeminiBL
}

// SetBL updates the BL value.
func (c *Client) SetBL(bl string) {
	c.blMu.Lock()
	defer c.blMu.Unlock()
	c.bl = bl
}

// CurrentXSRF returns the dynamically fetched SNlM0e XSRF token, if any.
func (c *Client) CurrentXSRF() string {
	c.blMu.Lock()
	defer c.blMu.Unlock()
	return c.xsrf
}

// SetXSRF updates the cached SNlM0e XSRF token.
func (c *Client) SetXSRF(xsrf string) {
	c.blMu.Lock()
	defer c.blMu.Unlock()
	c.xsrf = xsrf
}

// resolveXSRF returns the effective XSRF token from config, cookie file, or fetched page session.
func (c *Client) resolveXSRF(cookieInfo CookieInfo) string {
	if c.Cfg.XSRFToken != "" {
		return c.Cfg.XSRFToken
	}
	if cookieInfo.XSRFToken != "" {
		return cookieInfo.XSRFToken
	}
	return c.CurrentXSRF()
}

// UpdateBLIfNeeded fetches the latest BL (and SNlM0e XSRF token when cookies are configured)
// from Gemini and updates cached state if different from current. Returns (newBL, changed, error).
func (c *Client) UpdateBLIfNeeded() (string, bool, error) {
	var cookieHeader string
	authUser := c.Cfg.AuthUser
	if c.Cookies != nil {
		if info, err := c.Cookies.Load(); err == nil {
			cookieHeader = info.Cookie
			if authUser == "" {
				authUser = info.AuthUser
			}
		}
	}

	newBL, newXSRF, err := FetchSessionParams(c.HTTP, cookieHeader, authUser)
	if err != nil {
		return "", false, err
	}
	if newXSRF != "" {
		c.SetXSRF(newXSRF)
	}
	if newBL == "" {
		return "", false, fmt.Errorf("BL pattern not found in response")
	}
	oldBL := c.CurrentBL()
	if newBL == oldBL {
		return newBL, false, nil
	}
	c.SetBL(newBL)
	return newBL, true, nil
}

func (c *Client) buildHeaders() http.Header {
	cookieInfo, _ := c.Cookies.Load()
	authUser := c.Cfg.AuthUser
	if authUser == "" && cookieInfo.AuthUser != "" {
		authUser = cookieInfo.AuthUser
	}

	prefix := AccountPrefix(authUser)
	h := make(http.Header)
	h.Set("Content-Type", "application/x-www-form-urlencoded")
	h.Set("Origin", "https://gemini.google.com")
	h.Set("Referer", fmt.Sprintf("https://gemini.google.com%s/app", prefix))
	h.Set("X-Same-Domain", "1")
	h.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36")

	if prefix != "" && authUser != "" {
		h.Set("X-Goog-AuthUser", authUser)
	}

	if cookieInfo.Cookie != "" {
		h.Set("Cookie", cookieInfo.Cookie)
	}
	if cookieInfo.SAPISID != "" {
		hash := SAPISIDHash(cookieInfo.SAPISID)
		if hash != "" {
			h.Set("Authorization", hash)
		}
	}

	if c.Cfg.Impersonate != "" {
		h.Set("Accept-Encoding", "identity")
	}

	return h
}

func (c *Client) triageStatus(resp *http.Response) error {
	if resp.StatusCode == http.StatusFound || resp.StatusCode == http.StatusMovedPermanently {
		return &UpstreamError{
			Status: resp.StatusCode,
			Kind:   "http",
			Msg:    "upstream blocked (redirected to sorry/index); IP may be flagged - retry later or use a different proxy/IP",
		}
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return &UpstreamError{
			Status: resp.StatusCode,
			Kind:   "http",
			Msg:    "upstream rate limited (HTTP 429); retry later",
		}
	}
	if resp.StatusCode != http.StatusOK {
		return &UpstreamError{
			Status: resp.StatusCode,
			Kind:   "http",
			Msg:    fmt.Sprintf("upstream HTTP %d", resp.StatusCode),
		}
	}
	return nil
}

func (c *Client) prepareRequestConfig() (config.Config, CookieInfo) {
	var cookieInfo CookieInfo
	if c.Cookies != nil {
		cookieInfo, _ = c.Cookies.Load()
	}
	cfg := c.Cfg
	cfg.XSRFToken = c.resolveXSRF(cookieInfo)
	if cfg.AuthUser == "" && cookieInfo.AuthUser != "" {
		cfg.AuthUser = cookieInfo.AuthUser
	}
	return cfg, cookieInfo
}

// applyNoHangSlot keeps paid routing modes from stalling upstream. Neon (mode 3)
// and Carbon (mode 8) intermittently hang on signed-in sessions unless inner[49]
// is filled and the request is marked temporary. Slot 0 is what the web client
// sends and what Workspace accounts accept; personal accounts may need 40,
// which is why the mode is retried with the fallback value when the first choice
// is rejected. The bool reports whether temporary flags are required.
func applyNoHangSlot(signedIn bool, mode int) bool {
	if !signedIn || (mode != 3 && mode != 8) {
		return false
	}
	return true
}

// isNoHangRetryable reports whether a failed attempt may have used the wrong
// anti-hang slot value. Upstream rejects a mismatched value either immediately
// with BardErrorInfo 1061 or by not answering at all until the client timeout.
func isNoHangRetryable(err error) bool {
	var ue *UpstreamError
	if !errors.As(err, &ue) {
		return false
	}
	switch ue.Kind {
	case "bard":
		return strings.Contains(ue.Msg, "BardErrorInfo [1061]")
	case "transport":
		return strings.Contains(ue.Msg, "timeout") || strings.Contains(ue.Msg, "deadline")
	default:
		return false
	}
}

func (c *Client) refreshSessionOnStatus(status int, cfg *config.Config, cookieInfo CookieInfo) bool {
	if status != http.StatusMethodNotAllowed && status != http.StatusBadRequest {
		return false
	}
	prevXSRF := cfg.XSRFToken
	_, changed, err := c.UpdateBLIfNeeded()
	if err != nil {
		return false
	}
	newXSRF := c.resolveXSRF(cookieInfo)
	if newXSRF != "" {
		cfg.XSRFToken = newXSRF
	}
	return changed || (newXSRF != "" && newXSRF != prevXSRF)
}

const noHangProbeTimeout = 45 * time.Second

func sleepWithContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (c *Client) Generate(prompt string, opt ModelOptions, fileRefs []string) (string, error) {
	return c.GenerateContext(context.Background(), prompt, opt, fileRefs)
}

func (c *Client) GenerateContext(ctx context.Context, prompt string, opt ModelOptions, fileRefs []string) (string, error) {
	text, _, err := c.GenerateWithMetaContext(ctx, prompt, opt, fileRefs, SessionMeta{})
	return text, err
}

// GenerateWithMeta sends a non-streaming prompt to Gemini, optionally continuing
// an existing server-side conversation via meta, and returns the cleaned text and updated metadata.
func (c *Client) GenerateWithMeta(prompt string, opt ModelOptions, fileRefs []string, meta SessionMeta) (string, SessionMeta, error) {
	return c.GenerateWithMetaContext(context.Background(), prompt, opt, fileRefs, meta)
}

// GenerateWithMetaContext is like GenerateWithMeta but cancels in-flight requests when ctx is done.
func (c *Client) GenerateWithMetaContext(ctx context.Context, prompt string, opt ModelOptions, fileRefs []string, meta SessionMeta) (string, SessionMeta, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	c.EnsureModelsDiscovered()

	cfg, cookieInfo := c.prepareRequestConfig()

	reqUUID := strings.ToUpper(uuidV4())
	extra := make(map[int]any, len(opt.Extra)+1)
	for k, v := range opt.Extra {
		extra[k] = v
	}
	extra[59] = reqUUID

	modelHdr, effectiveMode := c.resolveModelHeader(opt, reqUUID)
	noHang := applyNoHangSlot(cookieInfo.Cookie != "", effectiveMode)
	primarySlot, fallbackSlot, slotConfirmed := c.preferredNoHangSlot()
	activeSlot := primarySlot
	if noHang {
		// Upstream only honors the anti-hang slot on temporary-chat requests.
		// This is required for Neon/Carbon routing and unavoidably turns off
		// Gemini-side history persistence for those requests.
		cfg.TemporaryChats = true
		if _, set := extra[49]; !set {
			extra[49] = primarySlot
		} else if v, ok := extra[49].(int); ok {
			activeSlot = v
			slotConfirmed = true
		}
	}
	bodyStr := BuildBodyWithMeta(prompt, effectiveMode, opt.ThinkMode, fileRefs, extra, cfg, meta)
	reqURL := BuildURL(cfg, c.CurrentBL())
	headers := c.buildHeaders()
	headers.Set(HeaderUUIDJspb, fmt.Sprintf(`["%s",1]`, reqUUID))
	if modelHdr != "" {
		headers.Set(ModelHeaderKey, modelHdr)
		headers.Set(HeaderJspb89, "[0]")
		headers.Set(HeaderJspb90, "[0,0,0]")
	}

	blRefreshed := false
	noHangSwitched := false
	var lastErr error

	for attempt := 0; attempt < c.Cfg.RetryAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return "", SessionMeta{}, err
		}

		reqCtx := ctx
		var cancelAttempt context.CancelFunc
		if noHang && !slotConfirmed && !noHangSwitched && primarySlot != fallbackSlot &&
			(c.Cfg.RequestTimeoutSec <= 0 || time.Duration(c.Cfg.RequestTimeoutSec)*time.Second > noHangProbeTimeout) {
			reqCtx, cancelAttempt = context.WithTimeout(ctx, noHangProbeTimeout)
		}

		req, err := http.NewRequestWithContext(reqCtx, "POST", reqURL, strings.NewReader(bodyStr))
		if err != nil {
			if cancelAttempt != nil {
				cancelAttempt()
			}
			return "", SessionMeta{}, err
		}
		req.Header = headers.Clone()

		resp, err := c.HTTP.Do(req)
		if err != nil {
			if cancelAttempt != nil {
				cancelAttempt()
			}
			if ctx.Err() != nil {
				return "", SessionMeta{}, ctx.Err()
			}
			lastErr = &UpstreamError{Kind: "transport", Msg: err.Error()}
			if noHang && !noHangSwitched && primarySlot != fallbackSlot && isNoHangRetryable(lastErr) {
				c.Logf("No-hang slot %d failed; retrying with %d", activeSlot, fallbackSlot)
				activeSlot = fallbackSlot
				extra[49] = fallbackSlot
				bodyStr = BuildBodyWithMeta(prompt, effectiveMode, opt.ThinkMode, fileRefs, extra, cfg, meta)
				noHangSwitched = true
				attempt--
				continue
			}
		} else {
			if err := c.triageStatus(resp); err != nil {
				_ = resp.Body.Close()
				if cancelAttempt != nil {
					cancelAttempt()
				}
				// 405 = BL expired, 400 = stale/missing XSRF or BL. Refresh once and retry without consuming an attempt.
				if !blRefreshed && (resp.StatusCode == http.StatusMethodNotAllowed || resp.StatusCode == http.StatusBadRequest) {
					blRefreshed = true
					if c.refreshSessionOnStatus(resp.StatusCode, &cfg, cookieInfo) {
						c.Logf("Session params auto-updated, retrying request")
						bodyStr = BuildBodyWithMeta(prompt, effectiveMode, opt.ThinkMode, fileRefs, extra, cfg, meta)
						reqURL = BuildURL(cfg, c.CurrentBL())
						attempt-- // retry without consuming an attempt
						continue
					}
				}
				lastErr = err
			} else {
				rawBytes, err := io.ReadAll(resp.Body)
				_ = resp.Body.Close()
				if cancelAttempt != nil {
					cancelAttempt()
				}
				if err != nil {
					if ctx.Err() != nil {
						return "", SessionMeta{}, ctx.Err()
					}
					lastErr = &UpstreamError{Kind: "transport", Msg: err.Error()}
					if noHang && !noHangSwitched && primarySlot != fallbackSlot && isNoHangRetryable(lastErr) {
						c.Logf("No-hang slot %d timed out; retrying with %d", activeSlot, fallbackSlot)
						activeSlot = fallbackSlot
						extra[49] = fallbackSlot
						bodyStr = BuildBodyWithMeta(prompt, effectiveMode, opt.ThinkMode, fileRefs, extra, cfg, meta)
						noHangSwitched = true
						attempt--
						continue
					}
				} else {
					text, newMeta, err := ExtractResponseWithMeta(string(rawBytes))
					if err != nil {
						lastErr = &UpstreamError{Kind: "bard", Msg: err.Error()}
						if noHang && !noHangSwitched && primarySlot != fallbackSlot && isNoHangRetryable(lastErr) {
							c.Logf("No-hang slot %d rejected; retrying with %d", activeSlot, fallbackSlot)
							activeSlot = fallbackSlot
							extra[49] = fallbackSlot
							bodyStr = BuildBodyWithMeta(prompt, effectiveMode, opt.ThinkMode, fileRefs, extra, cfg, meta)
							noHangSwitched = true
							attempt--
							continue
						}
					} else {
						if noHang {
							c.recordNoHangSlot(activeSlot)
						}
						return text, newMeta, nil
					}
				}
			}
		}

		if attempt < c.Cfg.RetryAttempts-1 {
			c.Logf("Retry %d/%d: %v", attempt+1, c.Cfg.RetryAttempts, lastErr)
			if err := sleepWithContext(ctx, time.Duration(c.Cfg.RetryDelaySec)*time.Second); err != nil {
				return "", SessionMeta{}, err
			}
		}
	}

	return "", SessionMeta{}, lastErr
}

func (c *Client) GenerateStream(prompt string, opt ModelOptions, fileRefs []string, emit func(string) error) error {
	return c.GenerateStreamContext(context.Background(), prompt, opt, fileRefs, emit)
}

func (c *Client) GenerateStreamContext(ctx context.Context, prompt string, opt ModelOptions, fileRefs []string, emit func(string) error) error {
	_, err := c.GenerateStreamWithMetaContext(ctx, prompt, opt, fileRefs, SessionMeta{}, emit)
	return err
}

// GenerateStreamWithMeta streams a prompt to Gemini, optionally continuing an existing
// server-side conversation via meta, and returns the updated conversation metadata.
func (c *Client) GenerateStreamWithMeta(prompt string, opt ModelOptions, fileRefs []string, meta SessionMeta, emit func(string) error) (SessionMeta, error) {
	return c.GenerateStreamWithMetaContext(context.Background(), prompt, opt, fileRefs, meta, emit)
}

// GenerateStreamWithMetaContext is like GenerateStreamWithMeta but cancels in-flight requests when ctx is done.
func (c *Client) GenerateStreamWithMetaContext(ctx context.Context, prompt string, opt ModelOptions, fileRefs []string, meta SessionMeta, emit func(string) error) (SessionMeta, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	c.EnsureModelsDiscovered()

	cfg, cookieInfo := c.prepareRequestConfig()

	reqUUID := strings.ToUpper(uuidV4())
	extra := make(map[int]any, len(opt.Extra)+1)
	for k, v := range opt.Extra {
		extra[k] = v
	}
	extra[59] = reqUUID

	modelHdr, effectiveMode := c.resolveModelHeader(opt, reqUUID)
	noHang := applyNoHangSlot(cookieInfo.Cookie != "", effectiveMode)
	primarySlot, fallbackSlot, slotConfirmed := c.preferredNoHangSlot()
	activeSlot := primarySlot
	if noHang {
		cfg.TemporaryChats = true
		if _, set := extra[49]; !set {
			extra[49] = primarySlot
		} else if v, ok := extra[49].(int); ok {
			activeSlot = v
			slotConfirmed = true
		}
	}
	bodyStr := BuildBodyWithMeta(prompt, effectiveMode, opt.ThinkMode, fileRefs, extra, cfg, meta)
	reqURL := BuildURL(cfg, c.CurrentBL())
	headers := c.buildHeaders()
	headers.Set(HeaderUUIDJspb, fmt.Sprintf(`["%s",1]`, reqUUID))
	if modelHdr != "" {
		headers.Set(ModelHeaderKey, modelHdr)
		headers.Set(HeaderJspb89, "[0]")
		headers.Set(HeaderJspb90, "[0,0,0]")
	}

	blRefreshed := false
	noHangSwitched := false
	parser := NewStreamParser()
	var lastErr error

	for attempt := 0; attempt < c.Cfg.RetryAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return SessionMeta{}, err
		}
		parser.ResetBuffer()

		reqCtx := ctx
		var cancelAttempt context.CancelFunc
		if noHang && !slotConfirmed && !noHangSwitched && primarySlot != fallbackSlot &&
			(c.Cfg.RequestTimeoutSec <= 0 || time.Duration(c.Cfg.RequestTimeoutSec)*time.Second > noHangProbeTimeout) {
			reqCtx, cancelAttempt = context.WithTimeout(ctx, noHangProbeTimeout)
		}

		req, err := http.NewRequestWithContext(reqCtx, "POST", reqURL, strings.NewReader(bodyStr))
		if err != nil {
			if cancelAttempt != nil {
				cancelAttempt()
			}
			return SessionMeta{}, err
		}
		req.Header = headers.Clone()

		resp, err := c.HTTP.Do(req)
		if err != nil {
			if cancelAttempt != nil {
				cancelAttempt()
			}
			if ctx.Err() != nil {
				return SessionMeta{}, ctx.Err()
			}
			lastErr = &UpstreamError{Kind: "transport", Msg: err.Error()}
			if noHang && !noHangSwitched && primarySlot != fallbackSlot && isNoHangRetryable(lastErr) {
				c.Logf("No-hang slot %d failed; retrying stream with %d", activeSlot, fallbackSlot)
				activeSlot = fallbackSlot
				extra[49] = fallbackSlot
				bodyStr = BuildBodyWithMeta(prompt, effectiveMode, opt.ThinkMode, fileRefs, extra, cfg, meta)
				noHangSwitched = true
				attempt--
				continue
			}
		} else {
			if err := c.triageStatus(resp); err != nil {
				_ = resp.Body.Close()
				if cancelAttempt != nil {
					cancelAttempt()
				}
				if !blRefreshed && (resp.StatusCode == http.StatusMethodNotAllowed || resp.StatusCode == http.StatusBadRequest) {
					blRefreshed = true
					if c.refreshSessionOnStatus(resp.StatusCode, &cfg, cookieInfo) {
						c.Logf("Session params auto-updated, retrying stream request")
						bodyStr = BuildBodyWithMeta(prompt, effectiveMode, opt.ThinkMode, fileRefs, extra, cfg, meta)
						reqURL = BuildURL(cfg, c.CurrentBL())
						attempt--
						continue
					}
				}
				lastErr = err
			} else {
				err = c.streamAttempt(resp.Body, parser, emit)
				_ = resp.Body.Close()
				if cancelAttempt != nil {
					cancelAttempt()
				}
				if err == nil {
					if noHang {
						c.recordNoHangSlot(activeSlot)
					}
					return parser.Meta(), nil
				}
				if ctx.Err() != nil {
					return SessionMeta{}, ctx.Err()
				}
				if isClientDisconnect(err) {
					return SessionMeta{}, err
				}
				if noHang && !noHangSwitched && primarySlot != fallbackSlot && isNoHangRetryable(err) {
					c.Logf("No-hang slot %d rejected; retrying stream with %d", activeSlot, fallbackSlot)
					activeSlot = fallbackSlot
					extra[49] = fallbackSlot
					bodyStr = BuildBodyWithMeta(prompt, effectiveMode, opt.ThinkMode, fileRefs, extra, cfg, meta)
					noHangSwitched = true
					attempt--
					continue
				}
				lastErr = err
			}
		}

		if attempt < c.Cfg.RetryAttempts-1 {
			c.Logf("Stream retry %d/%d: %v", attempt+1, c.Cfg.RetryAttempts, lastErr)
			if err := sleepWithContext(ctx, time.Duration(c.Cfg.RetryDelaySec)*time.Second); err != nil {
				return SessionMeta{}, err
			}
		}
	}

	return SessionMeta{}, lastErr
}

func (c *Client) streamAttempt(body io.Reader, parser *StreamParser, emit func(string) error) error {
	reader := bufio.NewReader(body)
	for {
		lineBytes, err := reader.ReadBytes('\n')
		if len(lineBytes) > 0 {
			deltas, parseErr := parser.Feed(string(lineBytes))
			if parseErr != nil {
				return &UpstreamError{Kind: "bard", Msg: parseErr.Error()}
			}
			for _, delta := range deltas {
				if err := emit(delta); err != nil {
					return err
				}
			}
		}
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return &UpstreamError{Kind: "transport", Msg: err.Error()}
		}
	}
}

// isClientDisconnect helps distinguish between upstream server errors (which we might want to retry)
// and actual client-side disconnections or non-retryable transport errors.
// If the client disconnected, we should abort the retry loop immediately to save resources.
func isClientDisconnect(err error) bool {
	if err == nil {
		return false
	}
	if _, ok := err.(*UpstreamError); ok {
		return false
	}
	return true
}
