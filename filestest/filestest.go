package filestest

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/epistemer/cfgx"
	"github.com/epistemer/files"
	bolt "go.etcd.io/bbolt"
)

// Config is a files.Config with the documented defaults, a 32-byte link
// secret, and fields a test may change.
type Config struct {
	MaxSize             int64
	PendingTTL          time.Duration
	ReleaseGrace        time.Duration
	MaxPendingFiles     int
	MaxPendingBytes     int64
	MaxPendingFilesEach int
	MaxPendingBytesEach int64
	LinkTTL             time.Duration
	LinkSecret          cfgx.Secret
	LinkSecretPrevious  cfgx.Secret
}

// DefaultConfig returns interface.md §7's defaults and a test link secret.
func DefaultConfig() *Config {
	return &Config{
		MaxSize: 20 << 20, PendingTTL: 15 * time.Minute, ReleaseGrace: time.Minute,
		MaxPendingFiles: 1000, MaxPendingBytes: 1 << 30, LinkTTL: 5 * time.Minute,
		LinkSecret: cfgx.NewSecret(strings.Repeat("k", 32)),
	}
}

func (c *Config) FilesMaxSize() int64                  { return c.MaxSize }
func (c *Config) FilesPendingTTL() time.Duration       { return c.PendingTTL }
func (c *Config) FilesReleaseGrace() time.Duration     { return c.ReleaseGrace }
func (c *Config) FilesMaxPendingFiles() int            { return c.MaxPendingFiles }
func (c *Config) FilesMaxPendingBytes() int64          { return c.MaxPendingBytes }
func (c *Config) FilesMaxPendingFilesEach() int        { return c.MaxPendingFilesEach }
func (c *Config) FilesMaxPendingBytesEach() int64      { return c.MaxPendingBytesEach }
func (c *Config) FilesLinkTTL() time.Duration          { return c.LinkTTL }
func (c *Config) FilesLinkSecret() cfgx.Secret         { return c.LinkSecret }
func (c *Config) FilesLinkSecretPrevious() cfgx.Secret { return c.LinkSecretPrevious }

var (
	_ files.Config         = (*Config)(nil)
	_ files.UploaderConfig = (*Config)(nil)
)

// fixture is what New made, for the Assert helpers.
type fixture struct {
	store *Memory
	clock *Clock
	cfg   *Config
	mu    sync.Mutex
	inUse files.InUse
}

var fixtures sync.Map // *files.Files -> *fixture

// New returns Files over an in-memory store, an index in the test's temp
// directory, DefaultConfig and a test clock at 2026-01-01 UTC. Until a Sweep
// or Assert passes one, its InUse says nothing is held. Options apply after
// filestest's own, so a test can pass WithClock or WithPrivateDefault.
func New(t testing.TB, opts ...files.Option) *files.Files {
	return NewWith(t, DefaultConfig(), opts...)
}

// NewWith is New with a config of the test's.
func NewWith(t testing.TB, cfg *Config, opts ...files.Option) *files.Files {
	t.Helper()
	db, err := bolt.Open(filepath.Join(t.TempDir(), "files-index.db"), 0o600, &bolt.Options{Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	fx := &fixture{store: NewMemory(), clock: NewClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)), cfg: cfg}
	inUse := func(ctx context.Context, keys []string) (map[string]bool, error) {
		fx.mu.Lock()
		fn := fx.inUse
		fx.mu.Unlock()
		if fn == nil {
			return map[string]bool{}, nil
		}
		return fn(ctx, keys)
	}
	f, err := files.New(fx.store, db, cfg, inUse, append([]files.Option{files.WithClock(fx.clock)}, opts...)...)
	if err != nil {
		t.Fatal(err)
	}
	fixtures.Store(f, fx)
	t.Cleanup(func() { fixtures.Delete(f) })
	return f
}

func fixtureOf(t testing.TB, f *files.Files) *fixture {
	t.Helper()
	v, ok := fixtures.Load(f)
	if !ok {
		t.Fatal("filestest: these Files weren't made by filestest.New")
	}
	return v.(*fixture)
}

// ClockOf returns the test clock New gave f.
func ClockOf(t testing.TB, f *files.Files) *Clock { return fixtureOf(t, f).clock }

// StoreOf returns the in-memory store New gave f.
func StoreOf(t testing.TB, f *files.Files) *Memory { return fixtureOf(t, f).store }

// SetInUse makes f's InUse answer with inUse from now on; nil says nothing is held.
func SetInUse(t testing.TB, f *files.Files, inUse files.InUse) {
	fx := fixtureOf(t, f)
	fx.mu.Lock()
	fx.inUse = inUse
	fx.mu.Unlock()
}

// Held is an InUse that holds exactly keys.
func Held(keys ...string) files.InUse {
	set := map[string]bool{}
	for _, k := range keys {
		set[k] = true
	}
	return func(_ context.Context, ks []string) (map[string]bool, error) {
		out := map[string]bool{}
		for _, k := range ks {
			if set[k] {
				out[k] = true
			}
		}
		return out, nil
	}
}

// Sweep runs one pass with inUse, the clock as it stands.
func Sweep(t testing.TB, f *files.Files, inUse files.InUse) {
	t.Helper()
	SetInUse(t, f, inUse)
	if err := f.Sweep(context.Background()); err != nil {
		t.Fatalf("filestest: sweep: %v", err)
	}
}

// AssertSettled advances the clock past pending_ttl and release_grace,
// sweeps with inUse and fails if a Pending or Releasing record is left (a
// bare Pending record, whose blob was never stored, does not count).
func AssertSettled(t testing.TB, f *files.Files, inUse files.InUse) {
	t.Helper()
	fx := fixtureOf(t, f)
	fx.clock.Advance(fx.cfg.PendingTTL + time.Second)
	Sweep(t, f, inUse)
	fx.clock.Advance(fx.cfg.ReleaseGrace + time.Second)
	Sweep(t, f, inUse)
	_ = f.Each(context.Background(), func(e files.Entry) error {
		if e.State == files.Kept || (e.State == files.Pending && e.SHA256 == "") {
			return nil
		}
		t.Errorf("filestest: %s is still %s", e.Key, e.State)
		return nil
	})
}

// AssertNoOrphans fails on a blob without a record and on a Kept record
// without a blob.
func AssertNoOrphans(t testing.TB, f *files.Files) {
	t.Helper()
	fx := fixtureOf(t, f)
	ctx := context.Background()
	recs := map[string]files.State{}
	_ = f.Each(ctx, func(e files.Entry) error { recs[e.Key] = e.State; return nil })
	keys, _ := fx.store.List(ctx, "", 1<<30)
	stored := map[string]bool{}
	for _, k := range keys {
		stored[k] = true
		if _, ok := recs[k]; !ok {
			t.Errorf("filestest: blob %s has no record", k)
		}
	}
	for k, s := range recs {
		if s == files.Kept && !stored[k] {
			t.Errorf("filestest: kept record %s has no blob", k)
		}
	}
}

// AssertStored fails unless key is stored and readable, and returns its File.
func AssertStored(t testing.TB, f *files.Files, key string) files.File {
	t.Helper()
	file, err := f.Stat(context.Background(), key)
	if err != nil {
		t.Fatalf("filestest: %s not stored: %v", key, err)
	}
	return file
}
