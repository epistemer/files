package files_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"time"

	"github.com/epistemer/cfgx"
	"github.com/epistemer/files"
	"github.com/epistemer/files/filestest"
	"github.com/epistemer/files/local"
	bolt "go.etcd.io/bbolt"
)

var ctx = context.Background()

// png is the smallest valid PNG header mimetype recognises.
var png = append([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\x0dIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00"), bytes.Repeat([]byte{0}, 64)...)

const svg = `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`

func put(t *testing.T, f *files.Files, name string, data []byte, opts ...files.PutOption) files.File {
	t.Helper()
	file, err := f.Put(ctx, name, bytes.NewReader(data), opts...)
	if err != nil {
		t.Fatalf("Put(%q): %v", name, err)
	}
	return file
}

func state(t *testing.T, f *files.Files, key string) files.State {
	t.Helper()
	var s files.State
	_ = f.Each(ctx, func(e files.Entry) error {
		if e.Key == key {
			s = e.State
		}
		return nil
	})
	return s
}

func TestPutOpenClaim(t *testing.T) {
	f := filestest.New(t)
	file := put(t, f, "../a photo.png", png)
	if !files.ValidKey(file.Key) || file.Name != "a photo.png" || file.ContentType != "image/png" ||
		file.Size != int64(len(png)) || len(file.SHA256) != 64 || file.Private {
		t.Fatalf("file %+v", file)
	}
	if state(t, f, file.Key) != files.Pending {
		t.Fatal("not pending after Put")
	}
	rc, got, err := f.Open(ctx, file.Key)
	if err != nil || got != file {
		t.Fatalf("Open: %+v, %v", got, err)
	}
	if _, err := rc.Seek(8, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(rc)
	_ = rc.Close()
	if !bytes.Equal(b, png[8:]) {
		t.Fatalf("seeked read %d bytes", len(b))
	}
	for range 2 { // twice is fine
		if err := f.Claim(ctx, []string{file.Key}); err != nil {
			t.Fatal(err)
		}
	}
	if state(t, f, file.Key) != files.Kept {
		t.Fatal("not kept after Claim")
	}
	if err := f.Claim(ctx, []string{"0123456789abcdef0123456789abcdef"}); !errors.Is(err, files.ErrNotFound) {
		t.Fatalf("Claim of a missing key: %v", err)
	}
	if err := f.Claim(ctx, []string{"../x"}); !errors.Is(err, files.ErrBadKey) {
		t.Fatalf("Claim of a bad key: %v", err)
	}
	filestest.AssertNoOrphans(t, f)
}

func TestScope(t *testing.T) {
	f := filestest.New(t)
	file := put(t, f, "a.png", png, files.WithScope(merchant.Of("4")))
	if _, err := f.Stat(ctx, file.Key, files.RequireScope(merchant.Of("5"))); !errors.Is(err, files.ErrScope) {
		t.Fatalf("Stat in another scope: %v", err)
	}
	if err := f.Claim(ctx, []string{file.Key}, files.RequireScope(merchant.Of("5"))); !errors.Is(err, files.ErrScope) {
		t.Fatalf("Claim in another scope: %v", err)
	}
	if err := f.Claim(ctx, []string{file.Key}, files.RequireScope(merchant.Of("4"))); err != nil {
		t.Fatal(err)
	}
}

func TestRefusals(t *testing.T) {
	cfg := filestest.DefaultConfig()
	cfg.MaxSize = 100
	f := filestest.NewWith(t, cfg)
	if _, err := f.Put(ctx, "big.bin", bytes.NewReader(make([]byte, 5000))); !errors.Is(err, files.ErrTooLarge) {
		t.Fatalf("over max_size in the prefix: %v", err)
	}
	if _, err := f.Put(ctx, "big.png", bytes.NewReader(png), files.MaxSize(50)); !errors.Is(err, files.ErrTooLarge) {
		t.Fatalf("over MaxSize: %v", err)
	}
	if _, err := f.Put(ctx, "x.svg", strings.NewReader(svg), files.Accept("image/*")); !errors.Is(err, files.ErrTypeNotAllowed) {
		t.Fatalf("SVG through image/*: %v", err)
	}
	if _, err := f.Put(ctx, "x.png.pdf", bytes.NewReader(png), files.Accept("application/pdf")); !errors.Is(err, files.ErrTypeNotAllowed) {
		t.Fatalf("the name decided the type: %v", err)
	}
	put(t, f, "x.png", png, files.Accept("image/*"))
	put(t, f, "x.svg", []byte(svg), files.Accept("image/svg+xml"))
	if n := len(filestest.StoreOf(t, f).Keys()); n != 2 {
		t.Fatalf("refused puts left blobs: %d stored", n)
	}
	var recs int
	_ = f.Each(ctx, func(files.Entry) error { recs++; return nil })
	if recs != 2 {
		t.Fatalf("refused puts left records: %d", recs)
	}

	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := f.Put(cctx, "a.png", bytes.NewReader(png)); err == nil {
		t.Fatal("Put with a done context")
	}
}

func TestStreamOverLimit(t *testing.T) {
	cfg := filestest.DefaultConfig()
	cfg.MaxSize = 5000
	f := filestest.NewWith(t, cfg)
	data := append(append([]byte{}, png...), make([]byte, 10000)...)
	if _, err := f.Put(ctx, "big.png", bytes.NewReader(data)); !errors.Is(err, files.ErrTooLarge) {
		t.Fatalf("over max_size in the stream: %v", err)
	}
	filestest.AssertNoOrphans(t, f)
	if n := len(filestest.StoreOf(t, f).Keys()); n != 0 {
		t.Fatalf("%d blobs kept", n)
	}
}

func TestPendingCaps(t *testing.T) {
	cfg := filestest.DefaultConfig()
	cfg.MaxPendingFiles = 2
	f := filestest.NewWith(t, cfg)
	a := put(t, f, "a.png", png)
	put(t, f, "b.png", png)
	if _, err := f.Put(ctx, "c.png", bytes.NewReader(png)); !errors.Is(err, files.ErrTooManyPending) {
		t.Fatalf("third pending: %v", err)
	}
	if err := f.Claim(ctx, []string{a.Key}); err != nil {
		t.Fatal(err)
	}
	put(t, f, "c.png", png)

	cfg2 := filestest.DefaultConfig()
	cfg2.MaxSize = int64(len(png))
	cfg2.MaxPendingBytes = int64(len(png))
	g := filestest.NewWith(t, cfg2)
	put(t, g, "a.png", png)
	if _, err := g.Put(ctx, "b.png", bytes.NewReader(png)); !errors.Is(err, files.ErrTooManyPending) {
		t.Fatalf("over max_pending_bytes: %v", err)
	}

	// An upload in progress counts for all it may still grow to.
	cfg3 := filestest.DefaultConfig()
	cfg3.MaxSize = 4000
	cfg3.MaxPendingBytes = 7500
	h := filestest.NewWith(t, cfg3)
	pr, pw := io.Pipe()
	done := make(chan error, 1)
	go func() { _, err := h.Put(ctx, "slow.png", pr); done <- err }()
	if _, err := pw.Write(append(append([]byte{}, png...), make([]byte, 3100)...)); err != nil { // past the sniffed prefix: the record is written
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if _, err := h.Put(ctx, "b.png", bytes.NewReader(png)); !errors.Is(err, files.ErrTooManyPending) {
		t.Fatalf("beside an upload in progress: %v", err)
	}
	_ = pw.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	put(t, h, "b.png", png) // filled in at its real size, it leaves room
}

func TestPrivate(t *testing.T) {
	cfg := filestest.DefaultConfig()
	cfg.LinkSecret = cfgx.Secret{}
	f := filestest.NewWith(t, cfg)
	if _, err := f.Put(ctx, "id.png", bytes.NewReader(png), files.Private()); !errors.Is(err, files.ErrLinkSecret) {
		t.Fatalf("private with no secret: %v", err)
	}
	cfg.LinkSecret = cfgx.NewSecret("short")
	if _, err := f.Put(ctx, "id.png", bytes.NewReader(png), files.Private()); !errors.Is(err, files.ErrLinkSecret) {
		t.Fatalf("private with a short secret: %v", err)
	}
	put(t, f, "icon.png", png) // a public file needs no secret

	g := filestest.New(t, files.WithPrivateDefault())
	if !put(t, g, "id.png", png).Private {
		t.Fatal("WithPrivateDefault left a file public")
	}
	if put(t, g, "icon.png", png, files.Public()).Private {
		t.Fatal("Public() didn't win")
	}
}

func TestNoInUse(t *testing.T) {
	db, err := bolt.Open(filepath.Join(t.TempDir(), "i.db"), 0o600, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := files.New(filestest.NewMemory(), db, filestest.DefaultConfig(), nil); !errors.Is(err, files.ErrNoInUse) {
		t.Fatalf("New with no InUse: %v", err)
	}
	if _, err := files.New(filestest.NewMemory(), db, filestest.DefaultConfig(), nil, files.WithoutInUse()); err != nil {
		t.Fatal(err)
	}
}

// A save whose record failed to commit: the file is swept.
func TestForcedCommitFailure(t *testing.T) {
	f := filestest.New(t)
	file := put(t, f, "a.png", png)
	// The app's record never committed: nothing holds the key, and Claim never ran.
	filestest.AssertSettled(t, f, filestest.Held())
	if _, err := f.Stat(ctx, file.Key); !errors.Is(err, files.ErrNotFound) {
		t.Fatalf("swept file: %v", err)
	}
	filestest.AssertNoOrphans(t, f)
	if n := len(filestest.StoreOf(t, f).Keys()); n != 0 {
		t.Fatalf("%d blobs left", n)
	}
}

// A forgotten Claim loses nothing: the sweeper asks InUse and claims it.
func TestForgottenClaim(t *testing.T) {
	var events []files.Event
	var mu sync.Mutex
	f := filestest.New(t, files.WithRecorder(func(e files.Event) { mu.Lock(); events = append(events, e); mu.Unlock() }))
	file := put(t, f, "a.png", png)
	filestest.AssertSettled(t, f, filestest.Held(file.Key))
	if state(t, f, file.Key) != files.Kept {
		t.Fatal("held file not kept")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(events) != 2 || events[0].Cause != "put" || events[1].Cause != "rescue" || events[1].State != files.Kept {
		t.Fatalf("events %+v", events)
	}
}

// A record that commits between the sweeper's two questions keeps its file.
func TestRescueBetweenQuestions(t *testing.T) {
	f := filestest.New(t)
	clock := filestest.ClockOf(t, f)
	file := put(t, f, "a.png", png)
	clock.Advance(16 * time.Minute)
	filestest.Sweep(t, f, filestest.Held())
	if state(t, f, file.Key) != files.Releasing {
		t.Fatal("not releasing after the first question")
	}
	if err := f.Claim(ctx, []string{file.Key}); !errors.Is(err, files.ErrReleased) {
		t.Fatalf("Claim of a releasing file: %v", err)
	}
	clock.Advance(2 * time.Minute)
	filestest.Sweep(t, f, filestest.Held(file.Key))
	if state(t, f, file.Key) != files.Kept {
		t.Fatal("not rescued")
	}
	filestest.AssertStored(t, f, file.Key)
}

func TestRelease(t *testing.T) {
	f := filestest.New(t)
	a, b := put(t, f, "a.png", png), put(t, f, "b.png", png)
	if err := f.Claim(ctx, []string{a.Key, b.Key}); err != nil {
		t.Fatal(err)
	}
	filestest.SetInUse(t, f, filestest.Held(b.Key)) // another record holds b
	if err := f.Release(ctx, []string{a.Key, b.Key}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Stat(ctx, a.Key); !errors.Is(err, files.ErrNotFound) {
		t.Fatalf("released file: %v", err)
	}
	if state(t, f, b.Key) != files.Kept {
		t.Fatal("Release deleted a held file")
	}
	filestest.AssertNoOrphans(t, f)
}

func TestRebuildAndReconcile(t *testing.T) {
	f := filestest.New(t)
	store := filestest.StoreOf(t, f)
	pub := put(t, f, "icon.png", png)
	priv := put(t, f, "id.png", png, files.Private())
	gone := put(t, f, "gone.png", png)
	if err := f.Claim(ctx, []string{pub.Key, priv.Key, gone.Key}); err != nil {
		t.Fatal(err)
	}

	// The index file is lost.
	db, err := bolt.Open(filepath.Join(t.TempDir(), "new.db"), 0o600, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	g, err := files.New(store, db, filestest.DefaultConfig(), filestest.Held(pub.Key, priv.Key))
	if err != nil {
		t.Fatal(err)
	}
	if err := g.Rebuild(ctx); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		key     string
		private bool
	}{{pub.Key, false}, {priv.Key, true}} {
		got, err := g.Stat(ctx, c.key)
		if err != nil || got.Private != c.private || got.SHA256 != pub.SHA256 || got.ContentType != "image/png" {
			t.Fatalf("rebuilt %+v, %v", got, err)
		}
	}
	// gone.png isn't held: it comes back pending, for the sweeper.
	if st, _ := g.Stat(ctx, gone.Key); st.Key != gone.Key {
		t.Fatal("gone.png not rebuilt")
	}
	var pending bool
	_ = g.Each(ctx, func(e files.Entry) error {
		if e.Key == gone.Key {
			pending = e.State == files.Pending
		}
		return nil
	})
	if !pending {
		t.Fatal("an unheld file came back kept")
	}
}

// Blobs with no record: the held one comes back kept, the rest go.
func TestReconcile(t *testing.T) {
	f := filestest.New(t)
	store := filestest.StoreOf(t, f)
	held, orphan := put(t, f, "a.png", png), put(t, f, "b.png", png)
	db, err := bolt.Open(filepath.Join(t.TempDir(), "new.db"), 0o600, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	g, err := files.New(store, db, filestest.DefaultConfig(), filestest.Held(held.Key))
	if err != nil {
		t.Fatal(err)
	}
	if err := g.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if got, err := g.Stat(ctx, held.Key); err != nil || got.SHA256 != held.SHA256 {
		t.Fatalf("held orphan: %+v, %v", got, err)
	}
	if _, err := store.Stat(ctx, orphan.Key); !errors.Is(err, files.ErrNotFound) {
		t.Fatalf("unheld orphan kept: %v", err)
	}
}

// A local blob keeps no flag: Rebuild brings it back private (A1).
func TestRebuildLocalFailsClosed(t *testing.T) {
	dir := t.TempDir()
	ls, err := local.New(localDir(dir))
	if err != nil {
		t.Fatal(err)
	}
	defer ls.Close()
	db, _ := bolt.Open(filepath.Join(dir, "a.db"), 0o600, nil)
	f, err := files.New(ls, db, filestest.DefaultConfig(), filestest.Held())
	if err != nil {
		t.Fatal(err)
	}
	file, err := f.Put(ctx, "icon.png", bytes.NewReader(png), files.Public())
	if err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	db2, _ := bolt.Open(filepath.Join(dir, "b.db"), 0o600, nil)
	defer db2.Close()
	g, err := files.New(ls, db2, filestest.DefaultConfig(), filestest.Held(file.Key))
	if err != nil {
		t.Fatal(err)
	}
	if err := g.Rebuild(ctx); err != nil {
		t.Fatal(err)
	}
	got, err := g.Stat(ctx, file.Key)
	if err != nil || !got.Private || got.SHA256 != file.SHA256 || got.Name != "file.png" {
		t.Fatalf("rebuilt local file %+v, %v", got, err)
	}
}

type localDir string

func (d localDir) FilesLocalDir() string { return string(d) }

func TestRunOnce(t *testing.T) {
	f := filestest.New(t)
	c, cancel := context.WithCancel(ctx)
	done := make(chan error)
	go func() { done <- f.Run(c) }()
	time.Sleep(50 * time.Millisecond)
	if err := f.Run(c); !errors.Is(err, files.ErrAlreadyRunning) {
		t.Fatalf("second Run: %v", err)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// Claims racing the sweeper never leave a kept record without its blob.
func TestClaimVersusSweep(t *testing.T) {
	cfg := filestest.DefaultConfig()
	cfg.MaxSize = 1 << 20
	f := filestest.NewWith(t, cfg)
	clock := filestest.ClockOf(t, f)
	var mu sync.Mutex
	held := map[string]bool{}
	filestest.SetInUse(t, f, func(_ context.Context, keys []string) (map[string]bool, error) {
		mu.Lock()
		defer mu.Unlock()
		out := map[string]bool{}
		for _, k := range keys {
			out[k] = held[k]
		}
		return out, nil
	})
	var wg sync.WaitGroup
	for i := range 300 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			file, err := f.Put(ctx, "a.png", bytes.NewReader(png))
			if err != nil {
				t.Error(err)
				return
			}
			if i%2 == 0 { // the record commits
				mu.Lock()
				held[file.Key] = true
				mu.Unlock()
				_ = f.Claim(ctx, []string{file.Key}) // may meet ErrReleased; the sweeper rescues it
			}
		}()
		if i%30 == 0 {
			clock.Advance(10 * time.Minute)
			_ = f.Sweep(ctx)
		}
	}
	wg.Wait()
	mu.Lock()
	snapshot := map[string]bool{}
	for k, v := range held {
		snapshot[k] = v
	}
	mu.Unlock()
	filestest.AssertSettled(t, f, func(_ context.Context, keys []string) (map[string]bool, error) {
		out := map[string]bool{}
		for _, k := range keys {
			out[k] = snapshot[k]
		}
		return out, nil
	})
	filestest.AssertNoOrphans(t, f)
	for k := range snapshot {
		filestest.AssertStored(t, f, k)
	}
}

// A record that doesn't decode is set aside, not fatal.
func TestBadRecordSetAside(t *testing.T) {
	db, err := bolt.Open(filepath.Join(t.TempDir(), "i.db"), 0o600, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	f, err := files.New(filestest.NewMemory(), db, filestest.DefaultConfig(), filestest.Held())
	if err != nil {
		t.Fatal(err)
	}
	good := put(t, f, "a.png", png)
	const bad = "0123456789abcdef0123456789abcdef"
	if err := db.Update(func(tx *bolt.Tx) error {
		return tx.Bucket([]byte("files")).Put([]byte(bad), []byte{0xff, 0xff})
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Stat(ctx, good.Key); err != nil {
		t.Fatal(err)
	}
	_ = db.View(func(tx *bolt.Tx) error {
		if tx.Bucket([]byte("files")).Get([]byte(bad)) != nil || tx.Bucket([]byte("bad")).Get([]byte(bad)) == nil {
			t.Fatal("bad record not set aside")
		}
		return nil
	})
}

func TestCompact(t *testing.T) {
	db, err := bolt.Open(filepath.Join(t.TempDir(), "i.db"), 0o600, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := filestest.NewMemory()
	f, err := files.New(store, db, filestest.DefaultConfig(), filestest.Held())
	if err != nil {
		t.Fatal(err)
	}
	a := put(t, f, "a.png", png, files.Private())
	dst, err := bolt.Open(filepath.Join(t.TempDir(), "c.db"), 0o600, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()
	if err := f.Compact(ctx, nil); err == nil {
		t.Fatal("Compact with no destination")
	}
	if err := f.Compact(ctx, dst); err != nil {
		t.Fatal(err)
	}
	g, err := files.New(store, dst, filestest.DefaultConfig(), filestest.Held())
	if err != nil {
		t.Fatal(err)
	}
	if got, err := g.Stat(ctx, a.Key); err != nil || got != a {
		t.Fatalf("after Compact: %+v, %v", got, err)
	}
}

// Release only queues: a record that holds the key before the sweeper's
// second question keeps the file (guarantee 3).
func TestReleaseQueues(t *testing.T) {
	f := filestest.New(t)
	clock := filestest.ClockOf(t, f)
	a := put(t, f, "a.png", png)
	if err := f.Claim(ctx, []string{a.Key}); err != nil {
		t.Fatal(err)
	}
	if err := f.Release(ctx, []string{a.Key}); err != nil {
		t.Fatal(err)
	}
	if _, err := filestest.StoreOf(t, f).Stat(ctx, a.Key); err != nil { // not deleted at once
		t.Fatal(err)
	}
	if err := f.Claim(ctx, []string{a.Key}); !errors.Is(err, files.ErrReleased) {
		t.Fatalf("Claim of a released file: %v", err)
	}
	clock.Advance(2 * time.Minute)
	filestest.Sweep(t, f, filestest.Held(a.Key)) // another record took it meanwhile
	if state(t, f, a.Key) != files.Kept {
		t.Fatal("not rescued")
	}
	filestest.SetInUse(t, f, filestest.Held()) // that record goes too
	if err := f.Release(ctx, []string{a.Key}); err != nil {
		t.Fatal(err)
	}
	clock.Advance(2 * time.Minute)
	filestest.Sweep(t, f, filestest.Held())
	if _, err := f.Stat(ctx, a.Key); !errors.Is(err, files.ErrNotFound) {
		t.Fatalf("released and unheld: %v", err)
	}
	filestest.AssertNoOrphans(t, f)
}

// slowDelete blocks Delete until it is let go.
type slowDelete struct {
	*filestest.Memory
	started, release chan struct{}
}

func (s *slowDelete) Delete(ctx context.Context, key string) error {
	close(s.started)
	<-s.release
	return s.Memory.Delete(ctx, key)
}

// A rescue that comes while the blob is being deleted waits, and never keeps
// a record whose blob is gone.
func TestRescueDuringDelete(t *testing.T) {
	db, err := bolt.Open(filepath.Join(t.TempDir(), "i.db"), 0o600, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := &slowDelete{Memory: filestest.NewMemory(), started: make(chan struct{}), release: make(chan struct{})}
	clock := filestest.NewClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	var mu sync.Mutex
	held := false
	inUse := func(_ context.Context, keys []string) (map[string]bool, error) {
		mu.Lock()
		defer mu.Unlock()
		m := map[string]bool{}
		for _, k := range keys {
			m[k] = held
		}
		return m, nil
	}
	f, err := files.New(store, db, filestest.DefaultConfig(), inUse, files.WithClock(clock))
	if err != nil {
		t.Fatal(err)
	}
	a := put(t, f, "a.png", png)
	if err := f.Claim(ctx, []string{a.Key}); err != nil {
		t.Fatal(err)
	}
	if err := f.Release(ctx, []string{a.Key}); err != nil {
		t.Fatal(err)
	}
	clock.Advance(2 * time.Minute)
	swept := make(chan error)
	go func() { swept <- f.Sweep(ctx) }()
	<-store.started // the blob is being deleted
	mu.Lock()
	held = true
	mu.Unlock()
	released := make(chan error)
	go func() { released <- f.Release(ctx, []string{a.Key}) }() // would take it back to Kept
	select {
	case <-released:
		t.Fatal("the rescue didn't wait for the delete")
	case <-time.After(50 * time.Millisecond):
	}
	close(store.release)
	if err := <-swept; err != nil {
		t.Fatal(err)
	}
	if err := <-released; err != nil {
		t.Fatal(err)
	}
	if _, err := f.Stat(ctx, a.Key); !errors.Is(err, files.ErrNotFound) {
		t.Fatalf("a record outlived its blob: %v", err)
	}
}

// An upload that outlasts pending_ttl is swept, and leaves nothing.
func TestUploadOutlastsPendingTTL(t *testing.T) {
	f := filestest.New(t)
	clock := filestest.ClockOf(t, f)
	pr, pw := io.Pipe()
	done := make(chan error, 1)
	go func() { _, err := f.Put(ctx, "slow.png", pr); done <- err }()
	if _, err := pw.Write(append(append([]byte{}, png...), make([]byte, 3100)...)); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	clock.Advance(16 * time.Minute)
	filestest.Sweep(t, f, filestest.Held())
	clock.Advance(2 * time.Minute)
	filestest.Sweep(t, f, filestest.Held())
	_ = pw.Close()
	if err := <-done; err == nil {
		t.Fatal("Put succeeded for a swept upload")
	}
	filestest.AssertNoOrphans(t, f)
	if n := len(filestest.StoreOf(t, f).Keys()); n != 0 {
		t.Fatalf("%d blobs left", n)
	}

	// One that finishes in time starts its pending_ttl when Put returns.
	g := filestest.New(t)
	gclock := filestest.ClockOf(t, g)
	pr2, pw2 := io.Pipe()
	done2 := make(chan error, 1)
	var file files.File
	go func() { var err error; file, err = g.Put(ctx, "slow.png", pr2); done2 <- err }()
	if _, err := pw2.Write(append(append([]byte{}, png...), make([]byte, 3100)...)); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	gclock.Advance(14 * time.Minute)
	_ = pw2.Close()
	if err := <-done2; err != nil {
		t.Fatal(err)
	}
	gclock.Advance(2 * time.Minute) // 16 minutes after the start, 2 after Put returned
	filestest.Sweep(t, g, filestest.Held())
	if state(t, g, file.Key) != files.Pending {
		t.Fatal("swept before pending_ttl from Put's return")
	}
}

// Uploads at the same moment share one write to the index, and each counts the
// others in it.
func TestPendingCapsOfUploadsAtOnce(t *testing.T) {
	cfg := filestest.DefaultConfig()
	cfg.MaxPendingFiles = 5
	f := filestest.NewWith(t, cfg)
	if kept := putAtOnce(f, 40); kept != 5 {
		t.Errorf("%d of 40 uploads at once were kept, want max_pending_files, 5", kept)
	}
}

// putAtOnce puts n files at the same moment and gives how many were kept.
func putAtOnce(f *files.Files, n int, opts ...files.PutOption) int {
	var wg sync.WaitGroup
	var kept atomic.Int64
	start := make(chan struct{})
	for range n {
		wg.Go(func() {
			<-start
			if _, err := f.Put(ctx, "a.png", bytes.NewReader(png), opts...); err == nil {
				kept.Add(1)
			}
		})
	}
	close(start)
	wg.Wait()
	return int(kept.Load())
}

// One uploader can't use up what all share, and what it has waiting is freed by
// whatever ends the wait.
func TestPendingCapsOfEachUploader(t *testing.T) {
	cfg := filestest.DefaultConfig()
	cfg.MaxPendingFilesEach = 2
	f := filestest.NewWith(t, cfg)
	ann, ben := files.UploadedBy(merchant.Of("1")), files.UploadedBy(merchant.Of("2"))
	full := func(why string) {
		t.Helper()
		if _, err := f.Put(ctx, "a.png", bytes.NewReader(png), ann); !errors.Is(err, files.ErrUploaderPending) {
			t.Fatalf("%s: %v, want ErrUploaderPending", why, err)
		}
	}
	first, second := put(t, f, "a.png", png, ann), put(t, f, "b.png", png, ann)
	full("a third")
	put(t, f, "a.png", png, ben)
	put(t, f, "a.png", png)
	put(t, f, "a.png", png, files.WithScope(merchant.Of("1"))) // whose it is isn't who puts it
	put(t, f, "a.png", png, files.UploadedBy(files.Scope{}))

	if err := f.Claim(ctx, []string{first.Key}); err != nil {
		t.Fatal(err)
	}
	third := put(t, f, "c.png", png, ann)
	full("after Claim")
	if err := f.Release(ctx, []string{second.Key}); err != nil {
		t.Fatal(err)
	}
	put(t, f, "d.png", png, ann)
	full("after Release")
	filestest.ClockOf(t, f).Advance(16 * time.Minute)
	filestest.Sweep(t, f, filestest.Held(first.Key, third.Key)) // one rescued, one let go
	put(t, f, "e.png", png, ann)
	put(t, f, "f.png", png, ann)
	full("after Sweep")

	// A Put that fails gives its room back, whatever it fails of.
	g := filestest.NewWith(t, cfg)
	put(t, g, "a.png", png, ann)
	for name, fail := range map[string]func() error{
		"too large": func() error {
			_, err := g.Put(ctx, "a.png", io.MultiReader(bytes.NewReader(png), bytes.NewReader(make([]byte, 5000))), ann, files.MaxSize(4000))
			return err
		},
		"cut off": func() error {
			_, err := g.Put(ctx, "a.png", io.MultiReader(bytes.NewReader(make([]byte, 4000)), iotest.ErrReader(io.ErrUnexpectedEOF)), ann)
			return err
		},
		"cancelled": func() error {
			c, cancel := context.WithCancel(ctx)
			_, err := g.Put(c, "a.png", io.MultiReader(bytes.NewReader(make([]byte, 4000)), readerFunc(func([]byte) (int, error) { cancel(); return 0, io.EOF })), ann)
			return err
		},
	} {
		if err := fail(); err == nil || errors.Is(err, files.ErrUploaderPending) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	put(t, g, "b.png", png, ann)
	if _, err := g.Put(ctx, "a.png", bytes.NewReader(png), ann); !errors.Is(err, files.ErrUploaderPending) {
		t.Fatalf("after the failed ones: %v", err)
	}
}

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

func TestPendingBytesOfEachUploader(t *testing.T) {
	cfg := filestest.DefaultConfig()
	cfg.MaxSize = int64(len(png))
	cfg.MaxPendingBytesEach = 2*int64(len(png)) + 1
	f := filestest.NewWith(t, cfg)
	ann := files.UploadedBy(merchant.Of("1"))
	put(t, f, "a.png", png, ann)
	put(t, f, "b.png", png, ann)
	if _, err := f.Put(ctx, "c.png", bytes.NewReader(png), ann); !errors.Is(err, files.ErrUploaderPending) {
		t.Fatalf("over the bytes of one: %v", err)
	}
	put(t, f, "c.png", png, files.UploadedBy(merchant.Of("2")))

	// A most below max_size lets one file through, and not two.
	cfg.MaxPendingBytesEach = 1
	g := filestest.NewWith(t, cfg)
	put(t, g, "a.png", png, ann)
	if _, err := g.Put(ctx, "b.png", bytes.NewReader(png), ann); !errors.Is(err, files.ErrUploaderPending) {
		t.Fatalf("a second under a most below max_size: %v", err)
	}
}

func TestPendingCapsOfEachUploaderAtOnce(t *testing.T) {
	cfg := filestest.DefaultConfig()
	cfg.MaxPendingFilesEach = 3
	f := filestest.NewWith(t, cfg)
	if kept := putAtOnce(f, 40, files.UploadedBy(merchant.Of("1"))); kept != 3 {
		t.Errorf("%d of 40 uploads at once were kept, want 3", kept)
	}
}

// An uploader that wasn't read from a declared kind, or has no id, mustn't count
// as nobody.
func TestUploadedByARefusedScope(t *testing.T) {
	f := filestest.New(t)
	if _, err := f.Put(ctx, "a.png", bytes.NewReader(png), files.UploadedBy(merchant.Of(""))); !errors.Is(err, files.ErrBadScope) {
		t.Errorf("an empty id: %v", err)
	}
}

// Without limits for each, as before them, one uploader may use what all share.
func TestNoCapOfEachUploader(t *testing.T) {
	cfg := filestest.DefaultConfig()
	cfg.MaxPendingFiles = 10
	db, err := bolt.Open(filepath.Join(t.TempDir(), "index.db"), 0o600, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	old, err := files.New(filestest.NewMemory(), db, struct{ files.Config }{cfg}, nil, files.WithoutInUse()) // has no UploaderConfig
	if err != nil {
		t.Fatal(err)
	}
	for name, f := range map[string]*files.Files{"zero": filestest.NewWith(t, cfg), "a config from before": old} {
		if kept := putAtOnce(f, 20, files.UploadedBy(merchant.Of("1"))); kept != 10 {
			t.Errorf("%s: %d kept, want 10", name, kept)
		}
	}
}

func TestEmpty(t *testing.T) {
	db, err := bolt.Open(filepath.Join(t.TempDir(), "index.db"), 0o600, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := func(when string, want bool) {
		t.Helper()
		if got, err := files.Empty(db); err != nil || got != want {
			t.Errorf("%s: %v, %v, want %v", when, got, err, want)
		}
	}
	want("a new file", true)
	if err := db.View(func(tx *bolt.Tx) error {
		if k, _ := tx.Cursor().First(); k != nil {
			t.Errorf("Empty wrote %q", k)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	cfg, clock := filestest.DefaultConfig(), filestest.NewClock(time.Now())
	f, err := files.New(filestest.NewMemory(), db, cfg, filestest.Held(), files.WithClock(clock))
	if err != nil {
		t.Fatal(err)
	}
	want("after New", true)
	file := put(t, f, "a.png", png)
	want("a pending file", false)
	if err := f.Claim(ctx, []string{file.Key}); err != nil {
		t.Fatal(err)
	}
	want("a kept file", false)
	if err := f.Release(ctx, []string{file.Key}); err != nil {
		t.Fatal(err)
	}
	want("a file being deleted", false)
	clock.Advance(2 * time.Minute)
	if err := f.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	want("after the last is deleted", true)
	if err := db.Update(func(tx *bolt.Tx) error {
		return tx.Bucket([]byte("files")).Put([]byte(strings.Repeat("a", 32)), []byte{0xff})
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.Sweep(ctx); err != nil { // sets it aside
		t.Fatal(err)
	}
	want("a record set aside", false)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := files.Empty(db); !errors.Is(err, files.ErrBackend) {
		t.Errorf("a closed index: %v", err)
	}
}
