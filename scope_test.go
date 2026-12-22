package files_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/epistemer/files"
	"github.com/epistemer/files/filestest"
	bolt "go.etcd.io/bbolt"
	"google.golang.org/protobuf/encoding/protowire"
)

// The kinds of scope the tests store files under: a toy shop's merchants
// and support tickets.
var (
	merchant = files.DeclareScopeKind("merchant")
	ticket   = files.DeclareScopeKind("ticket")
	catalog  = files.DeclareScopeKind("catalog")
)

func TestScopeKinds(t *testing.T) {
	if k, ok := files.LookupScopeKind("merchant"); !ok || k != merchant {
		t.Fatalf("LookupScopeKind(merchant) = %v, %v", k, ok)
	}
	if k, ok := files.LookupScopeKind("missing"); ok || !k.IsZero() {
		t.Fatalf("LookupScopeKind(missing) = %v, %v", k, ok)
	}
	names := []string{}
	for _, k := range files.ScopeKinds() {
		names = append(names, k.Name())
	}
	if !slices.IsSorted(names) || !slices.Contains(names, "catalog") || !slices.Contains(names, "ticket") {
		t.Fatalf("ScopeKinds() = %v", names)
	}
	s := merchant.Of("4")
	if s.Kind() != merchant || s.ID() != "4" || s.String() != "merchant:4" || s.IsZero() {
		t.Fatalf("merchant.Of(4) = %+v %q", s, s)
	}
	if s := catalog.All(); s.Kind() != catalog || s.String() != "catalog" || s.ID() != "" || s.IsZero() {
		t.Fatalf("catalog.All() = %+v %q", s, s)
	}
	b, err := json.Marshal(struct{ S files.Scope }{ticket.Of("a:b")})
	if err != nil || string(b) != `{"S":"ticket:a:b"}` {
		t.Fatalf("JSON = %s, %v", b, err)
	}
}

func TestDeclareScopeKindPanics(t *testing.T) {
	for _, name := range []string{"", "Merchant", "1st", "a:b", "a b", ".a", "_a", "-a", "caf\u00e9", strings.Repeat("a", 65), "merchant"} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("DeclareScopeKind(%q) didn't panic", name)
				}
			}()
			files.DeclareScopeKind(name)
		}()
	}
}

// A file keeps its scope through the store, an id with ':' in it included,
// and a file stored with no scope matches only the zero Scope.
func TestScopeRoundTrip(t *testing.T) {
	f := filestest.New(t)
	file := put(t, f, "a.png", png, files.WithScope(ticket.Of("7:b")))
	got, err := f.Stat(ctx, file.Key, files.RequireScope(ticket.Of("7:b")))
	if err != nil || got.Scope != ticket.Of("7:b") {
		t.Fatalf("Stat = %+v, %v", got.Scope, err)
	}
	if _, err := f.Stat(ctx, file.Key, files.RequireScope(ticket.Of("7"))); !errors.Is(err, files.ErrScope) {
		t.Fatalf("Stat as ticket 7: %v", err)
	}
	plain := put(t, f, "b.png", png)
	if got, err := f.Stat(ctx, plain.Key, files.RequireScope(files.Scope{})); err != nil || !got.Scope.IsZero() {
		t.Fatalf("Stat of an unscoped file = %+v, %v", got.Scope, err)
	}
	if _, err := f.Stat(ctx, plain.Key, files.RequireScope(catalog.All())); !errors.Is(err, files.ErrScope) {
		t.Fatalf("Stat of an unscoped file as catalog: %v", err)
	}
}

// Names at the edges of the rule are declared, at package level so the tests
// can run twice in one process.
var (
	oneByte   = files.DeclareScopeKind("a")
	fullNames = files.DeclareScopeKind("z" + strings.Repeat("9", 60) + "._-")
)

func TestDeclareScopeKindBounds(t *testing.T) {
	if n := len(fullNames.Name()); n != 64 {
		t.Fatalf("the longest name is %d bytes", n)
	}
	for _, k := range []files.ScopeKind{oneByte, fullNames} {
		if got, ok := files.LookupScopeKind(k.Name()); !ok || got != k {
			t.Errorf("LookupScopeKind(%q) = %v, %v", k.Name(), got, ok)
		}
	}
}

