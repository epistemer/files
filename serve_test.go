package files_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/epistemer/cfgx"
	"github.com/epistemer/files"
	"github.com/epistemer/files/filestest"
	bolt "go.etcd.io/bbolt"
)

const pdfDoc = "%PDF-1.4\n1 0 obj<</Type/Catalog/Pages 2 0 R>>endobj\n2 0 obj<</Type/Pages/Kids[3 0 R]/Count 1>>endobj\n" +
	"3 0 obj<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 200]>>endobj\ntrailer<</Root 1 0 R>>\n%%EOF\n"

// counting records every OpenRange, so a test can see what reached the store.
type counting struct {
	*filestest.Memory
	mu    sync.Mutex
	opens [][2]int64
}

func (c *counting) OpenRange(ctx context.Context, key string, off, n int64) (io.ReadCloser, error) {
	c.mu.Lock()
	c.opens = append(c.opens, [2]int64{off, n})
	c.mu.Unlock()
	return c.Memory.OpenRange(ctx, key, off, n)
}

func withStore(t *testing.T, cfg *filestest.Config) (*files.Files, *counting) {
	t.Helper()
	db, err := bolt.Open(filepath.Join(t.TempDir(), "i.db"), 0o600, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	s := &counting{Memory: filestest.NewMemory()}
	f, err := files.New(s, db, cfg, filestest.Held())
	if err != nil {
		t.Fatal(err)
	}
	return f, s
}

func get(t *testing.T, serve func(http.ResponseWriter, *http.Request) error, target string, h map[string]string) (*httptest.ResponseRecorder, error) {
	t.Helper()
	method := http.MethodGet
	if m, ok := h["method"]; ok {
		method = m
	}
	r := httptest.NewRequest(method, target, nil)
	for k, v := range h {
		if k != "method" {
			r.Header.Set(k, v)
		}
	}
	w := httptest.NewRecorder()
	return w, serve(w, r)
}

func serveKey(f *files.Files, key string, opts ...files.ServeOption) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error { return f.Serve(w, r, key, opts...) }
}

func TestServeHeaders(t *testing.T) {
	f := filestest.New(t)
	cases := []struct {
		name, data, target string
		inline             []string
		disp, csp          string
	}{
		{"a.png", string(png), "/", nil, "inline", "sandbox"},
		{"a.png", string(png), "/?download", nil, "attachment", "sandbox"},
		{"a.html", "<!doctype html><html><script>x()</script></html>", "/", nil, "attachment", "sandbox"},
		{"a.svg", svg, "/", nil, "attachment", "sandbox"},
		{"a.svg", svg, "/", []string{"image/svg+xml"}, "inline", "sandbox"},
		{"a.pdf", pdfDoc, "/", nil, "attachment", "sandbox"},
		{"a.pdf", pdfDoc, "/", []string{"application/pdf"}, "inline", "object-src 'self'"},
		{"a.pdf", pdfDoc, "/?download=1", []string{"application/pdf"}, "attachment", "sandbox"},
		{"a.png", string(png), "/", []string{"application/pdf"}, "attachment", "sandbox"},
	}
	for _, c := range cases {
		t.Run(c.name+c.target+strings.Join(c.inline, ","), func(t *testing.T) {
			file := put(t, f, c.name, []byte(c.data))
			var opts []files.ServeOption
			if c.inline != nil {
				opts = append(opts, files.Inline(c.inline...))
			}
			w, err := get(t, serveKey(f, file.Key, opts...), c.target, nil)
			if err != nil || w.Code != 200 || w.Body.String() != c.data {
				t.Fatalf("%d %v %q", w.Code, err, w.Body.String())
			}
			h := w.Result().Header
			if !strings.HasPrefix(h.Get("Content-Disposition"), c.disp+";") ||
				!strings.Contains(h.Get("Content-Security-Policy"), c.csp) ||
				h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Content-Type") != file.ContentType ||
				h.Get("ETag") != `"`+file.SHA256+`"` || h.Get("Cache-Control") != "private, no-cache" ||
				h.Get("Last-Modified") == "" || h.Get("Referrer-Policy") != "" {
				t.Fatalf("headers %v", h)
			}
			pdfInline := c.csp == "object-src 'self'"
			if (h.Get("Cross-Origin-Resource-Policy") == "same-origin") != pdfInline ||
				(h.Get("X-Permitted-Cross-Domain-Policies") == "none") != pdfInline {
				t.Fatalf("PDF headers %v", h)
			}
		})
	}
	file := put(t, f, "a.png", png)
	w, _ := get(t, serveKey(f, file.Key, files.CacheControl("public, max-age=60")), "/", nil)
	if w.Header().Get("Cache-Control") != "public, max-age=60" {
		t.Fatal("CacheControl ignored")
	}
	txt := put(t, f, "a.txt", []byte("hello, world\n"))
	w, _ = get(t, serveKey(f, txt.Key, files.Inline("text/plain")), "/", nil)
	if !strings.HasPrefix(w.Header().Get("Content-Disposition"), "inline;") {
		t.Fatalf("Inline(text/plain) for %s: %s", txt.ContentType, w.Header().Get("Content-Disposition"))
	}
	if !strings.Contains(strings.Join(files.DefaultInline(), " "), "image/png") ||
		strings.Contains(strings.Join(files.DefaultInline(), " "), "svg") {
		t.Fatal(files.DefaultInline())
	}
}

