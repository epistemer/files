package s3

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/epistemer/cfgx"
	"github.com/epistemer/files"
	"github.com/epistemer/files/filestest"
	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"
)

type cfg struct {
	endpoint, region, bucket string
	ak, sk                   cfgx.Secret
	pathStyle                bool
}

func (c cfg) FilesS3Endpoint() string       { return c.endpoint }
func (c cfg) FilesS3Region() string         { return c.region }
func (c cfg) FilesS3Bucket() string         { return c.bucket }
func (c cfg) FilesS3AccessKey() cfgx.Secret { return c.ak }
func (c cfg) FilesS3SecretKey() cfgx.Secret { return c.sk }
func (c cfg) FilesS3PathStyle() bool        { return c.pathStyle }

// counter counts the requests the SDK sends, by method.
type counter struct {
	mu   sync.Mutex
	seen []string
	rt   http.RoundTripper
}

func (c *counter) RoundTrip(r *http.Request) (*http.Response, error) {
	c.mu.Lock()
	c.seen = append(c.seen, r.Method+" "+r.URL.Query().Encode())
	c.mu.Unlock()
	return c.rt.RoundTrip(r)
}

func (c *counter) reset() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.seen
	c.seen = nil
	return s
}

var bucketN atomic.Int64

// fake starts an in-process S3 (gofakes3) with a fresh bucket, or, when
// FILES_S3_ENDPOINT is set, uses that service (CI runs versitygw) with a
// fresh bucket made through it.
func fake(t *testing.T) (*Store, cfg, *counter) {
	t.Helper()
	ctx := context.Background()
	c := cfg{region: "us-east-1", pathStyle: true,
		ak: cfgx.NewSecret("test"), sk: cfgx.NewSecret("testtesttest")}
	if e := os.Getenv("FILES_S3_ENDPOINT"); e != "" {
		c.endpoint = e
		c.ak = cfgx.NewSecret(os.Getenv("FILES_S3_ACCESS_KEY"))
		c.sk = cfgx.NewSecret(os.Getenv("FILES_S3_SECRET_KEY"))
	} else {
		srv := httptest.NewServer(gofakes3.New(s3mem.New()).Server())
		t.Cleanup(srv.Close)
		c.endpoint = srv.URL
	}
	c.bucket = "files-test-" + hex.EncodeToString(rnd(4)) + "-" + strconv.FormatInt(bucketN.Add(1), 10)
	cnt := &counter{rt: http.DefaultTransport}
	s, err := New(ctx, c, WithHTTPClient(&http.Client{Transport: cnt}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.c.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: &c.bucket}); err != nil {
		t.Fatal(err)
	}
	cnt.reset()
	return s, c, cnt
}

func rnd(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return b
}

func key() string { return hex.EncodeToString(rnd(16)) }

func TestConformance(t *testing.T) {
	filestest.TestStore(t, func(t *testing.T) files.Store { s, _, _ := fake(t); return s })
}

func TestNew(t *testing.T) {
	ctx := context.Background()
	good := cfg{region: "eu-west-1", bucket: "b", ak: cfgx.NewSecret("a"), sk: cfgx.NewSecret("s")}
	if _, err := New(ctx, good); err != nil {
		t.Fatalf("good config: %v", err)
	}
	for name, c := range map[string]cfg{
		"no bucket": {region: "eu-west-1"},
		"no region": {bucket: "b"},
		"one key":   {region: "eu-west-1", bucket: "b", ak: cfgx.NewSecret("a")},
	} {
		_, err := New(ctx, c)
		if err == nil {
			t.Errorf("%s: no error", name)
		} else if strings.Contains(err.Error(), "s3cr3t") {
			t.Errorf("%s: the error names a key", name)
		}
	}
	if _, err := New(ctx, good, WithMaxUploads(0)); err == nil {
		t.Error("WithMaxUploads(0): no error")
	}
}

// A bad credential fails at first use, with ErrBackend and no secret.
func TestBadCredential(t *testing.T) {
	ctx := context.Background()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `<?xml version="1.0"?><Error><Code>InvalidAccessKeyId</Code><Message>no</Message></Error>`)
	}))
	defer srv.Close()
	s, err := New(ctx, cfg{endpoint: srv.URL, region: "us-east-1", bucket: "b", pathStyle: true,
		ak: cfgx.NewSecret("AKIAEXAMPLE"), sk: cfgx.NewSecret("s3cr3t-value")})
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Stat(ctx, key())
	if !errors.Is(err, files.ErrBackend) {
		t.Fatalf("Stat: %v, want ErrBackend", err)
	}
	if strings.Contains(err.Error(), "s3cr3t-value") {
		t.Errorf("the error carries the secret: %v", err)
	}
}

