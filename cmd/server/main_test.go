package main

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPrivateFileLifecycle(t *testing.T) {
	cfg := config{Data: t.TempDir(), Max: 4}
	pair, err := certificates(cfg)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil || leaf.VerifyHostname("127.0.0.1") != nil {
		t.Fatal("bad local certificate")
	}
	t.Setenv("LANCHAT_ADMIN_PASSWORD", "admin-test")
	db, err := initDB(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	h := routes(db, cfg)
	cookies := map[string]*http.Cookie{}
	call := func(user, method, url, body string, status int) string {
		t.Helper()
		var buf bytes.Buffer
		typ := "application/json"
		if url == "/api/upload" {
			w := multipart.NewWriter(&buf)
			f, e := w.CreateFormFile("file", "test.txt")
			if e != nil {
				t.Fatal(e)
			}
			fmt.Fprint(f, body)
			w.Close()
			typ = w.FormDataContentType()
		} else {
			buf.WriteString(body)
		}
		req := httptest.NewRequest(method, "https://localhost"+url, &buf)
		req.Header.Set("Content-Type", typ)
		req.Header.Set("Origin", "https://localhost")
		if ck := cookies[user]; ck != nil {
			req.AddCookie(ck)
		}
		res := httptest.NewRecorder()
		h.ServeHTTP(res, req)
		if res.Code != status {
			t.Fatalf("%s %s %s got %d %s", user, method, url, res.Code, res.Body.String())
		}
		for _, ck := range res.Result().Cookies() {
			if !ck.Secure || !ck.HttpOnly {
				t.Fatal("cookie flags")
			}
			cookies[user] = ck
		}
		return res.Body.String()
	}
	id := func(s string) int {
		t.Helper()
		var r struct{ ID int }
		if json.Unmarshal([]byte(s), &r) != nil || r.ID == 0 {
			t.Fatal(s)
		}
		return r.ID
	}
	for _, p := range []string{"/", "/app.js", "/style.css"} {
		if len(call("", "GET", p, "", 200)) < 200 {
			t.Fatal(p)
		}
	}
	call("", "GET", "/api/messages?conversation_id=1", "", 401)
	for _, u := range []string{"admin", "alice", "bob", "carl"} {
		login := fmt.Sprintf(`{"username":"%s","password":"%s-test"}`, u, u)
		if u != "admin" {
			call("admin", "POST", "/api/admin/users", login, 200)
		}
		call(u, "POST", "/api/login", login, 200)
	}
	call("alice", "POST", "/api/messages", `{"conversation_id":1,"content":"大家好"}`, 200)
	if !strings.Contains(call("carl", "GET", "/api/messages?conversation_id=1", "", 200), "大家好") {
		t.Fatal("group")
	}
	cid := id(call("alice", "POST", "/api/conversations", `{"peer_id":3}`, 200))
	fid := id(call("alice", "POST", "/api/upload", "private-file", 200))
	file := fmt.Sprintf("/api/files/%d", fid)
	call("bob", "GET", file, "", 404)
	mid := id(call("alice", "POST", "/api/messages", fmt.Sprintf(`{"conversation_id":%d,"attachment_id":%d,"content":"私密"}`, cid, fid), 200))
	if call("bob", "GET", file, "", 200) != "private-file" {
		t.Fatal("wrong body")
	}
	for _, u := range []string{"admin", "carl"} {
		call(u, "GET", file, "", 404)
	}
	call("alice", "PATCH", "/api/config", `{"retention_days":1}`, 403)
	if _, err = db.Exec("UPDATE messages SET created_at=unixepoch()-90000 WHERE id=?", mid); err != nil {
		t.Fatal(err)
	}
	call("admin", "PATCH", "/api/config", `{"retention_days":1}`, 200)
	call("bob", "GET", file, "", 404)
	var n int
	if db.QueryRow("SELECT COUNT(*) FROM attachments").Scan(&n) != nil || n != 0 {
		t.Fatal("attachment not purged")
	}
	call("admin", "PATCH", "/api/admin/users/2", `{"disabled":true}`, 200)
	call("alice", "GET", "/api/me", "", 401)
}

func TestTLSHandshake(t *testing.T) {
	cfg := config{Data: t.TempDir()}
	pair, e := certificates(cfg)
	if e != nil {
		t.Fatal(e)
	}
	ca := x509.NewCertPool()
	leaf, e := x509.ParseCertificate(pair.Certificate[0])
	if e != nil {
		t.Fatal(e)
	}
	ca.AddCert(leaf)
	// A restart must present the same certificate to clients.
	reloaded, e := certificates(cfg)
	if e != nil {
		t.Fatal(e)
	}
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	a.SetDeadline(time.Now().Add(3 * time.Second))
	b.SetDeadline(time.Now().Add(3 * time.Second))
	done := make(chan error, 1)
	go func() { done <- tls.Server(a, &tls.Config{Certificates: []tls.Certificate{reloaded}}).Handshake() }()
	if e = tls.Client(b, &tls.Config{ServerName: "127.0.0.1", RootCAs: ca}).Handshake(); e != nil {
		t.Fatal(e)
	}
	if e = <-done; e != nil {
		t.Fatal(e)
	}
}
