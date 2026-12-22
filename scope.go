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
// merchant 4 (ScopeKind.Of), or a kind as a whole (ScopeKind.All). The zero
// Scope is no scope.
type Scope struct {
	text    string // exactly as the store keeps it
	refused bool   // from Of with no id or the zero kind: ErrBadScope wherever it is used
}

var scopeKinds struct {
	mu sync.RWMutex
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
	scopeKinds.mu.RLock()
	out := make([]ScopeKind, 0, len(scopeKinds.m))
	for n := range scopeKinds.m {
		out = append(out, ScopeKind{n})
	}
	scopeKinds.mu.RUnlock()
	slices.SortFunc(out, func(a, b ScopeKind) int { return strings.Compare(a.name, b.name) })
	return out
}

// LookupScopeKind returns the declared kind with that name, or the zero
// ScopeKind and false for a name not declared in this process.
func LookupScopeKind(name string) (ScopeKind, bool) {
	scopeKinds.mu.RLock()
	defer scopeKinds.mu.RUnlock()
	if !scopeKinds.m[name] {
		return ScopeKind{}, false
	}
	return ScopeKind{name}, true
}

// Of is the scope of this kind with that id. It refuses an empty id, and any
// id of a kind this process doesn't declare: the zero ScopeKind
// (LookupScopeKind's for an unknown name), or one read from an older file's
// Scope.Kind. The Scope it then returns matches no file, and every call given
// it fails with ErrBadScope. An id is often read at run time, from a URL or the signed-in
// user, and one that is missing must not reach another caller's files. For
// the kind as a whole, call All.
func (k ScopeKind) Of(id string) Scope {
	return Scope{text: k.name + ":" + id, refused: !k.declared() || id == ""}
}

// All is the scope of the kind as a whole: for a kind with one scope only,
// such as a catalog, or a file that belongs to every one of the kind. It is
// a scope of its own, not a wildcard: it doesn't match the files of
// Of("4"), nor does Of("4") match its files. It refuses a kind Of refuses.
func (k ScopeKind) All() Scope { return Scope{text: k.name, refused: !k.declared()} }

func (k ScopeKind) declared() bool {
	_, ok := LookupScopeKind(k.name)
	return ok
}

// Name is the kind's name as the store keeps it.
func (k ScopeKind) Name() string { return k.name }

func (k ScopeKind) String() string { return k.name }

// IsZero reports whether k is the zero ScopeKind.
func (k ScopeKind) IsZero() bool { return k.name == "" }

// Kind is the scope's kind. A File read from the store can hold a kind this
// process doesn't declare (one an older release wrote, say); Kind still
// gives its name, and its Of and All are refused. A refused scope has the
// zero ScopeKind.
func (s Scope) Kind() ScopeKind {
	if s.refused {
		return ScopeKind{}
	}
	kind, _, _ := strings.Cut(s.text, ":")
	return ScopeKind{kind}
}

// ID is the scope's id within its kind; "" if it has none or is refused.
func (s Scope) ID() string {
	if s.refused {
		return ""
	}
	_, id, _ := strings.Cut(s.text, ":")
	return id
}

// IsZero reports whether s is the zero Scope: no scope. A scope Of or All
// refused isn't zero.
func (s Scope) IsZero() bool { return s == Scope{} }

// String is the scope as the store keeps it: "kind:id", or "kind" for the
// kind as a whole, or "" for no scope. A refused scope, which the store
// never keeps, reads "refused scope" and what was asked for.
func (s Scope) String() string {
	if s.refused {
		return fmt.Sprintf("refused scope %q", s.text)
	}
	return s.text
}

// MarshalText gives String, so a File encodes to JSON as before; a refused
// scope is ErrBadScope. There is no UnmarshalText: a scope from outside the
// app's code is made with a declared kind's Of.
func (s Scope) MarshalText() ([]byte, error) {
	if s.refused {
		return nil, ErrBadScope
	}
	return []byte(s.text), nil
}

// storable reports whether Put may store s: no scope, or what a declared
// kind's Of or All gives. A scope read back from an older file can be
// neither, so copying one never spreads it.
func (s Scope) storable() bool {
	if s.IsZero() {
		return true
	}
	if s.refused {
		return false
	}
	k := s.Kind() // Of and All refuse one that isn't declared
	return s == k.All() || s == k.Of(s.ID())
}

// scopeCheck is what RequireScope, ServeScope and LinkScope ask of a file.
type scopeCheck struct {
	want Scope
	set  bool
}

func requireScope(s Scope) scopeCheck { return scopeCheck{want: s, set: true} }

// err is ErrBadScope for a refused scope. A call returns it before it looks
// for the file, so it says nothing of whether there is one.
func (c scopeCheck) err() error {
	if c.set && c.want.refused {
		return ErrBadScope
	}
	return nil
}

func (c scopeCheck) check(r record) error {
	if err := c.err(); err != nil {
		return err
	}
	if c.set && r.Scope != c.want.text {
		return ErrScope
	}
	return nil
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
