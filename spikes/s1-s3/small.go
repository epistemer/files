package s3spike

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Small is a hand-written Signature Version 4 client (path style), derived
// from Confab's internal/confab/s3.go and extended with what the Store needs:
// a ranged GET, a list, object metadata and a multipart upload. Payloads are
// signed as UNSIGNED-PAYLOAD over TLS or the real hash otherwise; the spike
// uses the real hash for single puts and UNSIGNED-PAYLOAD for parts.
type Small struct {
	Endpoint, Bucket, Region, AccessKey, SecretKey string
	HTTP                                           *http.Client
	PartSize                                       int64
}

func (c *Small) sign(req *http.Request, payloadHash string) {
	t := time.Now().UTC()
	amz := t.Format("20060102T150405Z")
	date := t.Format("20060102")
	req.Header.Set("x-amz-date", amz)
	req.Header.Set("x-amz-content-sha256", payloadHash)
	req.Header.Del("Authorization")
	var names []string
	h := map[string]string{"host": req.URL.Host}
	names = append(names, "host")
	for k, v := range req.Header {
		lk := strings.ToLower(k)
		if strings.HasPrefix(lk, "x-amz-") || lk == "content-type" {
			h[lk] = strings.TrimSpace(v[0])
			names = append(names, lk)
		}
	}
	sort.Strings(names)
	var canon strings.Builder
	for _, n := range names {
		canon.WriteString(n + ":" + h[n] + "\n")
	}
	signed := strings.Join(names, ";")
	q := req.URL.Query()
	var qs []string
	for k, vs := range q {
		for _, v := range vs {
			qs = append(qs, escape(k)+"="+escape(v))
		}
	}
	sort.Strings(qs)
	creq := strings.Join([]string{req.Method, req.URL.EscapedPath(), strings.Join(qs, "&"), canon.String(), signed, payloadHash}, "\n")
	scope := date + "/" + c.Region + "/s3/aws4_request"
	sum := sha256.Sum256([]byte(creq))
	sts := "AWS4-HMAC-SHA256\n" + amz + "\n" + scope + "\n" + hex.EncodeToString(sum[:])
	k := hm([]byte("AWS4"+c.SecretKey), date)
	k = hm(k, c.Region)
	k = hm(k, "s3")
	k = hm(k, "aws4_request")
	req.Header.Set("Authorization", fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		c.AccessKey, scope, signed, hex.EncodeToString(hm(k, sts))))
}

func hm(k []byte, s string) []byte {
	m := hmac.New(sha256.New, k)
	m.Write([]byte(s))
	return m.Sum(nil)
}

func escape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func (c *Small) url(key string, q url.Values) string {
	u := c.Endpoint + "/" + c.Bucket
	if key != "" {
		u += "/" + strings.ReplaceAll(escape(key), "%2F", "/")
	}
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	return u
}

func (c *Small) do(ctx context.Context, method, key string, q url.Values, body []byte, hdr map[string]string, hash string) (*http.Response, error) {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.url(key, q), rd)
	if err != nil {
		return nil, err
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	if hash == "" {
		sum := sha256.Sum256(body)
		hash = hex.EncodeToString(sum[:])
	}
	c.sign(req, hash)
	return c.HTTP.Do(req)
}

