package index

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"
)

// app is the app's database in miniature: the keys its rows hold.
type app struct {
	mu   sync.Mutex
	held map[string]bool
}

func (a *app) commit(k string) { a.mu.Lock(); a.held[k] = true; a.mu.Unlock() }
func (a *app) remove(k string) { a.mu.Lock(); delete(a.held, k); a.mu.Unlock() }
func (a *app) inUse(_ context.Context, keys []string) (map[string]bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	m := map[string]bool{}
	for _, k := range keys {
		m[k] = a.held[k]
	}
	return m, nil
}

const (
	ttl   = 15 * time.Minute
	grace = time.Minute
)

type env struct {
	t     testing.TB
	path  string
	store *memStore
	clock *testClock
	app   *app
}

func newEnv(t testing.TB) *env {
	return &env{t: t, path: filepath.Join(t.TempDir(), "files.db"), store: newMem(),
		clock: &testClock{t: time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)}, app: &app{held: map[string]bool{}}}
}

// boot opens the index as a process start does: only bbolt and the store carry state.
func (e *env) boot(batch bool) (*Files, func()) {
	db, err := bolt.Open(e.path, 0o600, &bolt.Options{NoSync: false})
	if err != nil {
		e.t.Fatal(err)
	}
	f, err := New(db, e.store, e.clock, Config{PendingTTL: ttl, ReleaseGrace: grace, Batch: batch})
	if err != nil {
		e.t.Fatal(err)
	}
	f.InUse = e.app.inUse
	return f, func() { db.Close() }
}

func (e *env) records(f *Files) map[string]Record {
	out := map[string]Record{}
	f.db.View(func(tx *bolt.Tx) error {
		return tx.Bucket(bucket).ForEach(func(k, v []byte) error {
			r, _ := Unmarshal(v)
			out[string(k)] = r
			return nil
		})
	})
	return out
}

// settle is "a day later": the sweeper runs until it has nothing to do.
func (e *env) settle(f *Files) {
	for i := 0; i < 4; i++ {
		e.clock.Advance(ttl + 2*grace)
		if _, err := f.Reconcile(context.Background()); err != nil {
			e.t.Fatal(err)
		}
		e.clock.Advance(2 * grace)
		if _, _, err := f.Sweep(context.Background()); err != nil {
			e.t.Fatal(err)
		}
	}
}

// check is D15: nothing an app row holds is gone, and nothing is left over.
func (e *env) check(f *Files) {
	e.t.Helper()
	recs := e.records(f)
	e.app.mu.Lock()
	defer e.app.mu.Unlock()
	for k := range e.app.held {
		if !e.store.Has(k) {
			e.t.Errorf("D15: %s is held by a row and its blob is gone", k)
		}
		if _, ok := recs[k]; !ok {
			e.t.Errorf("D15: %s is held by a row and has no record", k)
		}
	}
	for _, k := range e.store.keys() {
		if _, ok := recs[k]; !ok {
			e.t.Errorf("a blob without a record: %s", k)
		}
		if !e.app.held[k] {
			e.t.Errorf("a blob nothing holds survived the sweeps: %s", k)
		}
	}
	for k, r := range recs {
		if !e.app.held[k] {
			e.t.Errorf("a record nothing holds survived the sweeps: %s (%v)", k, r.State)
		}
	}
}

func crashAt(point string) func(string) error {
	return func(p string) error {
		if p == point {
			return ErrCrash
		}
		return nil
	}
}

// The four kill points of brief §12 S2, and the Release ones.
func TestKillPoints(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name string
		run  func(e *env, f *Files)
	}{
		{"between the intent record and the blob", func(e *env, f *Files) {
			f.Crash = crashAt("after-intent")
			if err := f.Put(ctx, "k1", []byte("data"), "a.pdf", "application/pdf", ""); !errors.Is(err, ErrCrash) {
				t.Fatal(err)
			}
		}},
		{"between the blob and the record's fill-in", func(e *env, f *Files) {
			f.Crash = crashAt("after-blob")
			if err := f.Put(ctx, "k1", []byte("data"), "a.pdf", "application/pdf", ""); !errors.Is(err, ErrCrash) {
				t.Fatal(err)
			}
		}},
		{"between the app's commit and Claim", func(e *env, f *Files) {
			if err := f.Put(ctx, "k1", []byte("data"), "a.pdf", "application/pdf", ""); err != nil {
				t.Fatal(err)
			}
			e.app.commit("k1") // then the process dies before Claim
		}},
		{"between the app's row deletion and Release", func(e *env, f *Files) {
			f.Put(ctx, "k1", []byte("data"), "a.pdf", "application/pdf", "")
			e.app.commit("k1")
			f.Claim(ctx, "k1")
			e.app.remove("k1") // then the process dies before Release
		}},
		{"between Release's mark and the blob delete", func(e *env, f *Files) {
			f.Put(ctx, "k1", []byte("data"), "a.pdf", "application/pdf", "")
			e.app.commit("k1")
			f.Claim(ctx, "k1")
			e.app.remove("k1")
			f.Crash = crashAt("after-releasing")
			if err := f.Release(ctx, "k1"); !errors.Is(err, ErrCrash) {
				t.Fatal(err)
			}
		}},
		{"between Release's blob delete and the record delete", func(e *env, f *Files) {
			f.Put(ctx, "k1", []byte("data"), "a.pdf", "application/pdf", "")
			e.app.commit("k1")
			f.Claim(ctx, "k1")
			e.app.remove("k1")
			f.Crash = crashAt("after-delete-blob")
			if err := f.Release(ctx, "k1"); !errors.Is(err, ErrCrash) {
				t.Fatal(err)
			}
		}},
		{"between the sweeper's mark and its delete", func(e *env, f *Files) {
			f.Put(ctx, "k1", []byte("data"), "a.pdf", "application/pdf", "")
			f.Crash = crashAt("sweep-before-delete")
			e.clock.Advance(ttl + grace)
			f.Sweep(ctx)
			e.clock.Advance(2 * grace)
			if _, _, err := f.Sweep(ctx); !errors.Is(err, ErrCrash) {
				t.Fatalf("no crash: %v", err)
			}
		}},
		{"a key the app still holds, crash after Put and Claim", func(e *env, f *Files) {
			f.Put(ctx, "k1", []byte("data"), "a.pdf", "application/pdf", "")
			e.app.commit("k1")
			f.Claim(ctx, "k1")
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			f, closeDB := e.boot(false)
			c.run(e, f)
			closeDB() // the process is gone
			f, closeDB = e.boot(false)
			defer closeDB()
			e.settle(f)
			e.check(f)
		})
	}
}

