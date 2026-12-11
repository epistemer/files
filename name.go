package files

import (
	"mime"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// MaxNameLen is the longest cleaned name, in bytes.
const MaxNameLen = 255

// maxExtLen bounds what counts as an extension when a long name is cut, so a
// name such as "a.very-long-tail…" keeps its stem rather than its tail.
const maxExtLen = 16

// cleanName returns name as files keeps it: valid UTF-8 in NFC, its last path
// element only, with no control, format (bidi, zero-width) or separator
// characters, trimmed, and at most MaxNameLen bytes cut on a rune boundary
// with the extension kept. An empty result becomes "file" with an extension
// for contentType.
func cleanName(name, contentType string) string {
	name = strings.ToValidUTF8(name, "")
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	name = norm.NFC.String(name)
	name = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r),
			unicode.Is(unicode.Zl, r), unicode.Is(unicode.Zp, r), r == utf8.RuneError:
			return -1
		case unicode.IsSpace(r):
			return ' '
		}
		return r
	}, name)
	name = strings.TrimSpace(name)
	name = strings.TrimRight(name, ". ") // Windows drops them; "." and ".." mean nothing
	if name == "" {
		return "file" + extFor(contentType)
	}
	return cutName(name)
}

// cutName cuts name to MaxNameLen bytes, shortening the stem on a rune
// boundary and keeping a short extension.
func cutName(name string) string {
	if len(name) <= MaxNameLen {
		return name
	}
	ext := path.Ext(name)
	if len(ext) > maxExtLen || len(ext) == len(name) {
		ext = ""
	}
	stem := name[:len(name)-len(ext)]
	max := MaxNameLen - len(ext)
	for len(stem) > max {
		_, n := utf8.DecodeLastRuneInString(stem)
		stem = stem[:len(stem)-n]
	}
	return strings.TrimRight(stem, ". ") + ext
}

// common holds the extensions people expect for the usual types; the mime
// table's first entry is sometimes odd (".jfif" for JPEG on some systems).
var common = map[string]string{
	"image/jpeg":      ".jpg",
	"image/png":       ".png",
	"image/gif":       ".gif",
	"image/webp":      ".webp",
	"image/avif":      ".avif",
	"image/svg+xml":   ".svg",
	"application/pdf": ".pdf",
	"text/plain":      ".txt",
	"text/csv":        ".csv",
	"application/zip": ".zip",
	"audio/mpeg":      ".mp3",
	"video/mp4":       ".mp4",
	"video/webm":      ".webm",
}

func extFor(contentType string) string {
	t, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return ""
	}
	if e, ok := common[t]; ok {
		return e
	}
	if es, err := mime.ExtensionsByType(t); err == nil && len(es) > 0 {
		return es[0]
	}
	return ""
}