// refusals are the scopes an app gets by mistake: an id that is missing at
// run time, a kind looked up by a name nobody declared, and a kind read from
// an older file.
func refusals(t *testing.T) map[string]files.Scope {
	unknown, _ := files.LookupScopeKind("merchants")
	kindOf := func(text string) files.ScopeKind {
		f, file := storedWith(t, text)
		got, err := f.Stat(ctx, file.Key)
		if err != nil {
			t.Fatal(err)
		}
		return got.Scope.Kind()
	}
	legacy, invalid := kindOf("legacy:4"), kindOf("Tenant:4")
	return map[string]files.Scope{
		"a stored kind":        legacy.Of("5"),
		"a stored kind, all":   legacy.All(),
		"an invalid kind":      invalid.Of("5"),
		"an invalid kind, all": invalid.All(),
		"an empty id":          merchant.Of(""),
		"an unknown kind":      unknown.Of("4"),
		"an unknown kind, all": unknown.All(),
		"nothing at all":       unknown.Of(""),
	}
}

// calls makes every call that takes a scope with s, on file.
func calls(t *testing.T, f *files.Files, file files.File, s files.Scope) map[string]error {
	t.Helper()
	out := map[string]error{}
	rc, _, err := f.Open(ctx, file.Key, files.RequireScope(s))
	if err == nil {
		_ = rc.Close()
	}
	out["Open"] = err
	_, out["Stat"] = f.Stat(ctx, file.Key, files.RequireScope(s))
	_, out["Link"] = f.Link(ctx, file.Key, "staff:1", files.LinkScope(s))
	out["Serve"] = f.Serve(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil), file.Key, files.ServeScope(s))
	l, err := f.Link(ctx, file.Key, "staff:1")
	if err != nil {
		t.Fatal(err)
	}
	out["ServeLink"] = f.ServeLink(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil), l.Token, "staff:1", files.ServeScope(s))
	out["Claim"] = f.Claim(ctx, []string{file.Key}, files.RequireScope(s))
	out["Release"] = f.Release(ctx, []string{file.Key}, files.RequireScope(s))
	return out
}

// before makes every call but ServeLink, which first needs a link, with s on
// a key that may name no file.
func before(f *files.Files, key string, s files.Scope) map[string]error {
	_, _, open := f.Open(ctx, key, files.RequireScope(s))
	_, stat := f.Stat(ctx, key, files.RequireScope(s))
	_, link := f.Link(ctx, key, "staff:1", files.LinkScope(s))
	return map[string]error{
		"Open": open, "Stat": stat, "Link": link,
		"Serve":   f.Serve(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil), key, files.ServeScope(s)),
		"Claim":   f.Claim(ctx, []string{key}, files.RequireScope(s)),
		"Release": f.Release(ctx, []string{key}, files.RequireScope(s)),
	}
}

