package s3spike

import (
	"bytes"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
)

// capture is a server that answers like S3 just enough and records what a
// client sent: a range reply for any ranged GET, 200 + ETag for a PUT. It
// keeps connections alive (the real gateway under test answers
// "Connection: close"), and speaks TLS when asked, since the AWS SDK changes
// its request checksums over TLS.
type capture struct {
	srv  *httptest.Server
	mu   sync.Mutex
	hdrs []http.Header
	n    int
}

func newCapture(t testing.TB, tlsOn bool) *capture {
	c := &capture{}
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.mu.Lock()
		c.hdrs = append(c.hdrs, r.Header.Clone())
		c.n++
		c.mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.Header.Get("Range") != "":
			data := bytes.Repeat([]byte("x"), 500)
			w.Header().Set("Content-Range", "bytes 0-499/1048576")
			w.Header().Set("Content-Length", "500")
			w.Header().Set("ETag", `"abc"`)
			w.WriteHeader(http.StatusPartialContent)
			w.Write(data)
		case r.Method == http.MethodPut || r.Method == http.MethodPost:
			io.Copy(io.Discard, r.Body)
			w.Header().Set("ETag", `"abc"`)
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusOK)
		}
	})
	if tlsOn {
		c.srv = httptest.NewTLSServer(h)
	} else {
		c.srv = httptest.NewServer(h)
	}
	t.Cleanup(c.srv.Close)
	return c
}

func (c *capture) interesting() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	seen := map[string]bool{}
	for _, h := range c.hdrs {
		for k, v := range h {
			lk := strings.ToLower(k)
			if strings.Contains(lk, "checksum") || strings.Contains(lk, "trailer") || lk == "content-encoding" ||
				lk == "x-amz-decoded-content-length" || lk == "content-md5" || lk == "x-amz-content-sha256" {
				val := strings.Join(v, ",")
				if lk == "x-amz-checksum-crc32" || lk == "x-amz-decoded-content-length" {
					val = "…"
				}
				seen[k+"="+val] = true
			}
		}
	}
	var out []string
	for s := range seen {
		out = append(out, s)
	}
	sort.Strings(out)
	return strings.Join(out, " ")
}

func insecure() *http.Client {
	return &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, MaxIdleConnsPerHost: 32}}
}

// Against a server that keeps connections alive, do the clients reuse them
// across ranged reads (the S3 gateway under test closes after every reply, so
// reuse can't be seen there)?
func TestRangeReuseOnKeepAliveServer(t *testing.T) {
	ctx := context.Background()
	for _, m := range makers("") {
		t.Run(m.name, func(t *testing.T) {
			cp := newCapture(t, false)
			var mm mk
			for _, x := range makers(cp.srv.URL) {
				if x.name == m.name {
					mm = x
				}
			}
			r, hc := newRec()
			c := mm.new(t, hc)
			for i := 0; i < 20; i++ {
				if _, err := c.GetRange(ctx, "k", int64(i*1000), 500); err != nil {
					t.Fatal(err)
				}
			}
			t.Logf("20 ranged reads against a keep-alive server: %s", r.summary())
			if r.conns.Load() > 2 {
				t.Errorf("%d connections for 20 reads", r.conns.Load())
			}
		})
	}
}

// Request checksums over TLS, the setting that breaks some providers.
func TestChecksumHeadersOverTLS(t *testing.T) {
	ctx := context.Background()
	for _, m := range makers("") {
		t.Run(m.name, func(t *testing.T) {
			cp := newCapture(t, true)
			var mm mk
			for _, x := range makers(cp.srv.URL) {
				if x.name == m.name {
					mm = x
				}
			}
			c := mm.new(t, insecure())
			if err := c.Put(ctx, "k", "text/plain", "a.txt", strings.NewReader("hello world"), 11); err != nil {
				t.Fatalf("put: %v", err)
			}
			t.Logf("a small PutObject over TLS sends: %s", cp.interesting())
		})
	}
	_ = fmt.Sprint
}