// The name goes in metadata percent-encoded once and comes back whole: a
// 255-byte name with spaces, quotes, a percent sign and non-ASCII (ADR 0001).
func TestNameRoundTrip(t *testing.T) {
	s, _, _ := fake(t)
	ctx := context.Background()
	name := "r\u00e9sum\u00e9 \"\u00e9\u00e9n\" 100% ok + plus.pdf"
	name += strings.Repeat("x", 255-len(name))
	if len(name) != 255 {
		t.Fatalf("name is %d bytes", len(name))
	}
	k := key()
	if err := s.Put(ctx, k, strings.NewReader("pdf"), files.Meta{Name: name, ContentType: "application/pdf", Private: false}); err != nil {
		t.Fatal(err)
	}
	m, err := s.Stat(ctx, k)
	if err != nil {
		t.Fatal(err)
	}
	if m.Name != name || m.ContentType != "application/pdf" || m.Private || m.Size != 3 {
		t.Errorf("Stat = %+v", m)
	}
}

// An object with no private flag in its metadata reports private (A1).
func TestNoFlagIsPrivate(t *testing.T) {
	s, c, _ := fake(t)
	ctx := context.Background()
	k := key()
	if _, err := s.c.PutObject(ctx, &s3.PutObjectInput{Bucket: &c.bucket, Key: &k, Body: strings.NewReader("x")}); err != nil {
		t.Fatal(err)
	}
	m, err := s.Stat(ctx, k)
	if err != nil {
		t.Fatal(err)
	}
	if !m.Private || m.ContentType != "" {
		t.Errorf("Stat = %+v, want private and no type", m)
	}
}

// One OpenRange is one GET with exactly that range.
func TestOneGetPerRange(t *testing.T) {
	s, _, cnt := fake(t)
	ctx := context.Background()
	k := key()
	data := rnd(1 << 16)
	if err := s.Put(ctx, k, bytes.NewReader(data), files.Meta{}); err != nil {
		t.Fatal(err)
	}
	cnt.reset()
	rc, err := s.OpenRange(ctx, k, 100, 50)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(rc)
	_ = rc.Close()
	if err != nil || !bytes.Equal(got, data[100:150]) {
		t.Fatalf("range read: %v", err)
	}
	if seen := cnt.reset(); len(seen) != 1 || !strings.HasPrefix(seen[0], "GET") {
		t.Errorf("requests %q, want one GET", seen)
	}
}

