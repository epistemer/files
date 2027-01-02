package files

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/epistemer/cfgx"
	bolt "go.etcd.io/bbolt"
)

// Config is what files reads from the app's settings, at each call.
type Config interface {
	FilesMaxSize() int64
	FilesPendingTTL() time.Duration
	FilesReleaseGrace() time.Duration
	FilesMaxPendingFiles() int
	FilesMaxPendingBytes() int64
	FilesLinkTTL() time.Duration          // A1
	FilesLinkSecret() cfgx.Secret         // A1; at least 32 bytes
	FilesLinkSecretPrevious() cfgx.Secret // A1; at least 32 bytes when set
}

// UploaderConfig is what a Config may say besides: how much one uploader
// (UploadedBy) may have waiting to be claimed, so that none can use up what
// max_pending_files and max_pending_bytes leave for all. Zero is no most of its
// own. filesschema's settings have both; a Config without them sets none (A9).
type UploaderConfig interface {
	FilesMaxPendingFilesEach() int
	FilesMaxPendingBytesEach() int64
}

// InUse reports which of keys any record still holds. It is required (D4).
type InUse func(ctx context.Context, keys []string) (map[string]bool, error)

// Recorder is told of each change of a file's state.
type Recorder func(Event)

// Event is one change of a file's state.
type Event struct {
	Time  time.Time
	Key   string
	State State  // Pending, Kept, Releasing, Deleted
	Cause string // "put", "claim", "release", "sweep", "rescue", "reconcile", "rebuild"
}

// Option configures New.
type Option func(*Files)

// WithoutInUse opts out of InUse explicitly: pending files are never swept
// and Release deletes without asking (logged at start).
func WithoutInUse() Option { return func(f *Files) { f.noInUse = true } }

// WithClock replaces the clock, for tests.
func WithClock(c Clock) Option { return func(f *Files) { f.clock = c } }

// WithLogger sets the logger; slog.Default otherwise.
func WithLogger(l *slog.Logger) Option { return func(f *Files) { f.log = l } }

// WithRecorder is told of every change of state.
func WithRecorder(r Recorder) Option { return func(f *Files) { f.rec = r } }

// WithPrivateDefault makes every Put private unless it says Public() (A1).
func WithPrivateDefault() Option { return func(f *Files) { f.privateDefault = true } }

// Files stores files and keeps their index.
type Files struct {
	store          Store
	db             *bolt.DB
	cfg            Config
	inUse          InUse
	noInUse        bool
	clock          Clock
	log            *slog.Logger
	rec            Recorder
	privateDefault bool
	running        atomic.Bool

	locksMu sync.Mutex
	locks   map[string]*keyLock // held while a file is deleted or rescued
}

type keyLock struct {
	sync.Mutex
	n int
}

// lock serialises deleting key's blob with taking key back to Kept, so a
// rescue never keeps a record whose blob is being deleted.
func (f *Files) lock(key string) func() {
	f.locksMu.Lock()
	if f.locks == nil {
		f.locks = map[string]*keyLock{}
	}
	l := f.locks[key]
	if l == nil {
		l = &keyLock{}
		f.locks[key] = l
	}
	l.n++
	f.locksMu.Unlock()
	l.Lock()
	return func() {
		l.Unlock()
		f.locksMu.Lock()
		if l.n--; l.n == 0 {
			delete(f.locks, key)
		}
		f.locksMu.Unlock()
	}
}

var (
	bucketFiles   = []byte("files")
	bucketPending = []byte("pending") // key -> nothing; the pending set, for the caps
	bucketBad     = []byte("bad")     // records that didn't decode, set aside
)

