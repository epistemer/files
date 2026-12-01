// Package index is spike S2: the files index and the sweeper, with the pending,
// claim, release and sweep operations of brief §5, over bbolt with protobuf
// wire records, a fake blob store, a test clock, and crash points. It is
// throwaway: the library will use generated protobuf and its own Store types.
package index

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	bolt "go.etcd.io/bbolt"
	"google.golang.org/protobuf/encoding/protowire"
)

// State of a file in the index.
type State uint64

const (
	Pending   State = 1 // written before the blob; not yet claimed
	Kept      State = 2 // claimed by a record of the app
	Releasing State = 3 // being deleted: the blob goes, then the record
)

// Record is a file's index entry. On the wire: protobuf field numbers 1..7.
type Record struct {
	State   State
	StateAt time.Time
	Size    int64
	Type    string
	Name    string
	Scope   string
	SHA256  []byte
}

func (r Record) Marshal() []byte {
	var b []byte
	b = protowire.AppendTag(b, 1, protowire.VarintType)
	b = protowire.AppendVarint(b, uint64(r.State))
	b = protowire.AppendTag(b, 2, protowire.VarintType)
	b = protowire.AppendVarint(b, uint64(r.StateAt.UnixNano()))
	b = protowire.AppendTag(b, 3, protowire.VarintType)
	b = protowire.AppendVarint(b, uint64(r.Size))
	b = protowire.AppendTag(b, 4, protowire.BytesType)
	b = protowire.AppendString(b, r.Type)
	b = protowire.AppendTag(b, 5, protowire.BytesType)
	b = protowire.AppendString(b, r.Name)
	b = protowire.AppendTag(b, 6, protowire.BytesType)
	b = protowire.AppendString(b, r.Scope)
	b = protowire.AppendTag(b, 7, protowire.BytesType)
	b = protowire.AppendBytes(b, r.SHA256)
	return b
}

func Unmarshal(b []byte) (Record, error) {
	var r Record
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return r, protowire.ParseError(n)
		}
		b = b[n:]
		switch typ {
		case protowire.VarintType:
			v, n := protowire.ConsumeVarint(b)
			if n < 0 {
				return r, protowire.ParseError(n)
			}
			b = b[n:]
			switch num {
			case 1:
				r.State = State(v)
			case 2:
				r.StateAt = time.Unix(0, int64(v))
			case 3:
				r.Size = int64(v)
			}
		case protowire.BytesType:
			v, n := protowire.ConsumeBytes(b)
			if n < 0 {
				return r, protowire.ParseError(n)
			}
			b = b[n:]
			switch num {
			case 4:
				r.Type = string(v)
			case 5:
				r.Name = string(v)
			case 6:
				r.Scope = string(v)
			case 7:
				r.SHA256 = append([]byte(nil), v...)
			}
		default:
			n := protowire.ConsumeFieldValue(num, typ, b)
			if n < 0 {
				return r, protowire.ParseError(n)
			}
			b = b[n:]
		}
	}
	return r, nil
}

var (
	ErrNotFound       = errors.New("files: not found")
	ErrAlreadyClaimed = errors.New("files: already claimed")
	ErrCrash          = errors.New("crash point")
)

// Store is the blob store the library will define; this one is the minimum.
type Store interface {
	Put(ctx context.Context, key string, data []byte) error
	Delete(ctx context.Context, key string) error // missing is no error
	Has(key string) bool
}

// Clock is the test clock.
type Clock interface{ Now() time.Time }

type Config struct {
	PendingTTL   time.Duration
	ReleaseGrace time.Duration
	// Batch uses bbolt's Batch for the index writes (measured by the benchmarks).
	Batch bool
}

// Files is the library's core in miniature.
type Files struct {
	db    *bolt.DB
	store Store
	clock Clock
	cfg   Config
	// Crash, when set, is called at each named point; returning ErrCrash stops
	// the operation there, as a killed process would.
	Crash func(point string) error
	// InUse says which of keys some record of the app holds.
	InUse func(ctx context.Context, keys []string) (map[string]bool, error)

	mu sync.Mutex // serialises the sweeper's passes only
}

var bucket = []byte("files")

func New(db *bolt.DB, store Store, clock Clock, cfg Config) (*Files, error) {
	err := db.Update(func(tx *bolt.Tx) error { _, err := tx.CreateBucketIfNotExists(bucket); return err })
	return &Files{db: db, store: store, clock: clock, cfg: cfg}, err
}

func (f *Files) crash(p string) error {
	if f.Crash != nil {
		return f.Crash(p)
	}
	return nil
}

