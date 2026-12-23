package files

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCleanName(t *testing.T) {
	for _, tc := range []struct{ in, typ, want string }{
		{"photo.png", "image/png", "photo.png"},
		{"../../etc/passwd", "", "passwd"},
		{`C:\Users\me\scan.pdf`, "", "scan.pdf"},
		{"inv\u202Egnp.exe", "", "invgnp.exe"},       // right-to-left override
		{"a\r\nb.txt", "", "ab.txt"},                 // CRLF
		{"zero\u200Bwidth.txt", "", "zerowidth.txt"}, // zero-width space
		{"bad\xffutf8.txt", "", "badutf8.txt"},
		{"e\u0301.txt", "", "\u00e9.txt"}, // NFC
		{"..", "image/png", "file.png"},
		{"   ", "application/pdf", "file.pdf"},
		{"", "image/jpeg", "file.jpg"},
		{"", "application/x-unknown-thing", "file"},
		{"<script>.html", "", "<script>.html"}, // the name is data; Serve encodes it
		{"trailing. ", "", "trailing"},
	} {
		if got := cleanName(tc.in, tc.typ); got != tc.want {
			t.Errorf("cleanName(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestCleanNameCut(t *testing.T) {
	long := strings.Repeat("\u00e9", 200) + ".pdf" // 400 bytes of stem
	got := cleanName(long, "")
	if len(got) > MaxNameLen || !utf8.ValidString(got) || !strings.HasSuffix(got, ".pdf") {
		t.Fatalf("cut name: %d bytes, valid %v, %q", len(got), utf8.ValidString(got), got[len(got)-8:])
	}
	noExt := strings.Repeat("a", 300) + "." + strings.Repeat("b", 40)
	if got := cleanName(noExt, ""); len(got) != MaxNameLen || strings.Contains(got, "b") {
		t.Fatalf("a long tail is not an extension: %d bytes", len(got))
	}
}

func TestValidKey(t *testing.T) {
	for k, want := range map[string]bool{
		newKey():                            true,
		"0123456789abcdef0123456789abcdef":  true,
		"0123456789ABCDEF0123456789abcdef":  false,
		"0123456789abcdef0123456789abcde":   false,
		"0123456789abcdef0123456789abcdef0": false,
		"../x":                              false,
		"a":                                 false,
		"":                                  false,
		"0123456789abcdef0123456789abcde/":  false,
	} {
		if got := ValidKey(k); got != want {
			t.Errorf("ValidKey(%q) = %v", k, got)
		}
	}
	if k1, k2 := newKey(), newKey(); k1 == k2 {
		t.Fatal("two keys alike")
	}
}
