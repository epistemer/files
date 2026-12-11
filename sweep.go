package files

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"time"

	"github.com/gabriel-vasile/mimetype"
	bolt "go.etcd.io/bbolt"
)

// Sweep runs one pass of the sweeper (A3; Run repeats it). Pending files
// older than pending_ttl are asked of InUse: a held one becomes Kept with a
// warning, an unheld one goes Pending to Releasing by compare-and-swap.
// Releasing files older than release_grace are asked again: held ones are
// rescued to Kept, the rest deleted, blob first. Without InUse it only
// retries Releasing files.
func (f *Files) Sweep(ctx context.Context) error {
	now := f.now()
	ttl, grace := f.cfg.FilesPendingTTL(), f.cfg.FilesReleaseGrace()
	type cand struct {
		key string
		at  time.Time
	}
	var pend, rel []cand
	var bad [][]byte
	err := f.db.View(func(tx *bolt.Tx) error {
		return tx.Bucket(bucketFiles).ForEach(func(k, v []byte) error {
			r, err := unmarshal(v)
			if err != nil {
				bad = append(bad, append([]byte(nil), k...))
				return nil
			}
			switch {
			case r.State == Pending && f.inUse != nil && now.Sub(r.StateAt) >= ttl:
				pend = append(pend, cand{string(k), r.StateAt})
			case r.State == Releasing && now.Sub(r.StateAt) >= grace:
				rel = append(rel, cand{string(k), r.StateAt})
			}
			return nil
		})
	})
	if err != nil {
		return ErrBackend.Wrap(err)
	}
	f.setAside(bad)

	if len(pend) > 0 {
		keys := make([]string, len(pend))
		for i, c := range pend {
			keys[i] = c.key
		}
		held, err := f.held(ctx, keys)
		if err != nil {
			return ErrBackend.Wrap(err)
		}
		for _, c := range pend {
			to, cause := Releasing, "sweep"
			if held[c.key] {
				to, cause = Kept, "rescue"
			}
			swapped := false
			if err := f.write(func(files, pending *bolt.Bucket) error {
				swapped = false
				v := files.Get([]byte(c.key))
				if v == nil {
					return nil
				}
				cur, err := unmarshal(v)
				if err != nil {
					return err
				}
				if cur.State != Pending || !cur.StateAt.Equal(c.at) {
					return nil // changed since the scan
				}
				swapped = true
				return setState(files, pending, c.key, cur, to, now)
			}); err != nil {
				return ErrBackend.Wrap(err)
			}
			if swapped {
				if to == Kept {
					f.log.Warn("files: a held file was never claimed; claimed it", "key", c.key)
				}
				f.record(c.key, to, cause)
			}
		}
	}

	if len(rel) > 0 {
		keys := make([]string, len(rel))
		for i, c := range rel {
			keys[i] = c.key
		}
		held, err := f.held(ctx, keys)
		if err != nil {
			return ErrBackend.Wrap(err)
		}
		for _, c := range rel {
			if held[c.key] {
				rescued := false
				unlock := f.lock(c.key)
				_ = f.write(func(files, pending *bolt.Bucket) error {
					rescued = false
					v := files.Get([]byte(c.key))
					if v == nil {
						return nil
					}
					cur, err := unmarshal(v)
					if err != nil || cur.State != Releasing {
						return err
					}
					rescued = true
					return setState(files, pending, c.key, cur, Kept, now)
				})
				unlock()
				if rescued {
					f.log.Warn("files: a releasing file is held again; kept it", "key", c.key)
					f.record(c.key, Kept, "rescue")
				}
				continue
			}
			f.remove(ctx, c.key, c.at, "sweep")
		}
	}
	return nil
}

// setAside moves records that don't decode to their own bucket, logged by key.
func (f *Files) setAside(keys [][]byte) {
	for _, k := range keys {
		f.log.Error("files: an index record doesn't decode; set aside", "key", string(k))
		_ = f.db.Update(func(tx *bolt.Tx) error {
			v := tx.Bucket(bucketFiles).Get(k)
			if v == nil {
				return nil
			}
			if err := tx.Bucket(bucketBad).Put(k, append([]byte(nil), v...)); err != nil {
				return err
			}
			_ = tx.Bucket(bucketPending).Delete(k)
			return tx.Bucket(bucketFiles).Delete(k)
		})
	}
}

// Run is the sweeper's loop (D16): a pass every quarter of release_grace,
// at least every 15 seconds and at most every minute, until ctx is done. A
// second Run is ErrAlreadyRunning.
func (f *Files) Run(ctx context.Context) error {
	if !f.running.CompareAndSwap(false, true) {
		return ErrAlreadyRunning
	}
	defer f.running.Store(false)
	for {
		if err := f.Sweep(ctx); err != nil && ctx.Err() == nil {
			f.log.Error("files: sweep failed", "error", err)
		}
		every := min(max(f.cfg.FilesReleaseGrace()/4, 15*time.Second), time.Minute)
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(every):
		}
	}
}

const listPage = 1000