func (f *Files) write(fn func(b *bolt.Bucket) error) error {
	do := func(tx *bolt.Tx) error { return fn(tx.Bucket(bucket)) }
	if f.cfg.Batch {
		return f.db.Batch(do)
	}
	return f.db.Update(do)
}

func (f *Files) get(key string) (Record, error) {
	var r Record
	err := f.db.View(func(tx *bolt.Tx) error {
		v := tx.Bucket(bucket).Get([]byte(key))
		if v == nil {
			return ErrNotFound
		}
		var err error
		r, err = Unmarshal(v)
		return err
	})
	return r, err
}

// Put: the intent record first, then the blob, then the record's fill-in. A
// crash leaves a record and maybe a blob, never a blob without a record.
func (f *Files) Put(ctx context.Context, key string, data []byte, name, typ, scope string) error {
	now := f.clock.Now()
	if err := f.write(func(b *bolt.Bucket) error {
		return b.Put([]byte(key), Record{State: Pending, StateAt: now, Name: name, Scope: scope}.Marshal())
	}); err != nil {
		return err
	}
	if err := f.crash("after-intent"); err != nil {
		return err
	}
	if err := f.store.Put(ctx, key, data); err != nil {
		return err // the pending record stays; the sweeper releases it
	}
	if err := f.crash("after-blob"); err != nil {
		return err
	}
	return f.write(func(b *bolt.Bucket) error {
		r, err := Unmarshal(b.Get([]byte(key)))
		if err != nil {
			return err
		}
		r.Size, r.Type = int64(len(data)), typ
		return b.Put([]byte(key), r.Marshal())
	})
}

// Claim moves pending keys to kept. A kept key is ErrAlreadyClaimed (a key
// round-tripped through a form can't be claimed twice), a missing or
// releasing one ErrNotFound.
func (f *Files) Claim(ctx context.Context, keys ...string) error {
	now := f.clock.Now()
	return f.write(func(b *bolt.Bucket) error {
		for _, k := range keys {
			v := b.Get([]byte(k))
			if v == nil {
				return fmt.Errorf("%w: %s", ErrNotFound, k)
			}
			r, err := Unmarshal(v)
			if err != nil {
				return err
			}
			switch r.State {
			case Pending:
				r.State, r.StateAt = Kept, now
				if err := b.Put([]byte(k), r.Marshal()); err != nil {
					return err
				}
			case Kept:
				return fmt.Errorf("%w: %s", ErrAlreadyClaimed, k)
			default:
				return fmt.Errorf("%w: %s is being released", ErrNotFound, k)
			}
		}
		return nil
	})
}

// Release asks to delete keys the app no longer holds. It consults InUse first:
// a key some record still holds is not released (a user can't drop another
// record's file). The blob goes before the record.
func (f *Files) Release(ctx context.Context, keys ...string) error {
	used, err := f.InUse(ctx, keys)
	if err != nil {
		return err
	}
	var drop []string
	for _, k := range keys {
		if !used[k] {
			drop = append(drop, k)
		}
	}
	now := f.clock.Now()
	if err := f.write(func(b *bolt.Bucket) error {
		for _, k := range drop {
			v := b.Get([]byte(k))
			if v == nil {
				continue
			}
			r, err := Unmarshal(v)
			if err != nil {
				return err
			}
			if r.State != Releasing {
				r.State, r.StateAt = Releasing, now
				if err := b.Put([]byte(k), r.Marshal()); err != nil {
					return err
				}
			}
		}
		return nil
	}); err != nil {
		return err
	}
	if err := f.crash("after-releasing"); err != nil {
		return err
	}
	for _, k := range drop {
		if err := f.store.Delete(ctx, k); err != nil {
			return err
		}
		if err := f.crash("after-delete-blob"); err != nil {
			return err
		}
		if err := f.write(func(b *bolt.Bucket) error { return b.Delete([]byte(k)) }); err != nil {
			return err
		}
	}
	return nil
}

