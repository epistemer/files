package stored

import "testing"

func TestStoredOf(t *testing.T) {
	link := func(k string) string { return "/files/" + k }
	for _, c := range []struct {
		typ   string
		image bool
	}{{"image/png", true}, {"image/jpeg; charset=binary", true}, {"image/svg+xml", false}, {"application/pdf", false}, {"", false}} {
		s := StoredOf(File{Key: "k1", Name: "n", Type: c.typ}, link)
		if s.Image != c.image || s.Key != "k1" || s.Href.URL() != "/files/k1" {
			t.Errorf("%q: %+v", c.typ, s)
		}
	}
}