// A refused scope isn't the zero Scope, stores nothing and reaches no file:
// not an unscoped one, not the kind's own, not one stored with the same
// mistake.
func TestRefusedScopes(t *testing.T) {
	for name, s := range refusals(t) {
		f := filestest.New(t)
		if s.IsZero() || s == (files.Scope{}) || s == merchant.All() {
			t.Errorf("%s: %q passes for another scope", name, s)
		}
		if !s.Kind().IsZero() || s.ID() != "" || !strings.HasPrefix(s.String(), "refused scope ") {
			t.Errorf("%s: kind %q, id %q, text %q", name, s.Kind(), s.ID(), s)
		}
		if b, err := json.Marshal(s); err == nil {
			t.Errorf("%s: encoded as %s", name, b)
		}
		if _, err := f.Put(ctx, "a.png", strings.NewReader(string(png)), files.WithScope(s)); !errors.Is(err, files.ErrBadScope) {
			t.Errorf("%s: Put: %v", name, err)
		}
		if err := f.Each(ctx, func(e files.Entry) error { return errors.New(e.Key) }); err != nil {
			t.Errorf("%s: Put kept a record: %v", name, err)
		}
		for what, file := range map[string]files.File{
			"unscoped":       put(t, f, "a.png", png),
			"merchant 4":     put(t, f, "b.png", png, files.WithScope(merchant.Of("4"))),
			"every merchant": put(t, f, "c.png", png, files.WithScope(merchant.All())),
		} {
			for call, err := range calls(t, f, file, s) {
				want := files.ErrBadScope
				if call == "ServeLink" { // it never says what is wrong
					want = files.ErrLink
				}
				if !errors.Is(err, want) {
					t.Errorf("%s: %s of a file of %s: %v, want %v", name, call, what, err, want)
				}
			}
			if got := state(t, f, file.Key); got != files.Pending {
				t.Errorf("%s: the file of %s is %v after the refused calls", name, what, got)
			}
		}
		// Every call gives that answer before it looks for the file, so it
		// says nothing of a key nobody stored, one that isn't a key, or a
		// private file.
		private := put(t, f, "d.png", png, files.Private())
		for what, key := range map[string]string{
			"missing": strings.Repeat("0", files.KeyLen), "not a key": "../x", "private": private.Key,
		} {
			for call, err := range before(f, key, s) {
				if !errors.Is(err, files.ErrBadScope) {
					t.Errorf("%s: %s of a key that is %s: %v", name, call, what, err)
				}
			}
		}
		// With no keys at all, too.
		if err := f.Claim(ctx, nil, files.RequireScope(s)); !errors.Is(err, files.ErrBadScope) {
			t.Errorf("%s: Claim of no keys: %v", name, err)
		}
		if err := f.Release(ctx, nil, files.RequireScope(s)); !errors.Is(err, files.ErrBadScope) {
			t.Errorf("%s: Release of no keys: %v", name, err)
		}
	}
}

// A scope made from an older file's kind doesn't reach even a file stored
// with exactly that text; only the scope read from the file does.
func TestRefusedScopesMissTheirOwnText(t *testing.T) {
	for text, scope := range map[string]func(files.ScopeKind) files.Scope{
		"legacy:5": func(k files.ScopeKind) files.Scope { return k.Of("5") },
		"legacy":   files.ScopeKind.All,
		"Tenant:5": func(k files.ScopeKind) files.Scope { return k.Of("5") },
		"Tenant":   files.ScopeKind.All,
	} {
		f, file := storedWith(t, text)
		got, err := f.Stat(ctx, file.Key)
		if err != nil {
			t.Fatal(err)
		}
		s := scope(got.Scope.Kind())
		if s == got.Scope {
			t.Errorf("%q: the scope made from the kind equals the stored one", text)
		}
		for call, err := range calls(t, f, got, s) {
			want := files.ErrBadScope
			if call == "ServeLink" {
				want = files.ErrLink
			}
			if !errors.Is(err, want) {
				t.Errorf("%q: %s: %v, want %v", text, call, err, want)
			}
		}
		if _, err := f.Stat(ctx, file.Key, files.RequireScope(got.Scope)); err != nil {
			t.Errorf("%q: the stored scope: %v", text, err)
		}
	}
}

// Each scope matches its own files and no others, in every call: the zero
// Scope only unscoped files, All only the kind's own, never an id's.
func TestScopesMatchOnlyTheirOwn(t *testing.T) {
	scopes := map[string]files.Scope{
		"none": {}, "merchant 4": merchant.Of("4"), "merchant 5": merchant.Of("5"),
		"every merchant": merchant.All(), "ticket 4": ticket.Of("4"),
	}
	f := filestest.New(t)
	for stored, s := range scopes {
		for asked, want := range scopes {
			file := put(t, f, "a.png", png, files.WithScope(s))
			for call, err := range calls(t, f, file, want) {
				refused := files.ErrScope
				if call == "ServeLink" {
					refused = files.ErrLink
				}
				if stored == asked && err != nil || stored != asked && !errors.Is(err, refused) {
					t.Errorf("%s of a file of %s as %s: %v", call, stored, asked, err)
				}
			}
		}
	}
}