// Above 5 MiB the upload is multipart and the file comes back whole.
func TestMultipart(t *testing.T) {
	s, _, cnt := fake(t)
	ctx := context.Background()
	k := key()
	data := rnd(11 << 20)
	if err := s.Put(ctx, k, io.MultiReader(bytes.NewReader(data)), files.Meta{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(cnt.reset(), "\n"), "uploads") {
		t.Error("no multipart upload was started")
	}
	rc, err := s.OpenRange(ctx, k, 0, -1)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(rc)
	_ = rc.Close()
	if !bytes.Equal(got, data) {
		t.Errorf("read %d bytes back, want %d", len(got), len(data))
	}
}

type failAfter struct {
	r   io.Reader
	n   int64
	err error
}

func (f *failAfter) Read(p []byte) (int, error) {
	if f.n <= 0 {
		return 0, f.err
	}
	if int64(len(p)) > f.n {
		p = p[:f.n]
	}
	n, err := f.r.Read(p)
	f.n -= int64(n)
	return n, err
}

// A reader that fails mid-stream leaves nothing behind: no object and no
// unfinished multipart upload, small or large.
func TestFailedPutLeavesNothing(t *testing.T) {
	ctx := context.Background()
	for _, size := range []int64{1000, 7 << 20} {
		s, c, _ := fake(t)
		k := key()
		boom := errors.New("boom")
		err := s.Put(ctx, k, &failAfter{r: bytes.NewReader(rnd(int(size) + 10)), n: size, err: boom}, files.Meta{})
		if err == nil {
			t.Fatalf("size %d: Put succeeded", size)
		}
		if _, err := s.Stat(ctx, k); !errors.Is(err, files.ErrNotFound) {
			t.Errorf("size %d: Stat after a failed Put: %v", size, err)
		}
		mu, err := s.c.ListMultipartUploads(ctx, &s3.ListMultipartUploadsInput{Bucket: &c.bucket})
		if err == nil && len(mu.Uploads) > 0 {
			t.Errorf("size %d: %d unfinished uploads left", size, len(mu.Uploads))
		}
	}
}

// A cancelled Put returns the context's error.
func TestCancelledPut(t *testing.T) {
	s, _, _ := fake(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Put(ctx, key(), strings.NewReader("x"), files.Meta{}); !errors.Is(err, context.Canceled) {
		t.Errorf("Put: %v", err)
	}
}

// List skips objects whose names aren't keys, so a shared bucket works, and
// still fills a page.
func TestListSkipsForeign(t *testing.T) {
	s, c, _ := fake(t)
	ctx := context.Background()
	var want []string
	for i := 0; i < 5; i++ {
		k := key()
		want = append(want, k)
		if err := s.Put(ctx, k, strings.NewReader("x"), files.Meta{}); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"0-notes.txt", "1/dir/x", "zz-last", "ABCDEF0123456789abcdef0123456789"} {
		if _, err := s.c.PutObject(ctx, &s3.PutObjectInput{Bucket: &c.bucket, Key: aws.String(name), Body: strings.NewReader("x")}); err != nil {
			t.Fatal(err)
		}
	}
	var got []string
	after := ""
	for {
		page, err := s.List(ctx, after, 2)
		if err != nil {
			t.Fatal(err)
		}
		if len(page) == 0 {
			break
		}
		if len(page) != 2 && len(got)+len(page) != len(want) {
			t.Errorf("short page %q before the end", page)
		}
		got = append(got, page...)
		after = page[len(page)-1]
	}
	if len(got) != len(want) {
		t.Errorf("listed %d keys, want %d: %q", len(got), len(want), got)
	}
}

// A file of exactly one part is one PutObject; one byte more is a multipart
// upload whose last part is that byte.
func TestPartBoundary(t *testing.T) {
	ctx := context.Background()
	for _, size := range []int{partSize, partSize + 1, 2*partSize + 1} {
		s, _, cnt := fake(t)
		k := key()
		data := rnd(size)
		if err := s.Put(ctx, k, bytes.NewReader(data), files.Meta{}); err != nil {
			t.Fatalf("size %d: %v", size, err)
		}
		seen := cnt.reset()
		multipart := strings.Contains(strings.Join(seen, "\n"), "uploads")
		if multipart != (size > partSize) {
			t.Errorf("size %d: requests %q", size, seen)
		}
		rc, err := s.OpenRange(ctx, k, 0, -1)
		if err != nil {
			t.Fatal(err)
		}
		got, _ := io.ReadAll(rc)
		_ = rc.Close()
		if !bytes.Equal(got, data) {
			t.Errorf("size %d: read %d bytes back", size, len(got))
		}
	}
}

// lastErr returns its last bytes together with err, as io.Reader allows,
// and io.EOF after that, so a caller that drops the error sees a clean end.
type lastErr struct {
	b    []byte
	err  error
	sent bool
}

func (l *lastErr) Read(p []byte) (int, error) {
	if l.sent {
		return 0, io.EOF
	}
	n := copy(p, l.b)
	l.b = l.b[n:]
	if len(l.b) == 0 {
		l.sent = true
		return n, l.err
	}
	return n, nil
}

// An error that arrives with the bytes that fill a part still fails the Put.
func TestErrorAtPartBoundary(t *testing.T) {
	ctx := context.Background()
	for _, size := range []int{partSize, partSize + 1, 2 * partSize} {
		s, _, _ := fake(t)
		k := key()
		if err := s.Put(ctx, k, &lastErr{b: rnd(size), err: errors.New("boom")}, files.Meta{}); err == nil {
			t.Errorf("size %d: Put succeeded", size)
		}
		if _, err := s.Stat(ctx, k); !errors.Is(err, files.ErrNotFound) {
			t.Errorf("size %d: Stat after a failed Put: %v", size, err)
		}
	}
}

// lostAnswer passes a request on, then loses the answer of the call that
// commits an object, as a dropped connection or a context that ends after
// the store committed would.
type lostAnswer struct{ rt http.RoundTripper }

func (l lostAnswer) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := l.rt.RoundTrip(r)
	q := r.URL.Query()
	commit := (r.Method == http.MethodPut && !q.Has("partNumber")) || (r.Method == http.MethodPost && q.Has("uploadId"))
	if err == nil && commit {
		_ = resp.Body.Close()
		return nil, errors.New("connection reset")
	}
	return resp, err
}

// A Put whose commit answer is lost leaves nothing behind.
func TestLostCommit(t *testing.T) {
	ctx := context.Background()
	for _, size := range []int{1000, partSize + 1} {
		s, _, cnt := fake(t)
		cnt.rt = lostAnswer{http.DefaultTransport}
		k := key()
		err := s.Put(ctx, k, bytes.NewReader(rnd(size)), files.Meta{})
		cnt.rt = http.DefaultTransport
		if err == nil {
			t.Fatalf("size %d: Put succeeded", size)
		}
		if _, err := s.Stat(ctx, k); !errors.Is(err, files.ErrNotFound) {
			t.Errorf("size %d: Stat after a lost commit: %v", size, err)
		}
	}
}

// A nil logger falls back to the default, so a failed clean-up logs
// rather than panics.
func TestNilLogger(t *testing.T) {
	ctx := context.Background()
	_, c, _ := fake(t)
	s, err := New(ctx, c, WithLogger(nil), WithHTTPClient(&http.Client{Transport: lostAnswer{http.DefaultTransport}}))
	if err != nil {
		t.Fatal(err)
	}
	s.c = failDeletes(s, c)
	if err := s.Put(ctx, key(), bytes.NewReader(rnd(partSize+1)), files.Meta{}); err == nil {
		t.Fatal("Put succeeded")
	}
}

// failDeletes gives a client whose deletes and aborts fail, so Put has to
// log.
func failDeletes(s *Store, c cfg) *s3.Client {
	return s3.New(s3.Options{
		Region:       c.region,
		BaseEndpoint: aws.String(c.endpoint),
		UsePathStyle: true,
		Credentials:  s.c.Options().Credentials,
		HTTPClient:   &http.Client{Transport: noDelete{lostAnswer{http.DefaultTransport}}},
	})
}

type noDelete struct{ rt http.RoundTripper }

func (n noDelete) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method == http.MethodDelete {
		return nil, errors.New("connection reset")
	}
	return n.rt.RoundTrip(r)
}

