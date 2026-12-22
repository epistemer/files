package files

import (
	"context"
	"errors"
	"io"
	"slices"
	"time"

	bolt "go.etcd.io/bbolt"
)

// Open returns the file's bytes and record. The seeker opens ranges lazily
// from the record's Size. ErrNotFound for a key that isn't stored or is
// Releasing.
func (f *Files) Open(ctx context.Context, key string, opts ...CallOption) (io.ReadSeekCloser, File, error) {
	file, err := f.Stat(ctx, key, opts...)
	if err != nil {
		return nil, File{}, err
	}
	return &lazy{ctx: ctx, store: f.store, key: key, size: file.Size}, file, nil
}

// Stat returns the file's record.
func (f *Files) Stat(_ context.Context, key string, opts ...CallOption) (File, error) {
	o, err := callOpts(opts)
	if err != nil {
		return File{}, err
	}
	r, err := f.servable(key)
	if err != nil {
		return File{}, err
	}
	if err := o.scope.check(r); err != nil {
		return File{}, err
	}
	return r.file(key), nil
}

// servable reads a record that may be read: stored and not Releasing.
func (f *Files) servable(key string) (record, error) {
	if !ValidKey(key) {
		return record{}, ErrBadKey
	}
	r, err := f.get(key)
	if err != nil {
		return r, err
	}
	if r.State == Releasing || !r.filled() {
		return r, ErrNotFound
	}
	return r, nil
}

// Claim marks files held by a committed record. Twice is fine. A Releasing
// file is ErrReleased, a missing one ErrNotFound; nothing changes then.
func (f *Files) Claim(_ context.Context, keys []string, opts ...CallOption) error {
	o, err := callOpts(opts)
	if err != nil {
		return err
	}
	for _, k := range keys {
		if !ValidKey(k) {
			return ErrBadKey
		}
	}
	now := f.now()
	var claimed []string
	err = f.write(func(files, pending *bolt.Bucket) error {
		claimed = claimed[:0] // Batch may run fn again
		for _, k := range keys {
			v := files.Get([]byte(k))
			if v == nil {
				return ErrNotFound
			}
			r, err := unmarshal(v)
			if err != nil {
				return err
			}
			if err := o.scope.check(r); err != nil {
				return err
			}
			switch r.State {
			case Releasing:
				return ErrReleased
			case Pending:
				if err := setState(files, pending, k, r, Kept, now); err != nil {
					return err
				}
				claimed = append(claimed, k)
			}
		}
		return nil
	})
	if err != nil {
		return known(err)
	}
	for _, k := range claimed {
		f.record(k, Kept, "claim")
	}
	return nil
}

// Release queues the deletion of files whose record is gone. It asks InUse
// first: a key some record still holds goes back to Kept. The others are
// set Releasing, and the sweeper deletes them after release_grace, asking
// InUse again first (A3).
func (f *Files) Release(ctx context.Context, keys []string, opts ...CallOption) error {
	o, err := callOpts(opts)
	if err != nil {
		return err
	}
	for _, k := range keys {
		if !ValidKey(k) {
			return ErrBadKey
		}
	}
	held, err := f.held(ctx, keys)
	if err != nil {
		return ErrBackend.Wrap(err)
	}
	now := f.now()
	var drop, keep []string
	// Lock the held keys, sorted, so taking one back to Kept can't meet a
	// delete in progress.
	var locked []string
	for _, k := range keys {
		if held[k] && !slices.Contains(locked, k) {
			locked = append(locked, k)
		}
	}
	slices.Sort(locked)
	for _, k := range locked {
		defer f.lock(k)()
	}
	err = f.write(func(files, pending *bolt.Bucket) error {
		drop, keep = drop[:0], keep[:0]
		for _, k := range keys {
			v := files.Get([]byte(k))
			if v == nil {
				continue // already gone
			}
			r, err := unmarshal(v)
			if err != nil {
				return err
			}
			if err := o.scope.check(r); err != nil {
				return err
			}
			switch {
			case held[k] && r.State != Kept:
				if err := setState(files, pending, k, r, Kept, now); err != nil {
					return err
				}
				keep = append(keep, k)
			case held[k]:
			case r.State != Releasing:
				if err := setState(files, pending, k, r, Releasing, now); err != nil {
					return err
				}
				drop = append(drop, k)
			}
		}
		return nil
	})
	if err != nil {
		return known(err)
	}
	for _, k := range keep {
		f.record(k, Kept, "release")
	}
	// The sweeper deletes them after release_grace, asking InUse again, so a
	// record that holds one of them meanwhile keeps it (guarantee 3).
	for _, k := range drop {
		f.record(k, Releasing, "release")
	}
	return nil
}