// storedWith returns Files holding one file whose record keeps scope as
// text, as v0.1, where a scope was any string, could write it.
func storedWith(t *testing.T, scope string) (*files.Files, files.File) {
	t.Helper()
	db, err := bolt.Open(filepath.Join(t.TempDir(), "index.db"), 0o600, &bolt.Options{Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	f, err := files.New(filestest.NewMemory(), db, filestest.DefaultConfig(), nil, files.WithoutInUse())
	if err != nil {
		t.Fatal(err)
	}
	file := put(t, f, "a.png", png)
	if err := db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("files"))
		rec := slices.Clone(b.Get([]byte(file.Key)))
		rec = protowire.AppendTag(rec, 6, protowire.BytesType) // record's Scope
		return b.Put([]byte(file.Key), protowire.AppendString(rec, scope))
	}); err != nil {
		t.Fatal(err)
	}
	return f, file
}

// A scope stored by v0.1 reads back as the exact text it was, whatever the
// text, and the scope read back still reaches its file. No scope Of or All
// makes reaches one it didn't write, and Put never stores an old one again.
func TestStoredScopes(t *testing.T) {
	for _, c := range []struct {
		text, kind, id string
		made           files.Scope // what a declared kind makes of the same text, if anything
		storable       bool
	}{
		{"merchant:4", "merchant", "4", merchant.Of("4"), true},
		{"ticket:a:b", "ticket", "a:b", ticket.Of("a:b"), true},
		{"catalog", "catalog", "", catalog.All(), true},
		{"merchant:", "merchant", "", merchant.Of(""), false}, // v0.1's "merchant:" + ""
		{"legacy:4", "legacy", "4", files.Scope{}, false},     // a kind nobody declares now
		{"legacy", "legacy", "", files.Scope{}, false},
		{"Tenant:4", "Tenant", "4", files.Scope{}, false}, // a kind nobody can declare
		{"12345", "12345", "", files.Scope{}, false},
		{":foo", "", "foo", files.Scope{}, false},
		{":", "", "", files.Scope{}, false},
	} {
		f, file := storedWith(t, c.text)
		got, err := f.Stat(ctx, file.Key)
		if err != nil {
			t.Fatal(err)
		}
		s := got.Scope
		if s.IsZero() || s.String() != c.text || s.Kind().Name() != c.kind || s.ID() != c.id {
			t.Errorf("%q read back as %q: kind %q, id %q, zero %v", c.text, s, s.Kind(), s.ID(), s.IsZero())
		}
		if b, err := json.Marshal(s); err != nil || string(b) != strconv.Quote(c.text) {
			t.Errorf("%q encodes as %s, %v", c.text, b, err)
		}
		if (s == c.made) != c.storable {
			t.Errorf("%q == %q is %v", s, c.made, s == c.made)
		}
		if _, err := f.Stat(ctx, file.Key, files.RequireScope(files.Scope{})); !errors.Is(err, files.ErrScope) {
			t.Errorf("a file of %q as an unscoped one: %v", c.text, err)
		}
		for call, err := range calls(t, f, file, s) {
			if err != nil {
				t.Errorf("%s with the scope read back from %q: %v", call, c.text, err)
			}
		}
		_, err = f.Put(ctx, "copy.png", strings.NewReader(string(png)), files.WithScope(s))
		if c.storable && err != nil || !c.storable && !errors.Is(err, files.ErrBadScope) {
			t.Errorf("Put under the scope read back from %q: %v", c.text, err)
		}
	}
}

// Kinds are looked up while others are declared (run with -race).
var declared int

func TestScopeKindsConcurrently(t *testing.T) {
	declared++ // a name of its own for each run of the test
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			name := "concurrent." + strconv.Itoa(declared) + "." + strconv.Itoa(i)
			k := files.DeclareScopeKind(name)
			for range 50 {
				if got, ok := files.LookupScopeKind(name); !ok || got != k {
					t.Errorf("LookupScopeKind(%q) = %v, %v", name, got, ok)
				}
				if !slices.Contains(files.ScopeKinds(), k) || k.Of("4").IsZero() {
					t.Errorf("ScopeKinds() lacks %v", k)
				}
			}
		})
	}
	wg.Wait()
}