func TestServeNames(t *testing.T) {
	f := filestest.New(t)
	for name, want := range map[string]string{
		"report.pdf":           `attachment; filename="report.pdf"`,
		"r\u00e9sum\u00e9.png": `inline; filename="r_sum_.png"; filename*=UTF-8''r%C3%A9sum%C3%A9.png`,
		`a "b";c.png`:          `inline; filename="a _b_;c.png"; filename*=UTF-8''a%20%22b%22%3Bc.png`,
		"100% done.png":        `inline; filename="100_ done.png"; filename*=UTF-8''100%25%20done.png`,
	} {
		data := png
		if strings.HasSuffix(name, ".pdf") {
			data = []byte(pdfDoc)
		}
		file := put(t, f, name, data)
		w, _ := get(t, serveKey(f, file.Key), "/", nil)
		if got := w.Header().Get("Content-Disposition"); got != want {
			t.Errorf("%q: %s", name, got)
		}
	}
}

func TestServeRefuses(t *testing.T) {
	f := filestest.New(t)
	priv := put(t, f, "id.png", png, files.Private())
	scoped := put(t, f, "a.png", png, files.WithScope(merchant.Of("4")))
	rel := put(t, f, "r.png", png)
	clock := filestest.ClockOf(t, f)
	clock.Advance(16 * time.Minute)
	filestest.Sweep(t, f, filestest.Held(priv.Key, scoped.Key))
	for key, want := range map[string]error{
		priv.Key:                           files.ErrNotFound,
		"../etc/passwd":                    files.ErrNotFound,
		"0123456789abcdef0123456789abcdef": files.ErrNotFound,
		rel.Key:                            files.ErrNotFound,
	} {
		w, err := get(t, serveKey(f, key), "/", nil)
		if !errors.Is(err, want) || w.Body.Len() != 0 || w.Header().Get("Content-Type") != "" {
			t.Errorf("%s: %v, %d bytes", key, err, w.Body.Len())
		}
	}
	if _, err := get(t, serveKey(f, scoped.Key, files.ServeScope(merchant.Of("5"))), "/", nil); !errors.Is(err, files.ErrScope) {
		t.Fatalf("other scope: %v", err)
	}
	if w, err := get(t, serveKey(f, scoped.Key, files.ServeScope(merchant.Of("4"))), "/", nil); err != nil || w.Code != 200 {
		t.Fatalf("own scope: %v", err)
	}

	// The record is there and the blob isn't: not found, with no file headers.
	gone := put(t, f, "g.png", png)
	if err := filestest.StoreOf(t, f).Delete(ctx, gone.Key); err != nil {
		t.Fatal(err)
	}
	w, err := get(t, serveKey(f, gone.Key), "/", nil)
	if !errors.Is(err, files.ErrNotFound) || len(w.Header()) != 0 {
		t.Fatalf("missing blob: %v %v", err, w.Header())
	}
	l, err := f.Link(ctx, gone.Key, "s")
	if err != nil {
		t.Fatal(err)
	}
	w, err = get(t, serveLink(f, l.Token, "s"), "/", nil)
	if !errors.Is(err, files.ErrLink) || len(w.Header()) != 0 {
		t.Fatalf("missing blob by link: %v %v", err, w.Header())
	}

	// A private file in another scope says nothing of its scope.
	ps := put(t, f, "p.png", png, files.Private(), files.WithScope(merchant.Of("4")))
	if _, err := get(t, serveKey(f, ps.Key, files.ServeScope(merchant.Of("5"))), "/", nil); !errors.Is(err, files.ErrNotFound) {
		t.Fatalf("private, other scope: %v", err)
	}
}

