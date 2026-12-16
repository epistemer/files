package files_test

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/epistemer/files"
	"github.com/epistemer/files/filestest"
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
	if s := catalog.Of(""); s.String() != "catalog" || s.ID() != "" {
		t.Fatalf("catalog.Of(\"\") = %q", s)
	}
	if s := (files.ScopeKind{}).Of("4"); !s.IsZero() || s.String() != "" {
		t.Fatalf("zero kind's Of = %q", s)
	}
	b, err := json.Marshal(struct{ S files.Scope }{ticket.Of("a:b")})
	if err != nil || string(b) != `{"S":"ticket:a:b"}` {
		t.Fatalf("JSON = %s, %v", b, err)
	}
}

func TestDeclareScopeKindPanics(t *testing.T) {
	for _, name := range []string{"", "Merchant", "1st", "a:b", "a b", string(make([]byte, 65)), "merchant"} {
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
	if _, err := f.Stat(ctx, plain.Key, files.RequireScope(catalog.Of(""))); !errors.Is(err, files.ErrScope) {
		t.Fatalf("Stat of an unscoped file as catalog: %v", err)
	}
}
