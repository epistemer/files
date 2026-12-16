package files

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

// defaultInline is §6's closed list: concrete raster, audio and video types.
// Never "image/*", SVG, HTML or PDF.
var defaultInline = []string{
	"image/png", "image/jpeg", "image/gif", "image/webp", "image/avif",
	"audio/mpeg", "audio/ogg", "audio/mp4", "audio/flac", "audio/wav",
	"video/mp4", "video/webm", "video/ogg",
}

// DefaultInline returns a copy of the types Serve shows inline when a route
// passes no Inline option, so a route can add to it:
// Inline(append(files.DefaultInline(), "application/pdf")...).
func DefaultInline() []string { return slices.Clone(defaultInline) }

// ServeOption changes how Serve and ServeLink answer.
type ServeOption func(*serveOptions)

type serveOptions struct {
	inline       []string
	cacheControl string
	scope        string
	hasScope     bool
}

// Inline replaces the list of types shown inline. A type not on the list is
// always sent as an attachment. Listing "application/pdf" also sends the
// headers Chromium's viewer needs and nothing more (ADR 0003).
func Inline(types ...string) ServeOption {
	return func(o *serveOptions) { o.inline = slices.Clone(types) }
}

// CacheControl replaces Serve's "private, no-cache". ServeLink ignores it.
func CacheControl(v string) ServeOption { return func(o *serveOptions) { o.cacheControl = v } }

// ServeScope is RequireScope for Serve and ServeLink.
func ServeScope(s Scope) ServeOption {
	return func(o *serveOptions) { o.scope, o.hasScope = s.String(), true }
}

func serveOpts(opts []ServeOption) serveOptions {
	o := serveOptions{inline: defaultInline, cacheControl: "private, no-cache"}
	for _, fn := range opts {
		fn(&o)
	}
	return o
}

func (o serveOptions) check(r record) error {
	if o.hasScope && r.Scope != o.scope {
		return ErrScope
	}
	return nil
}

// Serve answers r with the public file at key (§6). A key that isn't one or
// isn't stored, or is Releasing, or is private, is ErrNotFound; a scope
// mismatch is ErrScope. Serve authorises nobody: the route does. Once the
// headers are written an error is logged, not returned.
func (f *Files) Serve(w http.ResponseWriter, r *http.Request, key string, opts ...ServeOption) error {
	o := serveOpts(opts)
	rec, err := f.servable(key)
	switch {
	case errors.Is(err, ErrBadKey):
		return ErrNotFound
	case err != nil:
		return err
	}
	if rec.Private { // before the scope, so another scope learns nothing
		return ErrNotFound
	}
	if err := o.check(rec); err != nil {
		return err
	}
	return f.serve(w, r, key, rec, o, o.cacheControl, false)
}

// serve writes a file: headers from the record, conditionals and HEAD from
// the index alone, and one range at most from the store. It sets no header
// until it knows it will answer, so a route's error page inherits none.
func (f *Files) serve(w http.ResponseWriter, r *http.Request, key string, rec record, o serveOptions, cacheControl string, link bool) error {
	etag := `"` + rec.SHA256 + `"`
	modified := rec.Created.Truncate(time.Second)
	status, offset, length, size := http.StatusOK, int64(0), rec.Size, rec.Size
	var contentRange string
	switch {
	case notModified(r, etag, modified):
		status = http.StatusNotModified
	case r.Header.Get("Range") != "" && ifRange(r, etag, modified):
		start, n, ok, many := parseRange(r.Header.Get("Range"), size)
		switch {
		case many: // more than one range: answered whole (RFC 9110 §14.2)
		case !ok:
			status, contentRange = http.StatusRequestedRangeNotSatisfiable, "bytes */"+strconv.FormatInt(size, 10)
		default:
			status, offset, length = http.StatusPartialContent, start, n
			contentRange = "bytes " + strconv.FormatInt(start, 10) + "-" +
				strconv.FormatInt(start+n-1, 10) + "/" + strconv.FormatInt(size, 10)
		}
	}
	var body io.ReadCloser = http.NoBody
	if (status == http.StatusOK || status == http.StatusPartialContent) && r.Method != http.MethodHead && length > 0 {
		rc, err := f.store.OpenRange(r.Context(), key, offset, length)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				f.log.Error("files: an indexed file is missing from the store", "key", key)
				return ErrNotFound
			}
			return ErrBackend.Wrap(err)
		}
		body = rc
	}
	defer body.Close()

	h := w.Header()
	// ?download saves the file, so it gets the strict policy too.
	inline := inlineType(o.inline, rec.ContentType) && !r.URL.Query().Has("download")
	csp := "default-src 'none'; style-src 'unsafe-inline'; sandbox"
	if inline && mediaType(rec.ContentType) == "application/pdf" {
		csp = "default-src 'none'; object-src 'self'"
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("X-Permitted-Cross-Domain-Policies", "none")
	}
	disp := "attachment"
	if inline {
		disp = "inline"
	}
	h.Set("Content-Security-Policy", csp)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", cacheControl)
	if link {
		h.Set("Referrer-Policy", "no-referrer")
	}
	h.Set("Content-Disposition", disposition(disp, rec.Name))
	h.Set("ETag", etag)
	h.Set("Last-Modified", modified.Format(http.TimeFormat))
	h.Set("Accept-Ranges", "bytes")
	switch status {
	case http.StatusNotModified:
		w.WriteHeader(status)
		return nil
	case http.StatusRequestedRangeNotSatisfiable:
		h.Set("Content-Range", contentRange)
		w.WriteHeader(status)
		return nil
	case http.StatusPartialContent:
		h.Set("Content-Range", contentRange)
	}
	h.Set("Content-Type", rec.ContentType)
	h.Set("Content-Length", strconv.FormatInt(length, 10))
	w.WriteHeader(status)
	if r.Method == http.MethodHead {
		return nil
	}
	if _, err := io.CopyN(w, body, length); err != nil && !errors.Is(r.Context().Err(), context.Canceled) {
		f.log.Warn("files: a response ended early", "key", key, "error", err)
	}
	return nil
}

