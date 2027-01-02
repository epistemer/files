package files

import (
	"bytes"
	"path/filepath"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"
	"google.golang.org/protobuf/encoding/protowire"
)

func TestRecordRoundTrip(t *testing.T) {
	at := time.Date(2026, 12, 11, 10, 0, 0, 5, time.UTC)
	r := record{State: Releasing, StateAt: at, Size: 7, ContentType: "image/png", Name: "a.png",
		Scope: "merchant:4", SHA256: "ab", Created: at, Private: true, Uploader: "customer:9"}
	b := r.marshal()
	b = protowire.AppendTag(b, 99, protowire.BytesType) // a field from a later version
	b = protowire.AppendBytes(b, []byte("later"))
	got, err := unmarshal(b)
	if err != nil || got != r {
		t.Fatalf("got %+v, %v", got, err)
	}
	for _, bad := range [][]byte{nil, {0xff}, (record{State: 9}).marshal()} {
		if _, err := unmarshal(bad); err == nil {
			t.Fatalf("%x decoded", bad)
		}
	}
	for s, want := range map[State]string{Pending: "pending", Kept: "kept", Releasing: "releasing", Deleted: "deleted"} {
		if s.String() != want {
			t.Fatalf("%d is %q", s, s.String())
		}
	}
}

// A record from before uploaders were kept reads as it did, and one that isn't
// pending any more is written without its uploader, byte for byte as before.
func TestRecordWithoutUploader(t *testing.T) {
	at := time.Date(2026, 12, 11, 10, 0, 0, 5, time.UTC)
	old := record{State: Pending, StateAt: at, Size: 7, Name: "a.png", SHA256: "ab", Created: at}
	got, err := unmarshal(old.marshal())
	if err != nil || got != old || got.Uploader != "" {
		t.Fatalf("got %+v, %v", got, err)
	}
	db, err := bolt.Open(filepath.Join(t.TempDir(), "index.db"), 0o600, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Update(func(tx *bolt.Tx) error {
		files, _ := tx.CreateBucket(bucketFiles)
		pending, _ := tx.CreateBucket(bucketPending)
		with := old
		with.Uploader = "customer:9"
		if err := setState(files, pending, "k", with, Pending, at); err != nil {
			return err
		}
		if r, err := unmarshal(files.Get([]byte("k"))); err != nil || r.Uploader != "customer:9" {
			t.Errorf("pending: %+v, %v", r, err)
		}
		if err := setState(files, pending, "k", with, Kept, at); err != nil {
			return err
		}
		old.State = Kept
		if !bytes.Equal(files.Get([]byte("k")), old.marshal()) {
			t.Error("a kept record isn't as it was before uploaders")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
