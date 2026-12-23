package multimodal

import (
	"encoding/base64"
	"fmt"
	"strings"
)

// DecodeBase64Raw decodes a base64 string (standard or URL-safe) into bytes.
func DecodeBase64Raw(s string) ([]byte, error) {
	// Try standard encoding first
	if data, err := base64.StdEncoding.DecodeString(s); err == nil {
		return data, nil
	}
	// Try URL-safe encoding
	if data, err := base64.URLEncoding.DecodeString(s); err == nil {
		return data, nil
	}
	// Try raw standard (no padding)
	if data, err := base64.RawStdEncoding.DecodeString(s); err == nil {
		return data, nil
	}
	// Try raw URL-safe (no padding)
	return base64.RawURLEncoding.DecodeString(s)
}

// DetectImageMime sniffs the MIME type from image data using magic bytes.
// Returns a MIME type string; falls back to "image/png" if unrecognized.
func DetectImageMime(data []byte) string {
	if len(data) < 12 {
		return "image/png"
	}

	// PNG: 89 50 4E 47 0D 0A 1A 0A
	if data[0] == 0x89 && data[1] == 0x50 && data[2] == 0x4E && data[3] == 0x47 &&
		data[4] == 0x0D && data[5] == 0x0A && data[6] == 0x1A && data[7] == 0x0A {
		return "image/png"
	}

	// JPEG: FF D8 FF
	if data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF {
		return "image/jpeg"
	}

	// GIF: GIF87a or GIF89a
	if data[0] == 'G' && data[1] == 'I' && data[2] == 'F' && data[3] == '8' {
		return "image/gif"
	}

	// WEBP: RIFF....WEBP
	if data[0] == 'R' && data[1] == 'I' && data[2] == 'F' && data[3] == 'F' &&
		data[8] == 'W' && data[9] == 'E' && data[10] == 'B' && data[11] == 'P' {
		return "image/webp"
	}

	// BMP: BM
	if data[0] == 'B' && data[1] == 'M' {
		return "image/bmp"
	}

	// TIFF: II (little-endian) or MM (big-endian)
	if (data[0] == 'I' && data[1] == 'I') || (data[0] == 'M' && data[1] == 'M') {
		return "image/tiff"
	}

	// AVIF/HEIC: ....ftyp
	if data[4] == 'f' && data[5] == 't' && data[6] == 'y' && data[7] == 'p' {
		if len(data) >= 12 {
			brand := string(data[8:12])
			switch brand {
			case "avif", "avis":
				return "image/avif"
			case "heic", "heix", "mif1", "msf1":
				return "image/heic"
			}
		}
		return "image/png" // fallback for unknown ftyp
	}

	// Upstream parity: unknown signatures fall back to image/png.
	return "image/png"
}

// DetectMediaMime sniffs image or audio MIME types from magic bytes.
// Unknown signatures fall back to "image/png".
func DetectMediaMime(data []byte) string {
	if len(data) >= 12 {
		if data[0] == 'R' && data[1] == 'I' && data[2] == 'F' && data[3] == 'F' &&
			data[8] == 'W' && data[9] == 'A' && data[10] == 'V' && data[11] == 'E' {
			return "audio/wav"
		}
		if data[4] == 'f' && data[5] == 't' && data[6] == 'y' && data[7] == 'p' {
			brand := string(data[8:12])
			switch brand {
			case "M4A ", "M4B ", "isom", "iso2", "mp41", "mp42", "dash":
				return "audio/mp4"
			}
		}
	}
	// EBML, the WebM container.
	if len(data) >= 4 && data[0] == 0x1A && data[1] == 0x45 && data[2] == 0xDF && data[3] == 0xA3 {
		return "audio/webm"
	}
	if len(data) >= 4 {
		if data[0] == 'O' && data[1] == 'g' && data[2] == 'g' && data[3] == 'S' {
			return "audio/ogg"
		}
		if data[0] == 'f' && data[1] == 'L' && data[2] == 'a' && data[3] == 'C' {
			return "audio/flac"
		}
	}
	if len(data) >= 3 && data[0] == 'I' && data[1] == 'D' && data[2] == '3' {
		return "audio/mpeg"
	}
	if len(data) >= 2 && data[0] == 0xFF && (data[1] == 0xFB || data[1] == 0xF3 || data[1] == 0xF2) {
		return "audio/mpeg"
	}
	if len(data) >= 2 && data[0] == 0xFF && (data[1] == 0xF1 || data[1] == 0xF9) {
		return "audio/aac"
	}
	return DetectImageMime(data)
}

// ExtensionForMime returns a file extension (with leading dot) for common image/audio/video MIME types.
func ExtensionForMime(mime string) string {
	m := strings.ToLower(strings.TrimSpace(mime))
	if i := strings.IndexByte(m, ';'); i != -1 {
		m = strings.TrimSpace(m[:i])
	}
	switch m {
	case "image/png":
		return ".png"
	case "image/jpeg", "image/jpg":
		return ".jpg"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	case "image/bmp":
		return ".bmp"
	case "image/tiff":
		return ".tiff"
	case "image/avif":
		return ".avif"
	case "image/heic":
		return ".heic"
	case "image/svg+xml":
		return ".svg"
	case "audio/mpeg", "audio/mp3":
		return ".mp3"
	case "audio/wav", "audio/x-wav", "audio/wave":
		return ".wav"
	case "audio/ogg", "audio/opus":
		return ".ogg"
	case "audio/flac":
		return ".flac"
	case "audio/aac", "audio/x-aac":
		return ".aac"
	case "audio/mp4", "audio/m4a", "audio/x-m4a":
		return ".m4a"
	case "audio/webm":
		return ".webm"
	case "video/mp4":
		return ".mp4"
	case "video/webm":
		return ".webm"
	default:
		if strings.HasPrefix(m, "audio/") {
			return ".mp3"
		}
		if strings.HasPrefix(m, "video/") {
			return ".mp4"
		}
		return ".png"
	}
}

// DefaultFilenameForMime builds a fallback attachment name matching its MIME type.
func DefaultFilenameForMime(mime string, index int) string {
	m := strings.ToLower(strings.TrimSpace(mime))
	ext := ExtensionForMime(m)
	prefix := "image"
	if strings.HasPrefix(m, "audio/") {
		prefix = "audio"
	} else if strings.HasPrefix(m, "video/") {
		prefix = "video"
	}
	return fmt.Sprintf("%s_%d%s", prefix, index, ext)
}
