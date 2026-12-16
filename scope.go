package files

import (
	"fmt"
	"slices"
	"strings"
	"sync"
)

// ScopeKind is a kind of scope, such as "merchant" or "ticket": what a file
// belongs to (D19). An app declares each kind once, as a package-level
// variable, and makes a file's scope with Of, so a misspelled kind is a
// compile error rather than a file no RequireScope matches:
//
//	var MerchantFiles = files.DeclareScopeKind("merchant")
//
//	f.Put(ctx, name, r, files.WithScope(MerchantFiles.Of(merchantID)))
type ScopeKind struct{ name string }

// Scope is a file's scope: a declared kind and an id within it, such as
// merchant 4. The zero Scope is no scope.
type Scope struct {
	kind string
	id   string
}

var scopeKinds struct {
	mu sync.Mutex
	m  map[string]bool
}

// DeclareScopeKind declares a kind of scope and returns it. A name is 1 to
// 64 bytes of lower-case letters, digits and the separators . _ -, starting
// with a letter. It panics on a name that isn't, or on a name already
// declared: both are mistakes in the app's code, found when it starts.
func DeclareScopeKind(name string) ScopeKind {
	if err := validKind(name); err != nil {
		panic(fmt.Sprintf("files: DeclareScopeKind(%q): %v", name, err))
	}
	scopeKinds.mu.Lock()
	defer scopeKinds.mu.Unlock()
	if scopeKinds.m[name] {
		panic(fmt.Sprintf("files: scope kind %q is declared twice", name))
	}
	if scopeKinds.m == nil {
		scopeKinds.m = map[string]bool{}
	}
	scopeKinds.m[name] = true
	return ScopeKind{name}
}

// ScopeKinds returns every declared kind of scope, sorted by name.
func ScopeKinds() []ScopeKind {
	scopeKinds.mu.Lock()
	defer scopeKinds.mu.Unlock()
	names := make([]string, 0, len(scopeKinds.m))
	for n := range scopeKinds.m {
		names = append(names, n)
	}
	slices.Sort(names)
	out := make([]ScopeKind, len(names))
	for i, n := range names {
		out[i] = ScopeKind{n}
	}
	return out
}

// LookupScopeKind returns the declared kind with that name, or the zero
// ScopeKind and false for a name not declared in this process.
func LookupScopeKind(name string) (ScopeKind, bool) {
	scopeKinds.mu.Lock()
	defer scopeKinds.mu.Unlock()
	if !scopeKinds.m[name] {
		return ScopeKind{}, false
	}
	return ScopeKind{name}, true
}

// Of is the scope of this kind with that id. A kind with one scope only, or
// a file that belongs to the kind as a whole, passes "". The zero
// ScopeKind's Of is the zero Scope.
func (k ScopeKind) Of(id string) Scope {
	if k.name == "" {
		return Scope{}
	}
	return Scope{kind: k.name, id: id}
}

// Name is the kind's name as the store keeps it.
func (k ScopeKind) Name() string { return k.name }

func (k ScopeKind) String() string { return k.name }

// IsZero reports whether k is the zero ScopeKind.
func (k ScopeKind) IsZero() bool { return k.name == "" }

// Kind is the scope's kind. A File read from the store can hold a kind this
// process doesn't declare (one an older release wrote, say); Kind still
// gives its name.
func (s Scope) Kind() ScopeKind { return ScopeKind{s.kind} }

// ID is the scope's id within its kind; "" if it has none.
func (s Scope) ID() string { return s.id }

// IsZero reports whether s is the zero Scope: no scope.
func (s Scope) IsZero() bool { return s.kind == "" }

// String is the scope as the store keeps it: "kind:id", or "kind" without
// an id, or "" for no scope.
func (s Scope) String() string {
	if s.id == "" {
		return s.kind
	}
	return s.kind + ":" + s.id
}

// MarshalText gives String, so a File encodes to JSON as before. There is
// no UnmarshalText: a scope from outside the app's code is made with a
// declared kind's Of.
func (s Scope) MarshalText() ([]byte, error) { return []byte(s.String()), nil }

// parseScope reads a scope as the store keeps it.
func parseScope(text string) Scope {
	kind, id, _ := strings.Cut(text, ":")
	return Scope{kind: kind, id: id}
}

func validKind(s string) error {
	if len(s) == 0 || len(s) > 64 {
		return fmt.Errorf("%d bytes, want 1 to 64", len(s))
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z':
		case i > 0 && (c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-'):
		default:
			return fmt.Errorf("byte %d is %q; want a-z first, then a-z, 0-9, . _ -", i, c)
		}
	}
	return nil
}
