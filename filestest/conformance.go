package filestest

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"slices"
	"testing"

	"github.com/epistemer/files"
)

// TestStore is the conformance suite of a Store, run by local, s3 (against
// an S3-compatible service in CI) and Memory: keys such as "../x", "a", 31
// and 33 hex digits, ranges, atomicity, a missing key, listing.
func TestStore(t *testing.T, newStore func(t *testing.T) files.Store) {
	ctx := context.Background()
	data := []byte("0123456789abcdefghijklmnopqrstuvwxyz")

	t.Run("BadKeys", func(t *testing.T) {
		s := newStore(t)
		for _, k := range []string{"../x", "a", "", key()[:31], key() + "0", "../../" + key()[6:], "0123456789ABCDEF0123456789abcdef"} {
			if err := s.Put(ctx, k, bytes.NewReader(data), files.Meta{}); !errors.Is(err, files.ErrBadKey) {
				t.Errorf("Put(%q): %v, want ErrBadKey", k, err)
			}
			if _, err := s.OpenRange(ctx, k, 0, -1); !errors.Is(err, files.ErrBadKey) {
				t.Errorf("OpenRange(%q): %v", k, err)
			}
			if _, err := s.Stat(ctx, k); !errors.Is(err, files.ErrBadKey) {
				t.Errorf("Stat(%q): %v", k, err)
			}
			if err := s.Delete(ctx, k); !errors.Is(err, files.ErrBadKey) {
				t.Errorf("Delete(%q): %v", k, err)
			}
		}
	})

	t.Run("RoundTrip", func(t *testing.T) {
		s := newStore(t)
		k := key()
		if err := s.Put(ctx, k, bytes.NewReader(data), files.Meta{Name: "a.txt", ContentType: "text/plain", Size: -1}); err != nil {
			t.Fatal(err)
		}
		m, err := s.Stat(ctx, k)
		if err != nil {
			t.Fatal(err)
		}
		if m.Size != int64(len(data)) {
			t.Errorf("Stat size %d, want %d", m.Size, len(data))
		}
		if got := read(t, s, k, 0, -1); !bytes.Equal(got, data) {
			t.Errorf("whole read %q", got)
		}
		if err := s.Put(ctx, k, bytes.NewReader([]byte("new")), files.Meta{}); err != nil {
			t.Fatal(err)
		}
		if got := read(t, s, k, 0, -1); string(got) != "new" {
			t.Errorf("after overwrite %q", got)
		}
	})

	t.Run("PrivateFlag", func(t *testing.T) {
		// A store keeps the flag or reports true: never a false it wasn't given (A1).
		s := newStore(t)
		k := key()
		if err := s.Put(ctx, k, bytes.NewReader(data), files.Meta{Private: true}); err != nil {
			t.Fatal(err)
		}
		if m, err := s.Stat(ctx, k); err != nil || !m.Private {
			t.Errorf("Stat of a private blob: %+v, %v", m, err)
		}
	})

	t.Run("Ranges", func(t *testing.T) {
		s := newStore(t)
		k := key()
		if err := s.Put(ctx, k, bytes.NewReader(data), files.Meta{}); err != nil {
			t.Fatal(err)
		}
		n := int64(len(data))
		for _, r := range []struct{ off, n int64 }{{0, 1}, {2, 3}, {n - 1, 1}, {n - 1, -1}, {10, -1}, {0, n}, {5, 0}} {
			want := data[r.off:]
			if r.n >= 0 {
				want = want[:r.n]
			}
			if got := read(t, s, k, r.off, r.n); !bytes.Equal(got, want) {
				t.Errorf("range %d+%d: %q, want %q", r.off, r.n, got, want)
			}
		}
	})

	t.Run("Empty", func(t *testing.T) {
		// An empty file is stored, stats as size 0 and reads as nothing,
		// whole or from the start (Rebuild reads every orphan whole).
		s := newStore(t)
		k := key()
		if err := s.Put(ctx, k, bytes.NewReader(nil), files.Meta{}); err != nil {
			t.Fatal(err)
		}
		if m, err := s.Stat(ctx, k); err != nil || m.Size != 0 {
			t.Errorf("Stat of an empty blob: %+v, %v", m, err)
		}
		for _, n := range []int64{-1, 0} {
			if got := read(t, s, k, 0, n); len(got) != 0 {
				t.Errorf("read 0+%d of an empty blob: %q", n, got)
			}
		}
	})

	t.Run("Missing", func(t *testing.T) {
		s := newStore(t)
		k := key()
		if _, err := s.Stat(ctx, k); !errors.Is(err, files.ErrNotFound) {
			t.Errorf("Stat: %v", err)
		}
		if _, err := s.OpenRange(ctx, k, 0, -1); !errors.Is(err, files.ErrNotFound) {
			t.Errorf("OpenRange: %v", err)
		}
		if err := s.Delete(ctx, k); err != nil {
			t.Errorf("Delete of a missing key: %v", err)
		}
	})

	t.Run("Delete", func(t *testing.T) {
		s := newStore(t)
		k := key()
		if err := s.Put(ctx, k, bytes.NewReader(data), files.Meta{}); err != nil {
			t.Fatal(err)
		}
		if err := s.Delete(ctx, k); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Stat(ctx, k); !errors.Is(err, files.ErrNotFound) {
			t.Errorf("Stat after Delete: %v", err)
		}
	})

	t.Run("Atomic", func(t *testing.T) {
		s := newStore(t)
		k := key()
		bad := io.MultiReader(bytes.NewReader(data), failing{})
		if err := s.Put(ctx, k, bad, files.Meta{}); err == nil {
			t.Fatal("Put of a failing reader succeeded")
		}
		if _, err := s.Stat(ctx, k); !errors.Is(err, files.ErrNotFound) {
			t.Errorf("a failed Put left something: %v", err)
		}
		cctx, cancel := context.WithCancel(ctx)
		cancel()
		if err := s.Put(cctx, k, bytes.NewReader(data), files.Meta{}); err == nil {
			t.Fatal("Put with a done context succeeded")
		}
		if _, err := s.Stat(ctx, k); !errors.Is(err, files.ErrNotFound) {
			t.Errorf("a cancelled Put left something: %v", err)
		}
		if keys, err := s.List(ctx, "", 10); err != nil || len(keys) != 0 {
			t.Errorf("List after failed Puts: %v, %v", keys, err)
		}
	})

	t.Run("List", func(t *testing.T) {
		s := newStore(t)
		var want []string
		for i := 0; i < 7; i++ {
			k := key()
			want = append(want, k)
			if err := s.Put(ctx, k, bytes.NewReader([]byte{byte(i)}), files.Meta{}); err != nil {
				t.Fatal(err)
			}
		}
		slices.Sort(want)
		var got []string
		after := ""
		for {
			page, err := s.List(ctx, after, 3)
			if err != nil {
				t.Fatal(err)
			}
			if len(page) == 0 {
				break
			}
			if len(page) > 3 {
				t.Fatalf("page of %d", len(page))
			}
			got = append(got, page...)
			after = page[len(page)-1]
		}
		if !slices.Equal(got, want) {
			t.Errorf("List pages\n got %v\nwant %v", got, want)
		}
		if page, err := s.List(ctx, want[3], 100); err != nil || !slices.Equal(page, want[4:]) {
			t.Errorf("List after %s: %v, %v", want[3], page, err)
		}
	})
}

func read(t *testing.T, s files.Store, k string, off, n int64) []byte {
	t.Helper()
	rc, err := s.OpenRange(context.Background(), k, off, n)
	if err != nil {
		t.Fatalf("OpenRange(%d, %d): %v", off, n, err)
	}
	defer rc.Close()
	b, err := io.ReadAll(rc)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func key() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

type failing struct{}

func (failing) Read([]byte) (int, error) { return 0, fmt.Errorf("filestest: the reader failed") }
