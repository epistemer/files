package files

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"net/http"
	"time"
)

// minSecret is the shortest link secret files takes (A1).
const minSecret = 32

// linkSecrets reads the link secret and the previous one at each call, so a
// rotation needs no restart. A short secret is refused as if unset; a short
// previous one is dropped. Both are logged without their value.
func (f *Files) linkSecrets() (cur, prev []byte, err error) {
	s := f.cfg.FilesLinkSecret()
	if !s.IsSet() || len(s.Bytes()) < minSecret {
		if s.IsSet() {
			f.log.Error("files: link_secret is shorter than 32 bytes; private files are refused")
		}
		return nil, nil, ErrLinkSecret
	}
	cur = s.Bytes()
	if p := f.cfg.FilesLinkSecretPrevious(); p.IsSet() {
		if len(p.Bytes()) >= minSecret {
			prev = p.Bytes()
		} else {
			f.log.Error("files: link_secret_previous is shorter than 32 bytes; it is ignored")
		}
	}
	return cur, prev, nil
}

// Link is a signed address part for one file and one subject (§6.1).
type Link struct {
	Token   string    // unpadded base64url, 87 characters
	ID      string    // 16 hex digits, random per link
	Expires time.Time // whole seconds, UTC
}

// LinkOption changes Link.
type LinkOption func(*linkOptions)

type linkOptions struct {
	validFor time.Duration
	scope    scopeCheck
}

// ValidFor makes a link expire sooner than link_ttl; a longer one is cut to
// it, and d <= 0 means link_ttl.
func ValidFor(d time.Duration) LinkOption { return func(o *linkOptions) { o.validFor = d } }

// LinkScope is RequireScope for Link.
func LinkScope(s Scope) LinkOption {
	return func(o *linkOptions) { o.scope = requireScope(s) }
}

const (
	linkVersion = 1
	linkPayload = 1 + 16 + 8 + 8
	linkBytes   = linkPayload + sha256.Size
	linkContext = "files.link.v1"
	maxLinkTTL  = time.Hour
	defLinkTTL  = 5 * time.Minute
)

var linkEncoding = base64.RawURLEncoding.Strict()

// Link makes a link to the file at key for subject, the one who will open
// it. It reads the index only, so an app may call it inside its own
// transaction; the record of the opening is the app's.
func (f *Files) Link(_ context.Context, key, subject string, opts ...LinkOption) (Link, error) {
	var o linkOptions
	for _, fn := range opts {
		fn(&o)
	}
	if subject == "" {
		return Link{}, ErrBadSubject
	}
	if err := o.scope.err(); err != nil {
		return Link{}, err
	}
	cur, _, err := f.linkSecrets()
	if err != nil {
		return Link{}, err
	}
	rec, err := f.servable(key)
	if err != nil {
		return Link{}, err
	}
	if err := o.scope.check(rec); err != nil {
		return Link{}, err
	}
	ttl := f.cfg.FilesLinkTTL()
	if ttl <= 0 {
		ttl = defLinkTTL
	}
	ttl = min(ttl, maxLinkTTL)
	if o.validFor > 0 && o.validFor < ttl {
		ttl = o.validFor
	}
	// Whole seconds, rounded up, so a link never expires before its ttl.
	exp := f.now().Add(ttl)
	if t := exp.Truncate(time.Second); !t.Equal(exp) {
		exp = t.Add(time.Second)
	}
	p := make([]byte, linkPayload, linkBytes)
	p[0] = linkVersion
	if _, err := hex.Decode(p[1:17], []byte(key)); err != nil {
		return Link{}, ErrBadKey
	}
	if _, err := rand.Read(p[17:25]); err != nil {
		return Link{}, ErrBackend.Wrap(err)
	}
	binary.BigEndian.PutUint64(p[25:33], uint64(exp.Unix()))
	tok := linkMAC(cur, p, subject)
	return Link{Token: linkEncoding.EncodeToString(append(p, tok...)), ID: hex.EncodeToString(p[17:25]), Expires: exp}, nil
}

func linkMAC(secret, payload []byte, subject string) []byte {
	m := hmac.New(sha256.New, secret)
	m.Write([]byte(linkContext))
	m.Write(payload)
	var n [4]byte
	binary.BigEndian.PutUint32(n[:], uint32(len(subject)))
	m.Write(n[:])
	m.Write([]byte(subject))
	return m.Sum(nil)
}

// ServeLink answers r with the file token names, if token is a valid,
// unexpired link for subject. Everything wrong with the link or its file is
// ErrLink, which answers as not found and doesn't say which.
func (f *Files) ServeLink(w http.ResponseWriter, r *http.Request, token, subject string, opts ...ServeOption) error {
	cur, prev, err := f.linkSecrets()
	if err != nil {
		return err
	}
	key, ok := f.checkLink(token, subject, cur, prev)
	if !ok {
		return ErrLink
	}
	o := serveOpts(opts)
	rec, err := f.servable(key)
	switch {
	case errors.Is(err, ErrBackend):
		return err
	case err != nil:
		return ErrLink
	}
	if o.scope.check(rec) != nil {
		return ErrLink
	}
	if err := f.serve(w, r, key, rec, o, "private, no-store", true); err != nil {
		if errors.Is(err, ErrNotFound) {
			return ErrLink
		}
		return err
	}
	return nil
}

// checkLink checks a token's form, its MAC under either secret, then its
// expiry; it reads nothing, so a forged token costs no read.
func (f *Files) checkLink(token, subject string, secrets ...[]byte) (string, bool) {
	if subject == "" || len(token) != linkEncoding.EncodedLen(linkBytes) {
		return "", false
	}
	b, err := linkEncoding.DecodeString(token)
	if err != nil || len(b) != linkBytes || b[0] != linkVersion {
		return "", false
	}
	p, mac := b[:linkPayload], b[linkPayload:]
	var good bool
	for _, s := range secrets {
		if s != nil && hmac.Equal(mac, linkMAC(s, p, subject)) {
			good = true
			break
		}
	}
	if !good {
		return "", false
	}
	if exp := int64(binary.BigEndian.Uint64(p[25:33])); f.now().Unix() >= exp {
		return "", false
	}
	return hex.EncodeToString(p[1:17]), true
}
