package files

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