// Sweep settles what a crash or an abandoned upload left. Order matters: a
// pending key past the TTL is asked of InUse; if used it is rescued (claimed
// and counted), else it goes to releasing by compare-and-swap on (state,
// state_at). A releasing key past the grace is asked of InUse a second time; if
// still unused, its blob and record go; if used now, it is rescued to kept.
// Returns how many were rescued, for the sweeper's warning.
func (f *Files) Sweep(ctx context.Context) (deleted, rescued int, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := f.clock.Now()

	type cand struct {
		key string
		rec Record
	}
	var pend, rel []cand
	err = f.db.View(func(tx *bolt.Tx) error {
		return tx.Bucket(bucket).ForEach(func(k, v []byte) error {
			r, err := Unmarshal(v)
			if err != nil {
				return err
			}
			switch {
			case r.State == Pending && now.Sub(r.StateAt) >= f.cfg.PendingTTL:
				pend = append(pend, cand{string(k), r})
			case r.State == Releasing && now.Sub(r.StateAt) >= f.cfg.ReleaseGrace:
				rel = append(rel, cand{string(k), r})
			}
			return nil
		})
	})
	if err != nil {
		return
	}

	// Pending past the TTL: first InUse question.
	if len(pend) > 0 {
		keys := make([]string, len(pend))
		for i, c := range pend {
			keys[i] = c.key
		}
		used, uerr := f.InUse(ctx, keys)
		if uerr != nil {
			return 0, 0, uerr
		}
		for _, c := range pend {
			cas := func(to State) (bool, error) {
				swapped := false
				err := f.write(func(b *bolt.Bucket) error {
					v := b.Get([]byte(c.key))
					if v == nil {
						return nil
					}
					cur, err := Unmarshal(v)
					if err != nil {
						return err
					}
					if cur.State != Pending || !cur.StateAt.Equal(c.rec.StateAt) { // changed since we looked
						return nil
					}
					cur.State, cur.StateAt = to, now
					swapped = true
					return b.Put([]byte(c.key), cur.Marshal())
				})
				return swapped, err
			}
			if used[c.key] {
				if ok, err := cas(Kept); err != nil {
					return deleted, rescued, err
				} else if ok {
					rescued++
				}
				continue
			}
			if _, err := cas(Releasing); err != nil {
				return deleted, rescued, err
			}
		}
	}

	// Releasing past the grace: the second InUse question, then delete.
	// A record that committed between the two questions is rescued here.
	// Include keys that just went to releasing only on the next pass: the grace is the gap.
	if len(rel) > 0 {
		keys := make([]string, len(rel))
		for i, c := range rel {
			keys[i] = c.key
		}
		used, uerr := f.InUse(ctx, keys)
		if uerr != nil {
			return deleted, rescued, uerr
		}
		for _, c := range rel {
			if used[c.key] {
				_ = f.write(func(b *bolt.Bucket) error {
					v := b.Get([]byte(c.key))
					if v == nil {
						return nil
					}
					cur, err := Unmarshal(v)
					if err != nil || cur.State != Releasing {
						return err
					}
					cur.State, cur.StateAt = Kept, now
					rescued++
					return b.Put([]byte(c.key), cur.Marshal())
				})
				continue
			}
			if err := f.crash("sweep-before-delete"); err != nil {
				return deleted, rescued, err
			}
			if err := f.store.Delete(ctx, c.key); err != nil {
				return deleted, rescued, err
			}
			if err := f.write(func(b *bolt.Bucket) error { return b.Delete([]byte(c.key)) }); err != nil {
				return deleted, rescued, err
			}
			deleted++
		}
	}
	return
}

// Reconcile finds kept files nothing holds (an app row deleted, then a crash
// before Release): kept records older than the grace whose key InUse denies go
// to releasing, and the next Sweep deletes them. It is the only path that
// looks at kept files, and so the one that depends on InUse covering every
// table.
func (f *Files) Reconcile(ctx context.Context) (queued int, err error) {
	now := f.clock.Now()
	var keys []string
	err = f.db.View(func(tx *bolt.Tx) error {
		return tx.Bucket(bucket).ForEach(func(k, v []byte) error {
			r, err := Unmarshal(v)
			if err != nil {
				return err
			}
			if r.State == Kept && now.Sub(r.StateAt) >= f.cfg.ReleaseGrace {
				keys = append(keys, string(k))
			}
			return nil
		})
	})
	if err != nil || len(keys) == 0 {
		return
	}
	used, err := f.InUse(ctx, keys)
	if err != nil {
		return 0, err
	}
	for _, k := range keys {
		if used[k] {
			continue
		}
		err = f.write(func(b *bolt.Bucket) error {
			v := b.Get([]byte(k))
			if v == nil {
				return nil
			}
			r, err := Unmarshal(v)
			if err != nil || r.State != Kept {
				return err
			}
			r.State, r.StateAt = Releasing, now
			queued++
			return b.Put([]byte(k), r.Marshal())
		})
		if err != nil {
			return
		}
	}
	return
}
