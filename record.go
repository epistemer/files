package files

import (
	"time"

	"google.golang.org/protobuf/encoding/protowire"
)

// State is where a file stands in the index.
type State uint8

const (
	Pending   State = 1 // stored, no committed record holds it yet
	Kept      State = 2 // a committed record holds it
	Releasing State = 3 // being deleted: the blob goes, then the record
	Deleted   State = 4 // in Events only: the blob and the record are gone
)

func (s State) String() string {
	switch s {
	case Pending:
		return "pending"
	case Kept:
		return "kept"
	case Releasing:
		return "releasing"
	case Deleted:
		return "deleted"
	}
	return "unknown"
}

// record is a file's index entry, protobuf on the wire (interface.md §5.2).
// Field numbers are fixed forever.
type record struct {
	State       State     // 1
	StateAt     time.Time // 2, Unix nanoseconds
	Size        int64     // 3
	ContentType string    // 4
	Name        string    // 5
	Scope       string    // 6
	SHA256      string    // 7, hex; "" until the blob is stored
	Created     time.Time // 8, Unix nanoseconds
	Private     bool      // 9 (A1)
	Uploader    string    // 10 (A9), as Scope; "" once it isn't pending
}

func (r record) filled() bool { return r.SHA256 != "" }

func (r record) file(key string) File {
	return File{Key: key, Name: r.Name, ContentType: r.ContentType, Size: r.Size,
		SHA256: r.SHA256, Scope: Scope{text: r.Scope}, Private: r.Private, Created: r.Created}
}

func (r record) marshal() []byte {
	var b []byte
	b = protowire.AppendTag(b, 1, protowire.VarintType)
	b = protowire.AppendVarint(b, uint64(r.State))
	b = protowire.AppendTag(b, 2, protowire.VarintType)
	b = protowire.AppendVarint(b, uint64(r.StateAt.UnixNano()))
	if r.Size != 0 {
		b = protowire.AppendTag(b, 3, protowire.VarintType)
		b = protowire.AppendVarint(b, uint64(r.Size))
	}
	for _, f := range []struct {
		n protowire.Number
		v string
	}{{4, r.ContentType}, {5, r.Name}, {6, r.Scope}, {7, r.SHA256}} {
		if f.v != "" {
			b = protowire.AppendTag(b, f.n, protowire.BytesType)
			b = protowire.AppendString(b, f.v)
		}
	}
	b = protowire.AppendTag(b, 8, protowire.VarintType)
	b = protowire.AppendVarint(b, uint64(r.Created.UnixNano()))
	if r.Private {
		b = protowire.AppendTag(b, 9, protowire.VarintType)
		b = protowire.AppendVarint(b, 1)
	}
	if r.Uploader != "" {
		b = protowire.AppendTag(b, 10, protowire.BytesType)
		b = protowire.AppendString(b, r.Uploader)
	}
	return b
}

func unmarshal(b []byte) (record, error) {
	var r record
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
				r.StateAt = time.Unix(0, int64(v)).UTC()
			case 3:
				r.Size = int64(v)
			case 8:
				r.Created = time.Unix(0, int64(v)).UTC()
			case 9:
				r.Private = v != 0
			}
		case protowire.BytesType:
			v, n := protowire.ConsumeBytes(b)
			if n < 0 {
				return r, protowire.ParseError(n)
			}
			b = b[n:]
			switch num {
			case 4:
				r.ContentType = string(v)
			case 5:
				r.Name = string(v)
			case 6:
				r.Scope = string(v)
			case 7:
				r.SHA256 = string(v)
			case 10:
				r.Uploader = string(v)
			}
		default:
			n := protowire.ConsumeFieldValue(num, typ, b)
			if n < 0 {
				return r, protowire.ParseError(n)
			}
			b = b[n:]
		}
	}
	if r.State < Pending || r.State > Releasing {
		return r, errString("files: record has no valid state")
	}
	return r, nil
}

type errString string

func (e errString) Error() string { return string(e) }