// Reconcile (a command) settles what the index and the store disagree on.
// A blob with no record is asked of InUse: held, it comes back Kept; not,
// it is deleted. A Kept record that InUse no longer holds is Released (the
// record was deleted and the process died before Release). A Kept record
// whose blob is gone is logged. local's stale temp files are removed.
func (f *Files) Reconcile(ctx context.Context) error {
	var orphans []string
	if err := f.eachStored(ctx, func(k string, hasRecord bool) {
		if !hasRecord {
			orphans = append(orphans, k)
		}
	}); err != nil {
		return err
	}
	if len(orphans) > 0 {
		held, err := f.held(ctx, orphans)
		if err != nil {
			return ErrBackend.Wrap(err)
		}
		for _, k := range orphans {
			if held[k] {
				if err := f.restore(ctx, k, Kept, "reconcile"); err != nil {
					return err
				}
				continue
			}
			if err := f.store.Delete(ctx, k); err != nil {
				return ErrBackend.Wrap(err)
			}
			f.record(k, Deleted, "reconcile")
		}
	}
	var kept []string
	if err := f.Each(ctx, func(e Entry) error {
		if e.State == Kept {
			kept = append(kept, e.Key)
		}
		return nil
	}); err != nil {
		return ErrBackend.Wrap(err)
	}
	if f.inUse != nil && len(kept) > 0 {
		held, err := f.held(ctx, kept)
		if err != nil {
			return ErrBackend.Wrap(err)
		}
		var gone []string
		for _, k := range kept {
			if !held[k] {
				gone = append(gone, k)
			}
			if _, err := f.store.Stat(ctx, k); err != nil {
				f.log.Error("files: a kept file has no blob", "key", k, "error", err)
			}
		}
		if err := f.Release(ctx, gone); err != nil {
			return err
		}
	}
	if t, ok := f.store.(interface {
		RemoveTemp(before time.Time) (int, error)
	}); ok {
		if _, err := t.RemoveTemp(f.now().Add(-f.cfg.FilesPendingTTL())); err != nil {
			return err
		}
	}
	return nil
}

// Rebuild (a command), when the index file is lost, lists the store and
// brings back each blob the index lacks: Kept if InUse holds it, Pending
// otherwise, so the sweeper settles it. A blob whose store kept no private
// flag comes back private (A1); its type is sniffed and its SHA-256 computed
// when the store kept neither.
func (f *Files) Rebuild(ctx context.Context) error {
	var missing []string
	if err := f.eachStored(ctx, func(k string, hasRecord bool) {
		if !hasRecord {
			missing = append(missing, k)
		}
	}); err != nil {
		return err
	}
	held, err := f.held(ctx, missing)
	if err != nil {
		return ErrBackend.Wrap(err)
	}
	for _, k := range missing {
		to := Pending
		// Without InUse nothing would sweep a pending file, so it comes back
		// kept: the safe side, and it can't fill the pending caps.
		if held[k] || f.inUse == nil {
			to = Kept
		}
		if err := f.restore(ctx, k, to, "rebuild"); err != nil {
			return err
		}
	}
	return nil
}

// eachStored lists the store and says of each key whether the index has it.
func (f *Files) eachStored(ctx context.Context, fn func(key string, hasRecord bool)) error {
	after := ""
	for {
		keys, err := f.store.List(ctx, after, listPage)
		if err != nil {
			return ErrBackend.Wrap(err)
		}
		if len(keys) == 0 {
			return nil
		}
		if err := f.db.View(func(tx *bolt.Tx) error {
			b := tx.Bucket(bucketFiles)
			for _, k := range keys {
				fn(k, b.Get([]byte(k)) != nil)
			}
			return nil
		}); err != nil {
			return ErrBackend.Wrap(err)
		}
		after = keys[len(keys)-1]
	}
}

// restore writes a record for a blob from what the store kept.
func (f *Files) restore(ctx context.Context, key string, to State, cause string) error {
	m, err := f.store.Stat(ctx, key)
	if err != nil {
		return ErrBackend.Wrap(err)
	}
	r := record{Name: m.Name, ContentType: m.ContentType, Size: m.Size, SHA256: m.SHA256, Private: m.Private}
	if r.ContentType == "" || r.SHA256 == "" || r.Size < 0 {
		rc, err := f.store.OpenRange(ctx, key, 0, -1)
		if err != nil {
			return ErrBackend.Wrap(err)
		}
		h := sha256.New()
		var head bytes.Buffer
		n, err := io.Copy(io.MultiWriter(h, &limitWriter{&head, sniffLen}), rc)
		_ = rc.Close()
		if err != nil {
			return ErrBackend.Wrap(err)
		}
		r.Size, r.SHA256 = n, hex.EncodeToString(h.Sum(nil))
		if r.ContentType == "" {
			r.ContentType = mimetype.Detect(head.Bytes()).String()
		}
	}
	if r.Name == "" {
		r.Name = cleanName("", r.ContentType)
	}
	now := f.now()
	r.Created = now
	wrote := false
	if err := f.write(func(files, pending *bolt.Bucket) error {
		wrote = false
		if files.Get([]byte(key)) != nil {
			return nil
		}
		wrote = true
		return setState(files, pending, key, r, to, now)
	}); err != nil {
		return ErrBackend.Wrap(err)
	}
	if wrote {
		f.record(key, to, cause)
	}
	return nil
}

type limitWriter struct {
	w *bytes.Buffer
	n int
}

func (l *limitWriter) Write(p []byte) (int, error) {
	if room := l.n - l.w.Len(); room > 0 {
		l.w.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}

// Compact copies the index into dst, an empty bbolt file the app opened, to
// reclaim the pages deleted records freed, as messages' Compact does. The app
// then closes both, moves dst over the old file and calls New again.
func (f *Files) Compact(ctx context.Context, dst *bolt.DB) error {
	if dst == nil {
		return ErrBackend.Wrap(errString("files: Compact needs a destination"))
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := bolt.Compact(dst, f.db, 0); err != nil {
		return ErrBackend.Wrap(err)
	}
	return nil
}
