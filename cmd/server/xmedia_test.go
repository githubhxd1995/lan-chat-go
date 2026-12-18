package main

import (
	"encoding/json"
	"github.com/gin-gonic/gin"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

type mockX func(*http.Request) (*http.Response, error)

func (f mockX) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestXMedia(t *testing.T) {
	const payload = `{"code":200,"status":{"id":"123","media":{"all":[
 {"type":"photo","url":"https://pbs.twimg.com/media/p.jpg"},
 {"type":"video","url":"https://video.twimg.com/a.mp4","formats":[
 {"url":"https://video.twimg.com/large.mp4","container":"mp4","codec":"h264","size":99999999,"bitrate":3000000},
 {"url":"https://video.twimg.com/small.mp4","container":"mp4","codec":"h264","size":24,"bitrate":500000}]},
 {"type":"gif","url":"https://video.twimg.com/g.mp4"},
 {"type":"photo","url":"https://example.com/private"}
 ]}}}`
	const clip = "\x00\x00\x00\x18ftypisom\x00\x00\x02\x00isommp42"
	client := &http.Client{Transport: mockX(func(r *http.Request) (*http.Response, error) {
		var s string
		switch r.URL.String() {
		case fxBase + "123":
			s = payload
		case "https://pbs.twimg.com/media/p.jpg":
			s = "\xff\xd8\xff\x00"
		case "https://video.twimg.com/small.mp4", "https://video.twimg.com/g.mp4":
			s = clip
		default:
			t.Fatalf("unexpected external request %s", r.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(s)), ContentLength: int64(len(s))}, nil
	})}
	uid := int64(1)
	h := gin.New()
	registerX(h.Group("", func(c *gin.Context) { c.Set("uid", uid) }), 1, client)
	post := func(p, body string, code int) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("POST", "/api/x/"+p, strings.NewReader(body)))
		if w.Code != code {
			t.Fatalf("expected %d got %d: %s", code, w.Code, w.Body.String())
		}
		return w
	}
	post("resolve", `{"id":"http://127.0.0.1/"}`, 400)
	r := post("resolve", `{"id":"123"}`, 200)
	var list []struct{ Type, Token string }
	if json.Unmarshal(r.Body.Bytes(), &list) != nil || len(list) != 3 || list[2].Type != "gif" {
		t.Fatal(r.Body.String())
	}
	for i, item := range list {
		b := `{"token":"` + item.Token + `"}`
		uid = 2
		post("media", b, 404)
		uid = 1
		w := post("media", b, 200)
		if w.Header().Get("Content-Type") != []string{"image/jpeg", "video/mp4", "video/mp4"}[i] {
			t.Fatal(w.Header())
		}
		post("media", b, 404)
	}
}
func TestXDestination(t *testing.T) {
	for _, raw := range []string{"http://pbs.twimg.com/a", "https://pbs.twimg.com.evil.test/a", "https://test@video.twimg.com/a", "https://video.twimg.com:123/a", "https://localhost/a"} {
		if trustedMedia(raw) {
			t.Fatal(raw)
		}
	}
	for _, raw := range []string{"::1", "::ffff:127.0.0.1", "169.254.169.254", "192.168.1.1", "10.1.1.1", "100.64.0.2", "fd00::1"} {
		if publicAddr(netip.MustParseAddr(raw)) {
			t.Fatal(raw)
		}
	}
}
