package chrometest

import (
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// A drawing 40 wide and 30 high whose scripts each ask the server for /ran.
const busy = `<svg xmlns="http://www.w3.org/2000/svg" width="40" height="30" onload="fetch('/ran?onload')">` +
	`<rect width="40" height="30" fill="red"/><script>fetch('/ran?script');document.title='pwned'</script>` +
	`<image href="/ran?image" width="9" height="9"/></svg>`

// An SVG that a page shows as a picture is drawn, though Serve sends it as a download,
// and nothing in it runs or is fetched.
func TestSVGInAnImg(t *testing.T) {
	for _, c := range []struct {
		name, page string
		img, runs  bool
	}{
		{"img", `<!doctype html><title>clean</title><img src="/f">`, true, false},
		// What the test would see if a script ran.
		{"written in the page", `<!doctype html><title>clean</title>` + busy, false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			at, err := url.Parse(site(t, "x.svg", busy, false))
			if err != nil {
				t.Fatal(err)
			}
			var ran atomic.Int32
			mux := http.NewServeMux()
			mux.Handle("/f", httputil.NewSingleHostReverseProxy(at))
			mux.HandleFunc("/ran", func(http.ResponseWriter, *http.Request) { ran.Add(1) })
			mux.HandleFunc("/{$}", func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				_, _ = strings.NewReader(c.page).WriteTo(w)
			})
			srv := httptest.NewServer(mux)
			t.Cleanup(srv.Close)

			ctx, dl := open(t, srv.URL+"/")
			if dl != "" {
				t.Fatalf("the page downloaded %q", dl)
			}
			time.Sleep(500 * time.Millisecond) // for what a script would ask for
			title, err := chromedp.Run(ctx, chromedp.Evaluate[string](`document.title`))
			if err != nil {
				t.Fatal(err)
			}
			if got := title == "pwned"; got != c.runs || (ran.Load() > 0) != c.runs {
				t.Errorf("title %q and %d requests from the drawing, want a script to run: %v", title, ran.Load(), c.runs)
			}
			if !c.img {
				return
			}
			width, err := chromedp.Run(ctx, chromedp.Evaluate[int](`document.images[0].naturalWidth`))
			if err != nil || width != 40 {
				t.Errorf("the picture is %d wide, %v, want 40", width, err)
			}
		})
	}
}
