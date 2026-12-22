package chrometest

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/chromedp/cdproto/browser"
	"github.com/chromedp/chromedp"
	"github.com/epistemer/files"
	"github.com/epistemer/files/filestest"
)

const pdf = "%PDF-1.4\n1 0 obj<</Type/Catalog/Pages 2 0 R>>endobj\n2 0 obj<</Type/Pages/Kids[3 0 R]/Count 1>>endobj\n" +
	"3 0 obj<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 200]>>endobj\ntrailer<</Root 1 0 R>>\n%%EOF\n"

const html = `<!doctype html><html><head><title>clean</title></head><body onload="window.pwned=1"><script>document.title='pwned';window.pwned=1</script></body></html>`

const svg = `<svg xmlns="http://www.w3.org/2000/svg" onload="document.title='pwned'"><script>document.title='pwned'</script></svg>`

func chrome(t *testing.T) context.Context {
	t.Helper()
	found := false
	for _, b := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "chrome"} {
		if _, err := exec.LookPath(b); err == nil {
			found = true
			break
		}
	}
	if !found {
		if os.Getenv("FILES_CHROME") == "1" {
			t.Fatal("FILES_CHROME=1 and no Chrome is installed")
		}
		t.Skip("no Chrome installed")
	}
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

// site serves one file at /f with Serve, or at /l with a link for "staff:1".
func site(t *testing.T, name, data string, private bool, opts ...files.ServeOption) string {
	t.Helper()
	f := filestest.New(t)
	var po []files.PutOption
	if private {
		po = append(po, files.Private())
	}
	file, err := f.Put(context.Background(), name, bytes.NewReader([]byte(data)), po...)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/f", func(w http.ResponseWriter, r *http.Request) {
		if err := f.Serve(w, r, file.Key, opts...); err != nil {
			http.NotFound(w, r)
		}
	})
	mux.HandleFunc("/l", func(w http.ResponseWriter, r *http.Request) {
		l, err := f.Link(r.Context(), file.Key, "staff:1")
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, "/files/l/"+l.Token, http.StatusSeeOther)
	})
	mux.HandleFunc("/files/l/{token}", func(w http.ResponseWriter, r *http.Request) {
		if err := f.ServeLink(w, r, r.PathValue("token"), "staff:1", opts...); err != nil {
			http.NotFound(w, r)
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL
}

// open navigates and says what Chrome did: the download's name, or "" when
// it rendered the response in the tab.
func open(t *testing.T, url string) (ctx context.Context, downloaded string) {
	t.Helper()
	ctx = chrome(t)
	dl := downloads(t, ctx)
	_ = chromedp.Do(ctx, chromedp.Navigate(url))
	select {
	case n := <-dl:
		return ctx, n
	case <-time.After(1500 * time.Millisecond):
		return ctx, ""
	}
}

// HTML and SVG download by default; listed inline, their scripts don't run.
func TestActiveContentNeverRuns(t *testing.T) {
	for _, c := range []struct {
		name, file, data string
		inline           []string
		wantDownload     bool
	}{
		{"html", "x.html", html, nil, true},
		{"svg", "x.svg", svg, nil, true},
		{"svg-listed", "x.svg", svg, []string{"image/svg+xml"}, false},
		{"html-listed", "x.html", html, []string{"text/html; charset=utf-8"}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			var opts []files.ServeOption
			if c.inline != nil {
				opts = append(opts, files.Inline(c.inline...))
			}
			ctx, dl := open(t, site(t, c.file, c.data, false, opts...)+"/f")
			if (dl != "") != c.wantDownload {
				t.Fatalf("downloaded %q, want a download: %v", dl, c.wantDownload)
			}
			if dl != "" {
				return
			}
			title, _ := chromedp.Run(ctx, chromedp.Evaluate[string](`document.title`))
			pwned, _ := chromedp.Run(ctx, chromedp.Evaluate[bool](`window.pwned === 1`))
			if title == "pwned" || pwned {
				t.Fatal("a script ran")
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

// Names arrive as the download's name, the UTF-8 one where it isn't ASCII.
func TestNamesInTheDownload(t *testing.T) {
	for _, name := range []string{arabicName(), strings.Repeat("a", 200) + ".pdf", "plain name (1).pdf", "100% done.pdf"} {
		t.Run(name[:min(len(name), 12)], func(t *testing.T) {
			if _, dl := open(t, site(t, name, pdf, false)+"/f"); dl != name {
				t.Fatalf("Chrome named it %q, want %q", dl, name)
			}
		})
	}
}

// PDF downloads by default and opens in the viewer when the route lists it,
// through Serve and through a link to a private file alike.
func TestInlinePDF(t *testing.T) {
	for _, c := range []struct {
		name         string
		private      bool
		path         string
		inline       bool
		wantDownload bool
	}{
		{"default", false, "/f", false, true},
		{"listed", false, "/f", true, false},
		{"link-default", true, "/l", false, true},
		{"link-listed", true, "/l", true, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			var opts []files.ServeOption
			if c.inline {
				opts = append(opts, files.Inline("application/pdf"))
			}
			ctx, dl := open(t, site(t, "a.pdf", pdf, c.private, opts...)+c.path)
			if (dl != "") != c.wantDownload {
				doc, _ := chromedp.Run(ctx, chromedp.Evaluate[string](`document.documentElement.outerHTML.slice(0,200)`))
				t.Fatalf("downloaded %q, want a download: %v; page: %s", dl, c.wantDownload, doc)
			}
		})
	}
}

// A private file's Serve route shows nothing.
func TestPrivateNotServed(t *testing.T) {
	ctx, dl := open(t, site(t, "a.pdf", pdf, true)+"/f")
	body, _ := chromedp.Run(ctx, chromedp.Evaluate[string](`document.body ? document.body.innerText : ""`))
	if dl != "" || strings.Contains(body, "PDF") {
		t.Fatalf("download %q, body %q", dl, body)
	}
}
