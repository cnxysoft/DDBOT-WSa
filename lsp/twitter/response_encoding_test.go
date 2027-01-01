package twitter

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/andybalholm/brotli"
	"github.com/cnxysoft/DDBOT-WSa/requests"
)

const sampleProfileJSON = `{"data":{"user_result_by_screen_name":{"result":{"core":{"name":"Example","screen_name":"example"},"id":"42"}}}}`

func TestProfileBrotliPost(t *testing.T) {
	var body bytes.Buffer
	w := brotli.NewWriterOptions(&body, brotli.WriterOptions{Quality: 5, LGWin: 18})
	if _, err := io.WriteString(w, sampleProfileJSON); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if body.Bytes()[0] != 0x13 {
		t.Fatalf("unexpected fixture prefix: %x", body.Bytes()[0])
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			t.Errorf("expected POST, got %s", r.Method)
		}
		w.Header().Set("Content-Encoding", "br")
		w.Write(body.Bytes())
	}))
	defer server.Close()
	api := NewTwitterAPI("test-csrf", "test-cookie", "", "", "")
	for _, refreshed := range []bool{false, true} {
		profile, err := api.queryProfile(context.Background(), "example", server.URL, refreshed)
		if err != nil {
			t.Fatal(err)
		}
		if profile.RestID != "42" || profile.ScreenName != "example" || profile.Name != "Example" {
			t.Fatalf("unexpected profile: %+v", profile)
		}
	}
}

func TestTwitterResponseEncoding(t *testing.T) {
	for _, coding := range []string{"", "identity", "gzip", "deflate", "BR"} {
		t.Run("encoding="+coding, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if coding != "" {
					w.Header().Set("Content-Encoding", coding)
				}
				var dst io.WriteCloser
				switch coding {
				case "gzip":
					dst = gzip.NewWriter(w)
				case "deflate":
					dst = zlib.NewWriter(w)
				case "BR":
					dst = brotli.NewWriter(w)
				default:
					io.WriteString(w, sampleProfileJSON)
					return
				}
				io.WriteString(dst, sampleProfileJSON)
				dst.Close()
			}))
			defer server.Close()
			var raw []byte
			var encoding responseEncoding
			err := requests.Get(server.URL, nil, &raw, requests.HeaderOption("Accept-Encoding", "gzip, deflate, br"), encoding.capture())
			if err != nil {
				t.Fatal(err)
			}
			decoded, err := encoding.decode(raw)
			if err != nil || string(decoded) != sampleProfileJSON {
				t.Fatalf("decode %q: %v, len=%d", coding, err, len(decoded))
			}
		})
	}
	if _, err := responseEncoding("br").decode([]byte{0x13, 0x01}); err == nil {
		t.Fatal("truncated Brotli accepted")
	}
	if _, err := responseEncoding("unknown").decode([]byte("test")); err == nil {
		t.Fatal("unsupported encoding accepted")
	}
}

func TestTimelineSessionAndUnauthorized(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Twitter-Auth-Type") != "OAuth2Session" || r.Header.Get("Authorization") != "Bearer example" || r.Header.Get("X-CSRF-Token") != "test-csrf" {
			t.Error("incomplete session headers")
		}
		for key, want := range map[string]string{"auth_token": "test-cookie", "ct0": "test-csrf"} {
			if c, err := r.Cookie(key); err != nil || c.Value != want {
				t.Errorf("missing or incorrect %s", key)
			}
		}
		if r.Method == "POST" {
			io.WriteString(w, `{"ok":true}`)
			return
		}
		w.Header().Set("Content-Encoding", "br")
		w.WriteHeader(http.StatusUnauthorized)
		writer := brotli.NewWriter(w)
		io.WriteString(writer, `{"errors":[{"code":32,"message":"private-test-data"}]}`)
		writer.Close()
	}))
	defer server.Close()
	api := NewTwitterAPI("test-csrf", "test-cookie", "example", "", "")
	var result struct {
		OK bool `json:"ok"`
	}
	if err := api.doPost(context.Background(), server.URL, []byte("{}"), &result); err != nil || !result.OK {
		t.Fatalf("timeline POST: %v", err)
	}
	err := api.doGetJSON(context.Background(), server.URL+"/UserTweets", nil, nil, &result)
	if err == nil || err.Error() != "GET request failed: HTTP 401 (X code=32)" {
		t.Fatalf("unexpected error: %v", err)
	}
	err = twitterRequestError("GET", 403, "", []byte("private-response"), io.ErrUnexpectedEOF)
	if err.Error() != "GET request failed: HTTP 403 (X 未提供可解析的错误码)" {
		t.Fatalf("unexpected error: %v", err)
	}
}
