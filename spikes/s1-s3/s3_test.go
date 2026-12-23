package s3spike

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

const (
	bucket = "files-spike"
	region = "us-east-1"
	ak     = "spikekey"
	sk     = "spikesecret"
)

func endpoint(t testing.TB) string {
	e := os.Getenv("S3_ENDPOINT")
	if e == "" {
		t.Skip("set S3_ENDPOINT (an S3-compatible server, keys spikekey/spikesecret): see the ADR")
	}
	return e
}

// rec records every request: what a client really sends.
type rec struct {
	mu    sync.Mutex
	reqs  []string
	conns atomic.Int64
	hdrs  []http.Header
	next  http.RoundTripper
}

func newRec() (*rec, *http.Client) {
	r := &rec{}
	r.next = &http.Transport{MaxIdleConnsPerHost: 32}
	return r, &http.Client{Transport: r}
}

func (r *rec) RoundTrip(req *http.Request) (*http.Response, error) {
	tr := &httptrace.ClientTrace{GotConn: func(i httptrace.GotConnInfo) {
		if !i.Reused {
			r.conns.Add(1)
		}
	}}
	req = req.WithContext(httptrace.WithClientTrace(req.Context(), tr))
	label := req.Method
	if req.Header.Get("Range") != "" {
		label += "+range"
	}
	if req.URL.Query().Has("uploadId") || req.URL.Query().Has("uploads") {
		label += "+multipart"
	}
	r.mu.Lock()
	r.reqs = append(r.reqs, label)
	r.hdrs = append(r.hdrs, req.Header.Clone())
	r.mu.Unlock()
	return r.next.RoundTrip(req)
}

func (r *rec) reset() { r.mu.Lock(); r.reqs = nil; r.hdrs = nil; r.conns.Store(0); r.mu.Unlock() }
func (r *rec) summary() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	m := map[string]int{}
	for _, s := range r.reqs {
		m[s]++
	}
	var ks []string
	for k, v := range m {
		ks = append(ks, fmt.Sprintf("%s×%d", k, v))
	}
	sort.Strings(ks)
	return strings.Join(ks, " ") + fmt.Sprintf(" (new connections: %d)", r.conns.Load())
}

type mk struct {
	name string
	new  func(t testing.TB, hc *http.Client) Client
}

func makers(ep string) []mk {
	return []mk{
		{"small", func(t testing.TB, hc *http.Client) Client {
			return &Small{Endpoint: ep, Bucket: bucket, Region: region, AccessKey: ak, SecretKey: sk, HTTP: hc, PartSize: 5 << 20}
		}},
		{"aws-default", func(t testing.TB, hc *http.Client) Client {
			return NewAWS(ep, bucket, region, ak, sk, hc, false, 5<<20, 4)
		}},
		{"aws-when-required", func(t testing.TB, hc *http.Client) Client {
			return NewAWS(ep, bucket, region, ak, sk, hc, true, 5<<20, 4)
		}},
		{"aws-concurrency-1", func(t testing.TB, hc *http.Client) Client {
			return NewAWS(ep, bucket, region, ak, sk, hc, true, 5<<20, 1)
		}},
		{"gocloud", func(t testing.TB, hc *http.Client) Client {
			c, err := NewCloud(ep, bucket, region, ak, sk, hc, false, 0)
			if err != nil {
				t.Fatal(err)
			}
			return c
		}},
		{"gocloud-when-required-concurrency-1", func(t testing.TB, hc *http.Client) Client {
			c, err := NewCloud(ep, bucket, region, ak, sk, hc, true, 1)
			if err != nil {
				t.Fatal(err)
			}
			return c
		}},
	}
}

func ensureBucket(t testing.TB, ep string) {
	c := s3.New(s3.Options{Region: region, BaseEndpoint: aws.String(ep), UsePathStyle: true,
		Credentials: credentials.NewStaticCredentialsProvider(ak, sk, "")})
	_, err := c.CreateBucket(context.Background(), &s3.CreateBucketInput{Bucket: aws.String(bucket)})
	if err != nil && !strings.Contains(err.Error(), "BucketAlready") {
		t.Fatalf("create bucket: %v", err)
	}
}

func TestOps(t *testing.T) {
	ep := endpoint(t)
	ensureBucket(t, ep)
	ctx := context.Background()
	for _, m := range makers(ep) {
		t.Run(m.name, func(t *testing.T) {
			_, hc := newRec()
			c := m.new(t, hc)
			key := fmt.Sprintf("ops/%s/%032x", m.name, time.Now().UnixNano())
			body := make([]byte, 100_000)
			rand.Read(body)
			// A 300-rune name, two bytes to a rune: metadata must carry it (the index can be rebuilt from it).
			name := strings.Repeat("\u00e9\u00e8\u00ea", 100) + ".pdf" // 604 bytes: past the brief's 255-byte cap, to see each client's limit
			if os.Getenv("LONG_NAME") == "" {
				name = strings.ToValidUTF8(name[:250], "") + ".pdf" // the cap (D8): what the package would store
			}
			if err := c.Put(ctx, key, "application/pdf", name, bytes.NewReader(body), int64(len(body))); err != nil {
				t.Fatalf("put: %v", err)
			}
			got, err := c.GetRange(ctx, key, 10, 20)
			if err != nil || !bytes.Equal(got, body[10:30]) {
				t.Fatalf("range [10,30): %v %v", err, bytes.Equal(got, body[10:30]))
			}
			tail, err := c.GetRange(ctx, key, 99_990, -1)
			if err != nil || !bytes.Equal(tail, body[99_990:]) {
				t.Fatalf("open-ended range: %v", err)
			}
			n, ct, size, err := c.Meta(ctx, key)
			if err != nil {
				t.Fatalf("meta: %v", err)
			}
			if n != name || ct != "application/pdf" || size != 100_000 {
				t.Errorf("metadata did not survive: name ok=%v type=%q size=%d", n == name, ct, size)
			}
			keys, err := c.List(ctx, "ops/"+m.name+"/")
			if err != nil || len(keys) == 0 {
				t.Fatalf("list: %v %v", keys, err)
			}
			if err := c.Delete(ctx, key); err != nil {
				t.Fatalf("delete: %v", err)
			}
			if err := c.Delete(ctx, key); err != nil {
				t.Fatalf("a second delete (the sweeper relies on idempotence): %v", err)
			}
			if _, err := c.GetRange(ctx, key, 0, 1); err == nil {
				t.Fatal("a deleted key still reads")
			}
		})
	}
}