// After a failed CompleteMultipartUpload, Put aborts the upload before it
// deletes the key: deleting first leaves the object if the complete was
// still going on.
func TestAbortBeforeUndo(t *testing.T) {
	ctx := context.Background()
	s, _, cnt := fake(t)
	cnt.rt = lostAnswer{http.DefaultTransport}
	if err := s.Put(ctx, key(), bytes.NewReader(rnd(partSize+1)), files.Meta{}); err == nil {
		t.Fatal("Put succeeded")
	}
	seen := cnt.reset()
	var after []string
	for i, r := range seen {
		if strings.HasPrefix(r, "POST ") && strings.Contains(r, "uploadId=") {
			after = seen[i+1:]
		}
	}
	if len(after) < 2 {
		t.Fatalf("requests after the complete: %q", after)
	}
	if !strings.HasPrefix(after[0], "DELETE ") || !strings.Contains(after[0], "uploadId=") {
		t.Errorf("first request after the complete is %q, want the abort", after[0])
	}
}

// A length that runs past the largest offset reads to the end instead of
// sending a broken range.
func TestOpenRangeHugeLength(t *testing.T) {
	ctx := context.Background()
	s, _, _ := fake(t)
	k := key()
	if err := s.Put(ctx, k, strings.NewReader("hello"), files.Meta{}); err != nil {
		t.Fatal(err)
	}
	rc, err := s.OpenRange(ctx, k, 2, math.MaxInt64)
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	b, err := io.ReadAll(rc)
	if err != nil || string(b) != "llo" {
		t.Errorf("read %q, %v", b, err)
	}
}

// A cancelled OpenRange returns the context's error, not a store failure.
func TestCancelledOpenRange(t *testing.T) {
	s, _, _ := fake(t)
	k := key()
	if err := s.Put(context.Background(), k, strings.NewReader("hello"), files.Meta{}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, r := range [][2]int64{{0, -1}, {1, 2}, {0, 0}} {
		_, err := s.OpenRange(ctx, k, r[0], r[1])
		if !errors.Is(err, context.Canceled) || errors.Is(err, files.ErrBackend) {
			t.Errorf("OpenRange(%d, %d): %v", r[0], r[1], err)
		}
	}
}

// List stops at the first name past the largest key, so a shared bucket's
// later objects aren't paged through to fill a page.
func TestListStopsPastKeys(t *testing.T) {
	old := listPage
	listPage = 2
	t.Cleanup(func() { listPage = old })
	s, c, cnt := fake(t)
	ctx := context.Background()
	k := key()
	if err := s.Put(ctx, k, strings.NewReader("x"), files.Meta{}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		name := "zz-" + strconv.Itoa(100+i)
		if _, err := s.c.PutObject(ctx, &s3.PutObjectInput{Bucket: &c.bucket, Key: aws.String(name), Body: strings.NewReader("x")}); err != nil {
			t.Fatal(err)
		}
	}
	cnt.reset()
	got, err := s.List(ctx, "", 10)
	if err != nil || len(got) != 1 || got[0] != k {
		t.Fatalf("List: %q, %v", got, err)
	}
	if n := len(cnt.reset()); n > 2 {
		t.Errorf("List sent %d requests, want at most 2", n)
	}
}