func TestServeConditionalAndRange(t *testing.T) {
	f, store := withStore(t, filestest.DefaultConfig())
	file := put(t, f, "a.png", png)
	etag := `"` + file.SHA256 + `"`
	lm := file.Created.Truncate(time.Second).Format(http.TimeFormat)
	n := int64(len(png))
	cases := []struct {
		name   string
		h      map[string]string
		code   int
		body   string
		ranges string
		opens  [][2]int64
	}{
		{"whole", nil, 200, string(png), "", [][2]int64{{0, n}}},
		{"head", map[string]string{"method": "HEAD"}, 200, "", "", nil},
		{"etag", map[string]string{"If-None-Match": `"x", ` + etag}, 304, "", "", nil},
		{"weak etag", map[string]string{"If-None-Match": "W/" + etag}, 304, "", "", nil},
		{"star", map[string]string{"If-None-Match": "*"}, 304, "", "", nil},
		{"since", map[string]string{"If-Modified-Since": lm}, 304, "", "", nil},
		{"stale etag wins over since", map[string]string{"If-None-Match": `"x"`, "If-Modified-Since": lm}, 200, string(png), "", [][2]int64{{0, n}}},
		{"range", map[string]string{"Range": "bytes=2-5"}, 206, string(png[2:6]), "bytes 2-5/" + itoa(n), [][2]int64{{2, 4}}},
		{"open range", map[string]string{"Range": "bytes=90-"}, 206, string(png[90:]), "bytes 90-" + itoa(n-1) + "/" + itoa(n), [][2]int64{{90, n - 90}}},
		{"suffix", map[string]string{"Range": "bytes=-3"}, 206, string(png[n-3:]), "bytes " + itoa(n-3) + "-" + itoa(n-1) + "/" + itoa(n), [][2]int64{{n - 3, 3}}},
		{"past the end is cut", map[string]string{"Range": "bytes=0-9999"}, 206, string(png), "bytes 0-" + itoa(n-1) + "/" + itoa(n), [][2]int64{{0, n}}},
		{"head range", map[string]string{"method": "HEAD", "Range": "bytes=2-5"}, 206, "", "bytes 2-5/" + itoa(n), nil},
		{"unsatisfiable", map[string]string{"Range": "bytes=500-"}, 416, "", "bytes */" + itoa(n), nil},
		{"many", map[string]string{"Range": "bytes=0-1,4-5"}, 200, string(png), "", [][2]int64{{0, n}}},
		{"signed", map[string]string{"Range": "bytes=+1-+3"}, 416, "", "bytes */" + itoa(n), nil},
		{"signed suffix", map[string]string{"Range": "bytes=-+3"}, 416, "", "bytes */" + itoa(n), nil},
		{"huge end", map[string]string{"Range": "bytes=2-99999999999999999999"}, 206, string(png[2:]), "bytes 2-" + itoa(n-1) + "/" + itoa(n), [][2]int64{{2, n - 2}}},
		{"huge suffix", map[string]string{"Range": "bytes=-99999999999999999999"}, 206, string(png), "bytes 0-" + itoa(n-1) + "/" + itoa(n), [][2]int64{{0, n}}},
		{"if-range matches", map[string]string{"Range": "bytes=2-5", "If-Range": etag}, 206, string(png[2:6]), "bytes 2-5/" + itoa(n), [][2]int64{{2, 4}}},
		{"if-range differs", map[string]string{"Range": "bytes=2-5", "If-Range": `"x"`}, 200, string(png), "", [][2]int64{{0, n}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			store.opens = nil
			w, err := get(t, serveKey(f, file.Key), "/", c.h)
			if err != nil || w.Code != c.code || w.Body.String() != c.body || w.Header().Get("Content-Range") != c.ranges {
				t.Fatalf("%v %d %d %q", err, w.Code, w.Body.Len(), w.Header().Get("Content-Range"))
			}
			if len(store.opens) != len(c.opens) || (len(c.opens) == 1 && store.opens[0] != c.opens[0]) {
				t.Fatalf("store reads %v, want %v", store.opens, c.opens)
			}
			if c.code == 304 && (w.Header().Get("Content-Type") != "" || w.Header().Get("ETag") != etag) {
				t.Fatalf("304 headers %v", w.Header())
			}
			if (c.code == 200 || c.code == 206) && w.Header().Get("Content-Length") != itoa(int64(len(c.body))) && c.h["method"] != "HEAD" {
				t.Fatalf("Content-Length %s", w.Header().Get("Content-Length"))
			}
		})
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func serveLink(f *files.Files, token, subject string, opts ...files.ServeOption) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error { return f.ServeLink(w, r, token, subject, opts...) }
}

func TestLink(t *testing.T) {
	cfg := filestest.DefaultConfig()
	f := filestest.NewWith(t, cfg, files.WithPrivateDefault())
	clock := filestest.ClockOf(t, f)
	file := put(t, f, "id.pdf", []byte(pdfDoc), files.WithScope(ticket.Of("7")))
	l, err := f.Link(ctx, file.Key, "staff:12")
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Token) != 87 || len(l.ID) != 16 || !l.Expires.Equal(clock.Now().Add(5*time.Minute)) {
		t.Fatalf("link %+v", l)
	}
	if l2, _ := f.Link(ctx, file.Key, "staff:12"); l2.ID == l.ID || l2.Token == l.Token {
		t.Fatal("two links alike")
	}

	w, err := get(t, serveLink(f, l.Token, "staff:12", files.CacheControl("public"), files.Inline("application/pdf")), "/", nil)
	if err != nil || w.Code != 200 || w.Body.String() != pdfDoc {
		t.Fatalf("%v %d", err, w.Code)
	}
	h := w.Header()
	if h.Get("Cache-Control") != "private, no-store" || h.Get("Referrer-Policy") != "no-referrer" ||
		!strings.HasPrefix(h.Get("Content-Disposition"), "inline;") || h.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("headers %v", h)
	}
	// A viewer's range requests use the same link until it expires.
	if w, err := get(t, serveLink(f, l.Token, "staff:12"), "/", map[string]string{"Range": "bytes=0-3"}); err != nil || w.Code != 206 || w.Body.String() != "%PDF" {
		t.Fatalf("range: %v %d", err, w.Code)
	}

	flip := []byte(l.Token)
	flip[30] ^= 1
	bad := map[string]struct{ token, subject string }{
		"other subject":   {l.Token, "staff:13"},
		"subject prefix":  {l.Token, "staff:1"},
		"empty subject":   {l.Token, ""},
		"altered":         {string(flip), "staff:12"},
		"short":           {l.Token[:86], "staff:12"},
		"long":            {l.Token + "A", "staff:12"},
		"padded":          {l.Token + "=", "staff:12"},
		"other alphabet":  {strings.ReplaceAll(strings.ReplaceAll(l.Token, "-", "+"), "_", "/") + strings.Repeat("+", 0), "staff:12"},
		"empty":           {"", "staff:12"},
		"a key, not link": {file.Key, "staff:12"},
	}
	if !strings.ContainsAny(l.Token, "-_") {
		delete(bad, "other alphabet")
	}
	for name, c := range bad {
		if w, err := get(t, serveLink(f, c.token, c.subject), "/", nil); !errors.Is(err, files.ErrLink) || w.Body.Len() != 0 {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := get(t, serveLink(f, l.Token, "staff:12", files.ServeScope(ticket.Of("8"))), "/", nil); !errors.Is(err, files.ErrLink) {
		t.Fatalf("other scope: %v", err)
	}
	if _, err := get(t, serveLink(f, l.Token, "staff:12", files.ServeScope(ticket.Of("7"))), "/", nil); err != nil {
		t.Fatalf("own scope: %v", err)
	}
	// Forged under another secret.
	other := filestest.DefaultConfig()
	other.LinkSecret = cfgx.NewSecret(strings.Repeat("z", 32))
	g := filestest.NewWith(t, other)
	gfile := put(t, g, "id.pdf", []byte(pdfDoc))
	forged, _ := g.Link(ctx, gfile.Key, "staff:12")
	if _, err := get(t, serveLink(f, forged.Token, "staff:12"), "/", nil); !errors.Is(err, files.ErrLink) {
		t.Fatalf("forged: %v", err)
	}

	clock.Advance(5*time.Minute - time.Second)
	if _, err := get(t, serveLink(f, l.Token, "staff:12"), "/", nil); err != nil {
		t.Fatalf("a second before expiry: %v", err)
	}
	clock.Advance(time.Second)
	if _, err := get(t, serveLink(f, l.Token, "staff:12"), "/", nil); !errors.Is(err, files.ErrLink) {
		t.Fatalf("expired: %v", err)
	}
}

func TestLinkOptionsAndErrors(t *testing.T) {
	cfg := filestest.DefaultConfig()
	f := filestest.NewWith(t, cfg)
	now := filestest.ClockOf(t, f).Now()
	file := put(t, f, "a.png", png, files.WithScope(ticket.Of("7")))
	for d, want := range map[time.Duration]time.Duration{
		0: 5 * time.Minute, -time.Second: 5 * time.Minute, time.Minute: time.Minute, time.Hour: 5 * time.Minute,
	} {
		l, err := f.Link(ctx, file.Key, "s", files.ValidFor(d))
		if err != nil || !l.Expires.Equal(now.Add(want)) {
			t.Errorf("ValidFor(%v): %v, %v", d, l.Expires.Sub(now), err)
		}
	}
	// Under a second, mid-second: the expiry rounds up, never down.
	clock := filestest.ClockOf(t, f)
	clock.Advance(200 * time.Millisecond)
	short, err := f.Link(ctx, file.Key, "s", files.ValidFor(500*time.Millisecond))
	if err != nil || !short.Expires.After(clock.Now()) {
		t.Fatalf("a short link: %+v, %v", short, err)
	}
	if _, err := get(t, serveLink(f, short.Token, "s"), "/", nil); err != nil {
		t.Fatalf("a short link at once: %v", err)
	}
	clock.Advance(800 * time.Millisecond)
	now = clock.Now()
	cfg.LinkTTL = 3 * time.Hour
	if l, _ := f.Link(ctx, file.Key, "s"); !l.Expires.Equal(now.Add(time.Hour)) {
		t.Errorf("link_ttl over an hour: %v", l.Expires.Sub(now))
	}
	cfg.LinkTTL = 5 * time.Minute
	for name, c := range map[string]struct {
		key, subject string
		opts         []files.LinkOption
		want         error
	}{
		"no subject":  {file.Key, "", nil, files.ErrBadSubject},
		"missing":     {"0123456789abcdef0123456789abcdef", "s", nil, files.ErrNotFound},
		"bad key":     {"x", "s", nil, files.ErrBadKey},
		"other scope": {file.Key, "s", []files.LinkOption{files.LinkScope(ticket.Of("8"))}, files.ErrScope},
	} {
		if _, err := f.Link(ctx, c.key, c.subject, c.opts...); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := f.Link(ctx, file.Key, "s", files.LinkScope(ticket.Of("7"))); err != nil {
		t.Fatal(err)
	}
	l, _ := f.Link(ctx, file.Key, "s")
	cfg.LinkSecret = cfgx.Secret{}
	if _, err := f.Link(ctx, file.Key, "s"); !errors.Is(err, files.ErrLinkSecret) {
		t.Fatalf("Link with no secret: %v", err)
	}
	if _, err := get(t, serveLink(f, l.Token, "s"), "/", nil); !errors.Is(err, files.ErrLinkSecret) {
		t.Fatalf("ServeLink with no secret: %v", err)
	}

	// A released file's link stops working.
	cfg.LinkSecret = filestest.DefaultConfig().LinkSecret
	if err := f.Release(ctx, []string{file.Key}); err != nil {
		t.Fatal(err)
	}
	if _, err := get(t, serveLink(f, l.Token, "s"), "/", nil); !errors.Is(err, files.ErrLink) {
		t.Fatalf("released: %v", err)
	}
}

func TestLinkRotation(t *testing.T) {
	cfg := filestest.DefaultConfig()
	f := filestest.NewWith(t, cfg)
	file := put(t, f, "id.png", png, files.Private())
	old, _ := f.Link(ctx, file.Key, "s")
	cfg.LinkSecretPrevious = cfg.LinkSecret
	cfg.LinkSecret = cfgx.NewSecret(strings.Repeat("n", 32))
	if _, err := get(t, serveLink(f, old.Token, "s"), "/", nil); err != nil {
		t.Fatalf("old link after rotation: %v", err)
	}
	fresh, _ := f.Link(ctx, file.Key, "s")
	cfg.LinkSecretPrevious = cfgx.NewSecret("short") // a short previous is ignored
	if _, err := get(t, serveLink(f, old.Token, "s"), "/", nil); !errors.Is(err, files.ErrLink) {
		t.Fatalf("old link after the previous secret went: %v", err)
	}
	if _, err := get(t, serveLink(f, fresh.Token, "s"), "/", nil); err != nil {
		t.Fatalf("new link: %v", err)
	}
}