// A single Range is one GetObject: no HeadObject, and connections are reused.
func TestRangeIsOneRequest(t *testing.T) {
	ep := endpoint(t)
	ensureBucket(t, ep)
	ctx := context.Background()
	for _, m := range makers(ep) {
		t.Run(m.name, func(t *testing.T) {
			r, hc := newRec()
			c := m.new(t, hc)
			key := fmt.Sprintf("range/%s/%032x", m.name, time.Now().UnixNano())
			c.Put(ctx, key, "application/octet-stream", "r.bin", bytes.NewReader(make([]byte, 1<<20)), 1<<20)
			r.reset()
			for i := 0; i < 20; i++ {
				if _, err := c.GetRange(ctx, key, int64(i*1000), 500); err != nil {
					t.Fatal(err)
				}
			}
			t.Logf("20 ranged reads: %s", r.summary())
			c.Delete(ctx, key)
		})
	}
}

// Peak heap of eight concurrent 20 MiB uploads (brief finding 4: buffers).
func TestMultipartMemory(t *testing.T) {
	ep := endpoint(t)
	ensureBucket(t, ep)
	ctx := context.Background()
	for _, m := range makers(ep) {
		t.Run(m.name, func(t *testing.T) {
			r, hc := newRec()
			c := m.new(t, hc)
			runtime.GC()
			var base runtime.MemStats
			runtime.ReadMemStats(&base)
			var peak atomic.Uint64
			stop := make(chan struct{})
			go func() {
				for {
					select {
					case <-stop:
						return
					default:
					}
					var ms runtime.MemStats
					runtime.ReadMemStats(&ms)
					for {
						p := peak.Load()
						if ms.HeapAlloc <= p || peak.CompareAndSwap(p, ms.HeapAlloc) {
							break
						}
					}
					time.Sleep(2 * time.Millisecond)
				}
			}()
			const size = 20 << 20
			start := time.Now()
			var wg sync.WaitGroup
			keys := make([]string, 8)
			for i := range keys {
				keys[i] = fmt.Sprintf("big/%s/%d-%d", m.name, time.Now().UnixNano(), i)
				wg.Add(1)
				go func() {
					defer wg.Done()
					if err := c.Put(ctx, keys[i], "application/pdf", "big.pdf", io.LimitReader(zero{}, size), size); err != nil {
						t.Error(err)
					}
				}()
			}
			wg.Wait()
			close(stop)
			el := time.Since(start)
			t.Logf("8 × 20 MiB: peak heap %.0f MiB over a %.0f MiB baseline, %v; requests: %s",
				float64(peak.Load())/(1<<20), float64(base.HeapAlloc)/(1<<20), el.Round(time.Millisecond), r.summary())
			for _, k := range keys {
				if got, err := c.GetRange(ctx, k, size-5, -1); err != nil || len(got) != 5 {
					t.Errorf("the object isn't whole: %v %d", err, len(got))
				}
				c.Delete(ctx, k)
			}
		})
	}
}

type zero struct{}

func (zero) Read(p []byte) (int, error) { clear(p); return len(p), nil }

// What each client sends as request checksums: the headers a strict provider
// may refuse (aws-chunked, trailers, checksum headers).
func TestChecksumHeaders(t *testing.T) {
	ep := endpoint(t)
	ensureBucket(t, ep)
	ctx := context.Background()
	for _, m := range makers(ep) {
		t.Run(m.name, func(t *testing.T) {
			r, hc := newRec()
			c := m.new(t, hc)
			key := fmt.Sprintf("sum/%s/%d", m.name, time.Now().UnixNano())
			if err := c.Put(ctx, key, "text/plain", "a.txt", strings.NewReader("hello"), 5); err != nil {
				t.Fatal(err)
			}
			var seen []string
			r.mu.Lock()
			for _, h := range r.hdrs {
				for k, v := range h {
					lk := strings.ToLower(k)
					if strings.Contains(lk, "checksum") || strings.Contains(lk, "trailer") || lk == "content-encoding" || lk == "content-md5" || lk == "x-amz-decoded-content-length" || lk == "x-amz-sdk-checksum-algorithm" {
						seen = append(seen, k+"="+strings.Join(v, ","))
					}
				}
			}
			r.mu.Unlock()
			sort.Strings(seen)
			t.Logf("headers a strict provider may care about: %v", seen)
			c.Delete(ctx, key)
		})
	}
}
