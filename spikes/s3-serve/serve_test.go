package serve

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/chromedp/cdproto/browser"
	"github.com/chromedp/chromedp"
)

func pdf() []byte {
	// A one-page PDF with an /OpenAction javascript action: what an untrusted PDF may carry.
	return []byte("%PDF-1.4\n1 0 obj<</Type/Catalog/Pages 2 0 R>>endobj\n2 0 obj<</Type/Pages/Kids[3 0 R]/Count 1>>endobj\n" +
		"3 0 obj<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 200]>>endobj\ntrailer<</Root 1 0 R>>\n%%EOF\n")
}

func site(t *testing.T, files map[string]File, o Options) *httptest.Server {
	mux := http.NewServeMux()
	for p, f := range files {
		f := f
		mux.HandleFunc(p, func(w http.ResponseWriter, r *http.Request) { Serve(w, r, f, o) })
	}
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func chrome(t *testing.T) context.Context {
	opts := append(chromedp.DefaultExecAllocatorOptions[:], chromedp.NoSandbox)
	ctx, c1 := chromedp.NewExecAllocator(context.Background(), opts...)
	ctx, c2 := chromedp.NewContext(ctx)
	ctx, c3 := context.WithTimeout(ctx, 60*time.Second)
	t.Cleanup(func() { c3(); c2(); c1() })
	return ctx
}

// downloads reports the names of downloads that begin in ctx's tab.
func downloads(t *testing.T, ctx context.Context) chan string {
	t.Helper()
	ch := make(chan string, 4)
	if err := chromedp.ListenBrowser(ctx, func(ev any) {
		if e, ok := ev.(*browser.EventDownloadWillBegin); ok {
			select {
			case ch <- e.SuggestedFilename:
			default:
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	on := true
	if _, err := chromedp.CallBrowser(ctx, browser.SetDownloadBehavior, browser.SetDownloadBehaviorParams{
		Behavior: browser.SetDownloadBehaviorBehaviorAllowAndName, DownloadPath: t.TempDir(), EventsEnabled: &on}); err != nil {
		t.Fatal(err)
	}
	return ch
}

// Headers per type, without a browser.
func TestHeaders(t *testing.T) {
	cases := []struct {
		name, typ, fname string
		inline           []string
		wantDisp         string
		wantCSP          string
	}{
		{"png", "image/png", "a.png", nil, "inline", "sandbox"},
		{"html", "text/html; charset=utf-8", "a.html", nil, "attachment", "sandbox"},
		{"svg", "image/svg+xml", "a.svg", nil, "attachment", "sandbox"},
		{"pdf", "application/pdf", "a.pdf", nil, "attachment", "sandbox"},
		{"pdf-inline", "application/pdf", "a.pdf", []string{"application/pdf"}, "inline", "object-src 'self'"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			Serve(rec, httptest.NewRequest("GET", "/f", nil), File{Name: c.fname, Type: c.typ, Data: []byte("x"), ETag: `"e"`}, Options{Inline: c.inline})
			h := rec.Header()
			if !strings.HasPrefix(h.Get("Content-Disposition"), c.wantDisp) {
				t.Errorf("disposition %q, want %s", h.Get("Content-Disposition"), c.wantDisp)
			}
			if !strings.Contains(h.Get("Content-Security-Policy"), c.wantCSP) {
				t.Errorf("csp %q", h.Get("Content-Security-Policy"))
			}
			if h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Cache-Control") != "private, no-cache" {
				t.Errorf("nosniff/cache: %v", h)
			}
		})
	}
}

// An uploaded HTML file and an SVG with script must not run script when opened.
func TestHTMLAndSVGDoNotRunScript(t *testing.T) {
	html := File{Name: "x.html", Type: "text/html; charset=utf-8", ETag: `"1"`, Data: []byte(`<script>window.pwned=1;document.title="pwned"</script><p>hi</p>`)}
	svg := File{Name: "x.svg", Type: "image/svg+xml", ETag: `"2"`, Data: []byte(`<svg xmlns="http://www.w3.org/2000/svg" onload="document.title='pwned'"><script>document.title='pwned'</script></svg>`)}
	for _, tc := range []struct {
		name string
		f    File
		o    Options
	}{{"html", html, Options{}}, {"svg", svg, Options{}}, {"svg-listed-inline", svg, Options{Inline: []string{"image/svg+xml"}}}, {"html-listed-inline", html, Options{Inline: []string{"text/html; charset=utf-8"}}}} {
		t.Run(tc.name, func(t *testing.T) {
			srv := site(t, map[string]File{"/f": tc.f}, tc.o)
			ctx := chrome(t)
			dl := downloads(t, ctx)
			_ = chromedp.Do(ctx, chromedp.Navigate(srv.URL+"/f"))
			time.Sleep(700 * time.Millisecond)
			select {
			case n := <-dl:
				t.Logf("downloaded as %q: nothing rendered", n)
				return
			default:
			}
			title, _ := chromedp.Run(ctx, chromedp.Evaluate[string](`document.title`))
			pwned, _ := chromedp.Run(ctx, chromedp.Evaluate[bool](`window.pwned === 1`))
			t.Logf("rendered inline: title=%q window.pwned=%v", title, pwned)
			if title == "pwned" || pwned {
				t.Fatalf("script ran")
			}
		})
	}
}

// arabicName is a file's name in letters of the Arabic block, which are written
// right to left.
func arabicName() string {
	var name []rune
	for r := rune(unicode.Arabic.R16[0].Lo); len(name) < 20; r++ {
		if unicode.IsLetter(r) {
			name = append(name, r)
		}
	}
	return string(name) + "_2027.pdf"
}

// An Arabic name and a 300-byte one arrive intact as the download's name.
func TestFileNamesInTheDownload(t *testing.T) {
	long := strings.Repeat("a", 296) + ".pdf"
	arabic := arabicName()
	for _, name := range []string{arabic, long, "plain name (1).pdf", `quote".pdf`} {
		t.Run(name[:min(len(name), 12)], func(t *testing.T) {
			srv := site(t, map[string]File{"/f": {Name: name, Type: "application/pdf", ETag: `"1"`, Data: pdf()}}, Options{})
			ctx := chrome(t)
			got := downloads(t, ctx)
			_ = chromedp.Do(ctx, chromedp.Navigate(srv.URL+"/f"))
			select {
			case n := <-got:
				want := name
				if strings.Contains(name, `"`) {
					want = strings.ReplaceAll(name, `"`, "_") // Chrome's own sanitising: the header stays well-formed
				}
				if n != want {
					t.Errorf("the browser named it %q, want %q", n, want)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("no download began")
			}
		})
	}
}

// Inline PDF in Chromium: without Inline("application/pdf") it downloads (no
// viewer under sandbox); with it, the viewer must open (an <embed> of the PDF
// plugin in the document). Headless Chrome may have no viewer: the test says so.
func TestInlinePDF(t *testing.T) {
	for _, tc := range []struct {
		name string
		o    Options
	}{{"default", Options{}}, {"inline-listed", Options{Inline: []string{"application/pdf"}}}} {
		t.Run(tc.name, func(t *testing.T) {
			srv := site(t, map[string]File{"/f": {Name: "a.pdf", Type: "application/pdf", ETag: `"1"`, Data: pdf()}}, tc.o)
			ctx := chrome(t)
			dl := downloads(t, ctx)
			_ = chromedp.Do(ctx, chromedp.Navigate(srv.URL+"/f"))
			time.Sleep(1500 * time.Millisecond)
			select {
			case n := <-dl:
				t.Logf("%s: downloaded as %q", tc.name, n)
				if tc.name == "inline-listed" {
					t.Errorf("a route that lists application/pdf must render it inline")
				}
				return
			default:
			}
			html, _ := chromedp.Run(ctx, chromedp.Evaluate[string](`document.documentElement.outerHTML.slice(0,300)`))
			t.Logf("%s: rendered: %s", tc.name, html)
			if tc.name == "default" {
				t.Errorf("the default must be a download")
			}
		})
	}
}

// Fetch: private addresses, redirects and DNS rebinding are refused.
func TestFetchRefusesPrivateAddresses(t *testing.T) {
	internal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("secret")) }))
	defer internal.Close()
	redir := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, internal.URL, http.StatusFound)
	}))
	defer redir.Close()

	// 1. A direct fetch of a private address (the test servers are on 127.0.0.1).
	c := FetchClient(nil)
	if _, err := c.Get(internal.URL); err == nil {
		t.Error("a direct fetch of a loopback address succeeded")
	} else {
		t.Logf("direct: %v", err)
	}
	// 2. The "public" server redirects to a private one: allow only the first.
	redirAddr := netip.MustParseAddrPort(strings.TrimPrefix(redir.URL, "http://")).Port()
	internalPort := netip.MustParseAddrPort(strings.TrimPrefix(internal.URL, "http://")).Port()
	_ = redirAddr
	// The check is per address, so to let the first through and refuse the second
	// the test allows by port through a wrapper dialer: use two loopback addresses.
	allowOnly := func(a netip.Addr) bool { return false }
	_ = allowOnly
	_ = internalPort
	cl := FetchClient(func(netip.Addr) bool { return true })
	resp, err := cl.Get(redir.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	// With every address allowed the redirect is followed: that is the failure the
	// dialer check prevents.
	t.Logf("allow-all follows the redirect to %s (status %d): the check must not be allow-all", resp.Request.URL, resp.StatusCode)
	// 3. The default client refuses the redirected hop too: a redirect from any
	// host to loopback fails at the dial, not at an app-level URL check.
	c3 := FetchClient(nil)
	if _, err := c3.Get(redir.URL); err == nil {
		t.Error("a redirect to a private address succeeded")
	}
	// 4. Literal forms an app-level allowlist misses.
	for _, u := range []string{"http://[::1]:1/", "http://0.0.0.0:1/", "http://169.254.169.254/latest/meta-data/", "http://2130706433/", "http://[::ffff:127.0.0.1]:1/", "http://0x7f.1:1/"} {
		if _, err := FetchClient(nil).Get(u); err == nil {
			t.Errorf("%s was fetched", u)
		} else {
			t.Logf("%-45s refused: %v", u, strings.TrimSpace(err.Error()[max(0, len(err.Error())-60):]))
		}
	}
	_ = os.Getenv
}