// mediaType is a content type without its parameters, lower-cased.
func mediaType(t string) string {
	base, _, _ := strings.Cut(t, ";")
	return strings.ToLower(strings.TrimSpace(base))
}

// inlineType matches by media type, so "text/plain" lists the sniffed
// "text/plain; charset=utf-8".
func inlineType(list []string, ctype string) bool {
	base := mediaType(ctype)
	for _, t := range list {
		if mediaType(t) == base {
			return true
		}
	}
	return false
}

// disposition writes the name twice: an ASCII fallback and, when it
// differs, the UTF-8 name as filename* (RFC 6266).
func disposition(disp, name string) string {
	var fb strings.Builder
	for _, c := range name {
		if c < 0x20 || c > 0x7e || c == '"' || c == '\\' || c == '%' {
			fb.WriteByte('_')
		} else {
			fb.WriteRune(c)
		}
	}
	v := disp + `; filename="` + fb.String() + `"`
	if fb.String() != name {
		v += "; filename*=UTF-8''" + attrEscape(name)
	}
	return v
}

// attrEscape percent-encodes every byte that isn't an attr-char (RFC 8187).
func attrEscape(s string) string {
	const hexd = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || strings.IndexByte("!#$&+-.^_`|~", c) >= 0 {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(hexd[c>>4])
		b.WriteByte(hexd[c&15])
	}
	return b.String()
}

func etagMatch(list, etag string) bool {
	for t := range strings.SplitSeq(list, ",") {
		t = strings.TrimSpace(t)
		if t == "*" || strings.TrimPrefix(t, "W/") == etag {
			return true
		}
	}
	return false
}

func notModified(r *http.Request, etag string, modified time.Time) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	if inm := r.Header.Get("If-None-Match"); inm != "" {
		return etagMatch(inm, etag)
	}
	if ims, err := http.ParseTime(r.Header.Get("If-Modified-Since")); err == nil {
		return !modified.After(ims)
	}
	return false
}

// ifRange says whether a Range applies: no If-Range, or one naming this file.
func ifRange(r *http.Request, etag string, modified time.Time) bool {
	ir := r.Header.Get("If-Range")
	if ir == "" {
		return true
	}
	if strings.HasPrefix(ir, `"`) {
		return ir == etag // a strong comparison
	}
	t, err := http.ParseTime(ir)
	return err == nil && modified.Equal(t)
}

// parseRange reads one "bytes=" range against size. many is set for a list
// of ranges or any other unit, which are answered whole; ok is false for one
// range that can't be satisfied.
func parseRange(v string, size int64) (start, length int64, ok, many bool) {
	spec, found := strings.CutPrefix(v, "bytes=")
	if !found || strings.Contains(spec, ",") {
		return 0, 0, false, true
	}
	a, b, found := strings.Cut(strings.TrimSpace(spec), "-")
	if !found {
		return 0, 0, false, true
	}
	if !digits(a) || !digits(b) || (a == "" && b == "") {
		return 0, 0, false, false
	}
	if a == "" { // the last b bytes
		n, err := strconv.ParseInt(b, 10, 64)
		if err != nil {
			n = size // more digits than int64 holds: all of it
		}
		if n <= 0 || size == 0 {
			return 0, 0, false, false
		}
		n = min(n, size)
		return size - n, n, true, false
	}
	s, err := strconv.ParseInt(a, 10, 64)
	if err != nil || s < 0 || s >= size {
		return 0, 0, false, false
	}
	e := size - 1
	if b != "" {
		if v, err := strconv.ParseInt(b, 10, 64); err == nil {
			if v < s {
				return 0, 0, false, false
			}
			e = min(v, size-1)
		} // more digits than int64 holds: to the end
	}
	return s, e - s + 1, true, false
}

// digits reports whether s is ASCII digits only, or empty (RFC 9110's
// 1*DIGIT; ParseInt would take a sign).
func digits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