func check(resp *http.Response, ok ...int) error {
	for _, s := range ok {
		if resp.StatusCode == s {
			return nil
		}
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	return fmt.Errorf("s3: %d %s", resp.StatusCode, strings.TrimSpace(string(b)))
}

// Put buffers one part at a time: a whole object up to PartSize, then a
// multipart upload of PartSize parts. (A part's payload hash needs its bytes.)
func (c *Small) Put(ctx context.Context, key, ct, name string, r io.Reader, size int64) error {
	part := c.PartSize
	if part == 0 {
		part = 8 << 20
	}
	buf := make([]byte, part)
	n, err := io.ReadFull(r, buf)
	if err == io.EOF || err == io.ErrUnexpectedEOF {
		resp, err := c.do(ctx, http.MethodPut, key, nil, buf[:n], map[string]string{"Content-Type": ct, "x-amz-meta-name": escape(name)}, "")
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		return check(resp, 200)
	}
	if err != nil {
		return err
	}
	resp, err := c.do(ctx, http.MethodPost, key, url.Values{"uploads": {""}}, []byte{}, map[string]string{"Content-Type": ct, "x-amz-meta-name": escape(name)}, "")
	if err != nil {
		return err
	}
	var init struct{ UploadId string }
	err = check(resp, 200)
	if err == nil {
		err = xml.NewDecoder(resp.Body).Decode(&init)
	}
	resp.Body.Close()
	if err != nil {
		return err
	}
	var etags []string
	for i := 1; ; i++ {
		resp, err := c.do(ctx, http.MethodPut, key, url.Values{"partNumber": {strconv.Itoa(i)}, "uploadId": {init.UploadId}}, buf[:n], nil, "")
		if err != nil {
			return err
		}
		err = check(resp, 200)
		etags = append(etags, resp.Header.Get("ETag"))
		resp.Body.Close()
		if err != nil {
			return err
		}
		n, err = io.ReadFull(r, buf)
		if err == io.EOF {
			break
		}
		if err != nil && err != io.ErrUnexpectedEOF {
			return err
		}
		if err == io.ErrUnexpectedEOF { // the last, short part
			resp, err := c.do(ctx, http.MethodPut, key, url.Values{"partNumber": {strconv.Itoa(i + 1)}, "uploadId": {init.UploadId}}, buf[:n], nil, "")
			if err != nil {
				return err
			}
			err = check(resp, 200)
			etags = append(etags, resp.Header.Get("ETag"))
			resp.Body.Close()
			if err != nil {
				return err
			}
			break
		}
	}
	var x strings.Builder
	x.WriteString("<CompleteMultipartUpload>")
	for i, e := range etags {
		fmt.Fprintf(&x, "<Part><PartNumber>%d</PartNumber><ETag>%s</ETag></Part>", i+1, e)
	}
	x.WriteString("</CompleteMultipartUpload>")
	resp, err = c.do(ctx, http.MethodPost, key, url.Values{"uploadId": {init.UploadId}}, []byte(x.String()), nil, "")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return check(resp, 200)
}

func (c *Small) GetRange(ctx context.Context, key string, off, length int64) ([]byte, error) {
	rng := fmt.Sprintf("bytes=%d-", off)
	if length >= 0 {
		rng = fmt.Sprintf("bytes=%d-%d", off, off+length-1)
	}
	resp, err := c.do(ctx, http.MethodGet, key, nil, nil, map[string]string{"Range": rng}, "")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if err := check(resp, 200, 206); err != nil {
		return nil, err
	}
	return io.ReadAll(resp.Body)
}

func (c *Small) Delete(ctx context.Context, key string) error {
	resp, err := c.do(ctx, http.MethodDelete, key, nil, nil, nil, "")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return check(resp, 200, 204, 404)
}

func (c *Small) List(ctx context.Context, prefix string) ([]string, error) {
	resp, err := c.do(ctx, http.MethodGet, "", url.Values{"list-type": {"2"}, "prefix": {prefix}}, nil, nil, "")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if err := check(resp, 200); err != nil {
		return nil, err
	}
	var out struct {
		Contents []struct{ Key string }
	}
	if err := xml.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	var keys []string
	for _, c := range out.Contents {
		keys = append(keys, c.Key)
	}
	return keys, nil
}

func (c *Small) Meta(ctx context.Context, key string) (string, string, int64, error) {
	resp, err := c.do(ctx, http.MethodHead, key, nil, nil, nil, "")
	if err != nil {
		return "", "", 0, err
	}
	defer resp.Body.Close()
	if err := check(resp, 200); err != nil {
		return "", "", 0, err
	}
	name, _ := url.QueryUnescape(resp.Header.Get("x-amz-meta-name"))
	return name, resp.Header.Get("Content-Type"), resp.ContentLength, nil
}
