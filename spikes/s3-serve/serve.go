// Package serve is spike S3: the serving headers of brief §6, and a fetch
// helper that refuses private addresses, checked in a browser (headless Chrome)
// and with httptest. Throwaway: the library's Serve reads an index and a Store.
package serve

import (
	"fmt"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"syscall"
	"time"
)

// File is what the index knows.
type File struct {
	Name, Type string
	Data       []byte
	ETag       string
	Modified   time.Time
}

// defaultInline is the brief's closed list: concrete raster, audio and video
// types. Never image/*, never SVG, never PDF.
var defaultInline = map[string]bool{
	"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true, "image/avif": true,
	"audio/mpeg": true, "audio/ogg": true, "audio/mp4": true, "audio/flac": true,
	"video/mp4": true, "video/webm": true,
}

type Options struct {
	Inline       []string // replaces the default list when set
	CacheControl string
}

// Serve is brief §6's header policy.
func Serve(w http.ResponseWriter, r *http.Request, f File, o Options) {
	inline := defaultInline
	if len(o.Inline) > 0 {
		inline = map[string]bool{}
		for _, t := range o.Inline {
			inline[t] = true
		}
	}
	h := w.Header()
	h.Set("Content-Type", f.Type)
	h.Set("X-Content-Type-Options", "nosniff")
	csp := "default-src 'none'; style-src 'unsafe-inline'; sandbox"
	if inline["application/pdf"] && f.Type == "application/pdf" {
		csp = "default-src 'none'; object-src 'self'"
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("X-Permitted-Cross-Domain-Policies", "none")
	}
	h.Set("Content-Security-Policy", csp)
	cc := o.CacheControl
	if cc == "" {
		cc = "private, no-cache"
	}
	h.Set("Cache-Control", cc)
	disp := "attachment"
	if inline[f.Type] && r.URL.Query().Get("download") == "" {
		disp = "inline"
	}
	// mime.FormatMediaType writes filename*=utf-8''… for a non-ASCII name.
	h.Set("Content-Disposition", mime.FormatMediaType(disp, map[string]string{"filename": f.Name}))
	h.Set("ETag", f.ETag)
	http.ServeContent(w, r, "", f.Modified, strings.NewReader(string(f.Data)))
}

// private says an address no fetch of a user-supplied URL may reach.
func private(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() ||
		a.IsMulticast() || a.IsUnspecified() || a.IsInterfaceLocalMulticast() ||
		// 100.64.0.0/10 (carrier-grade NAT) and the cloud metadata address are inside these ranges or listed here.
		netip.MustParsePrefix("100.64.0.0/10").Contains(a) || a == netip.MustParseAddr("169.254.169.254")
}

// FetchClient is the helper the brief's §10 asks for: the address check runs in
// the dialer, after DNS, on every connection (so a rebinding name and a redirect
// to an internal host fail alike), redirects are re-checked and capped, there are
// no cookies, and the body is capped by the caller with io.LimitReader.
// allow lets a test permit one address (the "public" server).
func FetchClient(allow func(netip.Addr) bool) *http.Client {
	d := &net.Dialer{
		Timeout: 5 * time.Second,
		Control: func(network, address string, _ syscall.RawConn) error {
			ap, err := netip.ParseAddrPort(address)
			if err != nil {
				return err
			}
			if allow != nil && allow(ap.Addr()) {
				return nil
			}
			if private(ap.Addr()) {
				return fmt.Errorf("fetch: %s is a private address", ap.Addr())
			}
			return nil
		},
	}
	return &http.Client{
		Timeout:   15 * time.Second,
		Transport: &http.Transport{DialContext: d.DialContext, Proxy: nil, DisableKeepAlives: true},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return fmt.Errorf("fetch: too many redirects")
			}
			if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
				return fmt.Errorf("fetch: redirect to %s", req.URL.Scheme)
			}
			return nil
		},
	}
}