// Claim twice is refused; release of a key a row still holds is a no-op.
func TestClaimAndReleaseGuards(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	f, closeDB := e.boot(false)
	defer closeDB()
	f.Put(ctx, "k1", []byte("x"), "n", "t", "")
	e.app.commit("k1")
	if err := f.Claim(ctx, "k1"); err != nil {
		t.Fatal(err)
	}
	if err := f.Claim(ctx, "k1"); !errors.Is(err, ErrAlreadyClaimed) {
		t.Fatalf("a second Claim of a kept key: %v", err)
	}
	// user A posts user B's key into A's form and then drops it: Release must not delete.
	if err := f.Release(ctx, "k1"); err != nil {
		t.Fatal(err)
	}
	if !e.store.Has("k1") {
		t.Fatal("Release deleted a file a row still holds")
	}
}

// The race of Claim against a sweep on one key, many interleavings, under -race.
// The app commits first (as in the brief): then Claim; the sweeper runs over a
// key past the TTL. The invariant: a committed key's blob survives.
func TestClaimRacesSweep(t *testing.T) {
	ctx := context.Background()
	for i := 0; i < 300; i++ {
		e := newEnv(t)
		f, closeDB := e.boot(false)
		f.Put(ctx, "k1", []byte("x"), "n", "t", "")
		e.clock.Advance(ttl + time.Second) // the key is past its TTL: the very edge
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); e.app.commit("k1"); _ = f.Claim(ctx, "k1") }() // the error is ignored post-commit, as in the brief
		go func() { defer wg.Done(); f.Sweep(ctx) }()
		wg.Wait()
		e.settle(f)
		e.check(f)
		closeDB()
	}
}

// A record that commits between the sweeper's two InUse calls is rescued.
func TestCommitBetweenTheTwoInUseCalls(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	f, closeDB := e.boot(false)
	defer closeDB()
	f.Put(ctx, "k1", []byte("x"), "n", "t", "")
	e.clock.Advance(ttl + time.Second)
	if _, _, err := f.Sweep(ctx); err != nil { // first question: unused, so releasing
		t.Fatal(err)
	}
	e.app.commit("k1") // commits between the questions
	if err := f.Claim(ctx, "k1"); err == nil {
		t.Fatal("Claim of a releasing key should refuse (the app learns it was late)")
	}
	e.clock.Advance(2 * grace)
	deleted, rescued, err := f.Sweep(ctx) // second question: used, so rescued
	if err != nil || deleted != 0 || rescued != 1 {
		t.Fatalf("deleted=%d rescued=%d err=%v", deleted, rescued, err)
	}
	e.check(f)
}

// The limit of D15: a commit LATER than TTL + grace after Put loses the file.
// This shows the rule the guide must state (the commit follows the Put within
// the TTL); Claim's refusal is how the app learns.
func TestCommitAfterTTLPlusGraceLosesTheFile(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	f, closeDB := e.boot(false)
	defer closeDB()
	f.Put(ctx, "k1", []byte("x"), "n", "t", "")
	e.clock.Advance(ttl + time.Second)
	f.Sweep(ctx) // to releasing
	e.clock.Advance(2 * grace)
	f.Sweep(ctx) // deleted: nothing held it
	e.app.commit("k1")
	if err := f.Claim(ctx, "k1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Claim: %v", err)
	}
	if e.store.Has("k1") {
		t.Fatal("expected the blob gone: this test documents the bound")
	}
}

// The sweeper's rescue of a file with a forgotten Claim is counted.
func TestForgottenClaimIsRescuedAndCounted(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	f, closeDB := e.boot(false)
	defer closeDB()
	f.Put(ctx, "k1", []byte("x"), "n", "t", "")
	e.app.commit("k1")
	e.clock.Advance(ttl + time.Second)
	_, rescued, err := f.Sweep(ctx)
	if err != nil || rescued != 1 {
		t.Fatalf("rescued=%d err=%v", rescued, err)
	}
	e.check(f)
}

// An InUse that forgets a table deletes live files on Reconcile: the hazard the
// guide must name (AssertSettled and the rescue warning are the defences).
func TestInUseThatForgetsATableDeletesLiveFiles(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	f, closeDB := e.boot(false)
	defer closeDB()
	f.Put(ctx, "k1", []byte("x"), "n", "t", "")
	e.app.commit("k1")
	f.Claim(ctx, "k1")
	f.InUse = func(context.Context, []string) (map[string]bool, error) { return map[string]bool{}, nil } // forgot a table
	e.clock.Advance(3 * grace)
	f.Reconcile(ctx)
	e.clock.Advance(3 * grace)
	f.Sweep(ctx)
	if e.store.Has("k1") {
		t.Fatal("expected the live file deleted")
	}
	_ = fmt.Sprint
}