// remove deletes a Releasing file's blob, then its record, if the record is
// still Releasing at the state_at the caller read. It holds key's lock
// throughout, so no rescue can keep the record while its blob goes. A failed
// delete leaves it Releasing with a fresh state_at, so the sweeper waits a
// grace again.
func (f *Files) remove(ctx context.Context, key string, at time.Time, cause string) bool {
	defer f.lock(key)()
	r, err := f.get(key)
	if err != nil || r.State != Releasing || !r.StateAt.Equal(at) {
		return false // gone, rescued or touched since the caller read it
	}
	if err := f.store.Delete(ctx, key); err != nil {
		f.log.Warn("files: delete failed; will retry", "key", key, "error", err)
		_ = f.write(func(files, pending *bolt.Bucket) error {
			v := files.Get([]byte(key))
			if v == nil {
				return nil
			}
			r, err := unmarshal(v)
			if err != nil || r.State != Releasing {
				return err
			}
			return setState(files, pending, key, r, Releasing, f.now())
		})
		return false
	}
	if err := f.write(func(files, pending *bolt.Bucket) error {
		_ = pending.Delete([]byte(key))
		return files.Delete([]byte(key))
	}); err != nil {
		return false
	}
	f.record(key, Deleted, cause)
	return true
}

// Entry is a file's place in the index, for Each.
type Entry struct {
	File
	State   State
	StateAt time.Time
}

// Each calls fn with every file in the index, in key order, including
// Pending ones not yet filled in and Releasing ones (A3: for an activity page
// and for filestest's assertions). An error from fn stops it.
func (f *Files) Each(_ context.Context, fn func(Entry) error) error {
	err := f.db.View(func(tx *bolt.Tx) error {
		return tx.Bucket(bucketFiles).ForEach(func(k, v []byte) error {
			r, err := unmarshal(v)
			if err != nil {
				return nil // set aside by the sweeper
			}
			return fn(Entry{File: r.file(string(k)), State: r.State, StateAt: r.StateAt})
		})
	})
	return err
}

// known passes the package's own errors through and wraps the rest.
func known(err error) error {
	for _, e := range []error{ErrNotFound, ErrReleased, ErrScope, ErrBadKey, ErrTooManyPending} {
		if errors.Is(err, e) {
			return err
		}
	}
	return ErrBackend.Wrap(err)
}

// lazy is Open's seeker: it opens a range only when read.
type lazy struct {
	ctx   context.Context
	store Store
	key   string
	size  int64
	off   int64
	rc    io.ReadCloser
}

func (l *lazy) Read(p []byte) (int, error) {
	if l.off >= l.size {
		return 0, io.EOF
	}
	if l.rc == nil {
		rc, err := l.store.OpenRange(l.ctx, l.key, l.off, -1)
		if err != nil {
			return 0, err
		}
		l.rc = rc
	}
	n, err := l.rc.Read(p)
	l.off += int64(n)
	return n, err
}

func (l *lazy) Seek(offset int64, whence int) (int64, error) {
	var to int64
	switch whence {
	case io.SeekStart:
		to = offset
	case io.SeekCurrent:
		to = l.off + offset
	case io.SeekEnd:
		to = l.size + offset
	default:
		return l.off, errString("files: bad whence")
	}
	if to < 0 {
		return l.off, errString("files: negative position")
	}
	if to != l.off && l.rc != nil {
		_ = l.rc.Close()
		l.rc = nil
	}
	l.off = to
	return to, nil
}

func (l *lazy) Close() error {
	if l.rc != nil {
		return l.rc.Close()
	}
	return nil
}
