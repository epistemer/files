package local_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/epistemer/files"
	"github.com/epistemer/files/filestest"
	"github.com/epistemer/files/local"
)

type dir string

func (d dir) FilesLocalDir() string { return string(d) }

func newStore(t *testing.T) (*local.Store, string) {
	d := t.TempDir()
	s, err := local.New(dir(d))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, d
}

func TestConformance(t *testing.T) {
	filestest.TestStore(t, func(t *testing.T) files.Store { s, _ := newStore(t); return s })
}

func TestLayout(t *testing.T) {
	s, d := newStore(t)
	k := "abcdef0123456789abcdef0123456789"
	if err := s.Put(context.Background(), k, strings.NewReader("x"), files.Meta{}); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(filepath.Join(d, "ab", "cd", k))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Size() != 1 {
		t.Fatalf("size %d", fi.Size())
	}
	ents, _ := os.ReadDir(filepath.Join(d, "ab", "cd"))
	if len(ents) != 1 {
		t.Fatalf("temp files left: %v", ents)
	}
}

func TestRemoveTemp(t *testing.T) {
	_, d := newStore(t)
	shard := filepath.Join(d, "ab", "cd")
	if err := os.MkdirAll(shard, 0o750); err != nil {
		t.Fatal(err)
	}
	old, fresh := filepath.Join(shard, ".tmp-old"), filepath.Join(shard, ".tmp-fresh")
	for _, p := range []string{old, fresh} {
		if err := os.WriteFile(p, []byte("x"), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	past := time.Now().Add(-time.Hour)
	if err := os.Chtimes(old, past, past); err != nil {
		t.Fatal(err)
	}
	s, err := local.New(dir(d)) // New removes stale temps
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Errorf("stale temp kept: %v", err)
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Errorf("fresh temp removed: %v", err)
	}
	if n, err := s.RemoveTemp(time.Now().Add(time.Minute)); err != nil || n != 1 {
		t.Errorf("RemoveTemp: %d, %v", n, err)
	}
	if keys, err := s.List(context.Background(), "", 10); err != nil || len(keys) != 0 {
		t.Errorf("List sees temps: %v, %v", keys, err)
	}
}

func TestNoEscape(t *testing.T) {
	// A symlink inside the directory can't take a key outside it (os.OpenRoot).
	s, d := newStore(t)
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(d, "ab")); err != nil {
		t.Skip("no symlinks here:", err)
	}
	k := "abcdef0123456789abcdef0123456789"
	if err := s.Put(context.Background(), k, bytes.NewReader([]byte("x")), files.Meta{}); err == nil {
		t.Fatal("Put followed a symlink out of the directory")
	}
	if ents, _ := os.ReadDir(outside); len(ents) != 0 {
		t.Fatalf("wrote outside: %v", ents)
	}
}
