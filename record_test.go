package files

import (
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protowire"
)

func TestRecordRoundTrip(t *testing.T) {
	at := time.Date(2026, 12, 11, 10, 0, 0, 5, time.UTC)
	r := record{State: Releasing, StateAt: at, Size: 7, ContentType: "image/png", Name: "a.png",
		Scope: "merchant:4", SHA256: "ab", Created: at, Private: true}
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