// New returns Files over the store s and the bbolt index. inUse is required
// unless WithoutInUse is given (ErrNoInUse).
func New(s Store, index *bolt.DB, cfg Config, inUse InUse, opts ...Option) (*Files, error) {
	f := &Files{store: s, db: index, cfg: cfg, inUse: inUse, clock: systemClock{}, log: slog.Default()}
	for _, o := range opts {
		o(f)
	}
	if inUse == nil && !f.noInUse {
		return nil, ErrNoInUse
	}
	if f.noInUse {
		f.inUse = nil
		f.log.Warn("files: running without InUse; pending files are never swept")
	}
	if err := index.Update(func(tx *bolt.Tx) error {
		for _, b := range [][]byte{bucketFiles, bucketPending, bucketBad} {
			if _, err := tx.CreateBucketIfNotExists(b); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return nil, ErrBackend.Wrap(err)
	}
	if _, _, err := f.linkSecrets(); err != nil && err != ErrLinkSecret {
		return nil, err
	}
	return f, nil
}

// Empty reports whether an index holds no file, in any state. It reads one key
// and writes nothing, so it can be asked before New, of an index that may be
// another app's: New writes to it (A9). A record that the sweeper set aside
// because it doesn't decode counts as a file.
func Empty(index *bolt.DB) (bool, error) {
	empty := true
	if err := index.View(func(tx *bolt.Tx) error {
		for _, name := range [][]byte{bucketFiles, bucketBad} {
			if b := tx.Bucket(name); b != nil {
				if k, _ := b.Cursor().First(); k != nil {
					empty = false
				}
			}
		}
		return nil
	}); err != nil {
		return false, ErrBackend.Wrap(err)
	}
	return empty, nil
}

// now is UTC with no monotonic reading, so a File from Put equals one read back.
func (f *Files) now() time.Time { return f.clock.Now().Round(0).UTC() }

func (f *Files) record(key string, s State, cause string) {
	if f.rec != nil {
		f.rec(Event{Time: f.now(), Key: key, State: s, Cause: cause})
	}
}

// held asks InUse, or, without it, says nothing is held.
func (f *Files) held(ctx context.Context, keys []string) (map[string]bool, error) {
	if f.inUse == nil || len(keys) == 0 {
		return map[string]bool{}, nil
	}
	m, err := f.inUse(ctx, keys)
	if err != nil {
		return nil, err
	}
	if m == nil {
		m = map[string]bool{}
	}
	return m, nil
}

// get reads key's record. ErrNotFound if there is none.
func (f *Files) get(key string) (record, error) {
	var r record
	err := f.db.View(func(tx *bolt.Tx) error {
		v := tx.Bucket(bucketFiles).Get([]byte(key))
		if v == nil {
			return ErrNotFound
		}
		var err error
		r, err = unmarshal(v)
		return err
	})
	if err != nil && err != ErrNotFound {
		return r, ErrBackend.Wrap(err)
	}
	return r, err
}

// write runs fn in a batched update (bbolt's Batch; ADR 0002).
func (f *Files) write(fn func(files, pending *bolt.Bucket) error) error {
	return f.db.Batch(func(tx *bolt.Tx) error {
		return fn(tx.Bucket(bucketFiles), tx.Bucket(bucketPending))
	})
}

func setState(files, pending *bolt.Bucket, key string, r record, s State, at time.Time) error {
	r.State, r.StateAt = s, at
	if s != Pending {
		r.Uploader = "" // kept only to count what is pending
	}
	if s == Pending {
		if err := pending.Put([]byte(key), nil); err != nil {
			return err
		}
	} else if err := pending.Delete([]byte(key)); err != nil {
		return err
	}
	return files.Put([]byte(key), r.marshal())
}

// CallOption applies to Claim, Release, Open, Stat and Link.
type CallOption func(*callOptions)

type callOptions struct{ scope scopeCheck }

// RequireScope makes the call fail with ErrScope if the file's scope differs,
// and with ErrBadScope if s is one Of or All refused.
func RequireScope(s Scope) CallOption {
	return func(o *callOptions) { o.scope = requireScope(s) }
}

func callOpts(opts []CallOption) (callOptions, error) {
	var o callOptions
	for _, fn := range opts {
		fn(&o)
	}
	return o, o.scope.err()
}

type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now() }
