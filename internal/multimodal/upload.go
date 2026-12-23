package multimodal

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/ikhsan3adi/gemini-web2api/internal/gemini"
)

// MaxAttachmentBytes bounds a request body and a fetched remote attachment alike.
const MaxAttachmentBytes = 32 << 20

// ErrBadAttachment marks an attachment the client has to fix.
var ErrBadAttachment = errors.New("bad attachment")

func UploadImage(client gemini.Requester, tokens PageTokens, imgBytes []byte, mime string, cookieCache *gemini.CookieCache, authUser string) (string, error) {
	if mime == "" {
		mime = "image/png"
	}

	pushID := tokens.PushID
	if pushID == "" {
		pushID = DefaultPushID
	}
	pctx := tokens.Pctx
	if pctx == "" {
		pctx = DefaultPctx
	}

	cookieInfo, _ := cookieCache.Load()

	// Step 1: Initiate resumable upload
	startHeaders := make(http.Header)
	startHeaders.Set("Push-ID", pushID)
	startHeaders.Set("X-Tenant-Id", "bard-storage")
	startHeaders.Set("X-Client-Pctx", pctx)
	startHeaders.Set("X-Goog-Upload-Header-Content-Length", fmt.Sprintf("%d", len(imgBytes)))
	startHeaders.Set("X-Goog-Upload-Header-Content-Type", mime)
	startHeaders.Set("X-Goog-Upload-Protocol", "resumable")
	startHeaders.Set("X-Goog-Upload-Command", "start")
	startHeaders.Set("Content-Type", "application/x-www-form-urlencoded;charset=utf-8")
	startHeaders.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36")

	if cookieInfo.Cookie != "" {
		startHeaders.Set("Cookie", cookieInfo.Cookie)
	}
	if cookieInfo.SAPISID != "" {
		startHeaders.Set("Authorization", gemini.SAPISIDHash(cookieInfo.SAPISID))
	}

	startURL := "https://content-push.googleapis.com/upload/"
	req1, err := http.NewRequest("POST", startURL, bytes.NewReader(nil))
	if err != nil {
		return "", err
	}
	req1.Header = startHeaders

	resp1, err := client.Do(req1)
	if err != nil {
		return "", uploadTransportError("upload step 1", err)
	}
	defer func() { _ = resp1.Body.Close() }()
	if err := uploadStatusError("upload step 1", resp1.StatusCode); err != nil {
		return "", err
	}

	uploadURL := resp1.Header.Get("X-Goog-Upload-URL")
	if uploadURL == "" {
		uploadURL = resp1.Header.Get("x-goog-upload-url")
	}
	if uploadURL == "" {
		return "", fmt.Errorf("no upload URL in response headers")
	}

	// Step 2: Upload file data + finalize
	uploadHeaders := make(http.Header)
	uploadHeaders.Set("X-Goog-Upload-Command", "upload, finalize")
	uploadHeaders.Set("X-Goog-Upload-Offset", "0")
	uploadHeaders.Set("Content-Type", "application/octet-stream")
	uploadHeaders.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36")

	req2, err := http.NewRequest("POST", uploadURL, bytes.NewReader(imgBytes))
	if err != nil {
		return "", err
	}
	req2.Header = uploadHeaders

	resp2, err := client.Do(req2)
	if err != nil {
		return "", uploadTransportError("upload step 2", err)
	}
	defer func() { _ = resp2.Body.Close() }()
	if err := uploadStatusError("upload step 2", resp2.StatusCode); err != nil {
		return "", err
	}

	bodyBytes, err := io.ReadAll(resp2.Body)
	if err != nil {
		return "", uploadTransportError("upload step 2", err)
	}

	fileRef := strings.TrimSpace(string(bodyBytes))
	if fileRef == "" || !strings.HasPrefix(fileRef, "/") {
		return "", fmt.Errorf("invalid file reference: %s", fileRef)
	}

	return fileRef, nil
}

// Upstream errors let a failed upload move to the next account like a failed generate call.
func uploadTransportError(step string, err error) error {
	return &gemini.UpstreamError{Kind: "transport", Msg: step + " failed: " + withoutURL(err)}
}

func uploadStatusError(step string, status int) error {
	if status == http.StatusOK {
		return nil
	}
	return &gemini.UpstreamError{Status: status, Kind: "http", Msg: fmt.Sprintf("%s: upstream HTTP %d", step, status)}
}

var reQuery = regexp.MustCompile(`\?[^\s"']*`)

// withoutURL describes a request error without the URL's query, which can carry a signature.
func withoutURL(err error) string {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		err = urlErr.Err
	}
	return reQuery.ReplaceAllString(err.Error(), "")
}

// FetchImageBytes downloads a remote attachment and returns its bytes and the
// server's media type, which is empty when the server does not name one.
func FetchImageBytes(client gemini.Requester, imageURL string) ([]byte, string, error) {
	// SSRF guard: only allow http/https schemes (parsed, not prefix-matched).
	parsed, err := url.Parse(strings.TrimSpace(imageURL))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return nil, "", fmt.Errorf("%w: invalid image URL scheme, only http/https allowed", ErrBadAttachment)
	}
	fail := func(reason string) ([]byte, string, error) {
		err := fmt.Errorf("%w: %s://%s%s %s", ErrBadAttachment, parsed.Scheme, parsed.Host, parsed.EscapedPath(), reason)
		log.Printf("Attachment fetch failed: %v", err)
		return nil, "", err
	}

	req, err := http.NewRequest("GET", strings.TrimSpace(imageURL), nil)
	if err != nil {
		return fail("is not a valid URL")
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36")

	resp, err := client.Do(req)
	if err != nil {
		return fail("could not be fetched: " + withoutURL(err))
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fail(fmt.Sprintf("answered HTTP %d", resp.StatusCode))
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxAttachmentBytes+1))
	if err != nil {
		return fail("could not be read: " + withoutURL(err))
	}
	if len(data) > MaxAttachmentBytes {
		return fail(fmt.Sprintf("is larger than %d MiB", MaxAttachmentBytes>>20))
	}
	if len(data) == 0 {
		return fail("is empty")
	}

	mediaType, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || mediaType == "application/octet-stream" || mediaType == "binary/octet-stream" {
		mediaType = ""
	}
	return data, mediaType, nil
}
