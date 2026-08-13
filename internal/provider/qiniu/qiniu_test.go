package qiniu

import (
	"net/url"
	"testing"
	"time"

	"github.com/qiniu/go-sdk/v7/auth"

	"fileservice/internal/provider"
)

// TestSignedDownloadURLQueryIsSigned verifies the Kodo private download
// token covers the full URL including the query string. The gateway must
// attach attachment params (attname) before signing; appending them
// afterwards invalidates the token and makes the CDN answer 403.
func TestSignedDownloadURLQueryIsSigned(t *testing.T) {
	p, err := New(Options{AccessKey: "ak", SecretKey: "sk", RegionID: "z0"})
	if err != nil {
		t.Fatal(err)
	}
	upstream, err := p.SignedDownloadURL(t.Context(), "demo", "qiniu测试/111.png",
		time.Now().Add(time.Minute), provider.SignedURLOptions{
			Domain:  "https://cdn.example.com",
			Private: true,
			Query:   url.Values{"attname": {"111.png"}},
		})
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(upstream)
	if err != nil {
		t.Fatal(err)
	}
	if got := u.EscapedPath(); got != "/qiniu%E6%B5%8B%E8%AF%95/111.png" {
		t.Fatalf("unexpected escaped path: %s", got)
	}
	q := u.Query()
	token := q.Get("token")
	if token == "" {
		t.Fatal("missing token")
	}
	if q.Get("attname") != "111.png" {
		t.Fatalf("attname not in query: %s", u.RawQuery)
	}
	// Rebuild the exact string the SDK signs (publicURL + &e=deadline)
	// and verify the token matches, proving attname was signed.
	q.Del("token")
	u.RawQuery = q.Encode()
	mac := auth.New("ak", "sk")
	if got := mac.Sign([]byte(u.String())); got != token {
		t.Fatalf("token does not cover the query params (attname missing from signature):\n got: %s\nwant: %s", got, token)
	}
}
