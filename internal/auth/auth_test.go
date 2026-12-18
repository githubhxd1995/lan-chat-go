package auth

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"lanchat/internal/database"
)

func TestSessionLifecycle(t *testing.T) {
	db, err := database.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if Bootstrap(db, "") == nil {
		t.Fatal("accepted empty initial password")
	}
	if err = Bootstrap(db, "admin-secret"); err != nil {
		t.Fatal(err)
	}
	if err = Bootstrap(db, ""); err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	var kicked int64
	Register(r, r.Group("", Required(db)), db, func(id int64) { kicked = id })
	call := func(code int, cookie *http.Cookie, method, url, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "https://test"+url, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != code {
			t.Fatalf("%s %s status %d want %d: %s", method, url, w.Code, code, w.Body.String())
		}
		if strings.Contains(w.Body.String(), "password_hash") {
			t.Fatal("password hash exposed")
		}
		return w
	}
	login := func(payload string) *http.Cookie {
		t.Helper()
		cookie := call(200, nil, "POST", "/api/login", payload).Result().Cookies()[0]
		if !cookie.Secure || !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode {
			t.Fatal("missing cookie protection")
		}
		return cookie
	}
	const adminUsers = "/api/admin/users"
	call(401, nil, "GET", "/api/users", "")
	admin := login(`{"username":"admin","password":"admin-secret"}`)
	if admin.MaxAge != 0 {
		t.Fatal("unchecked login created persistent cookie")
	}
	remembered := login(`{"username":"admin","password":"admin-secret","remember":true}`)
	if remembered.MaxAge != 30*86400 {
		t.Fatal("missing 30-day cookie")
	}
	var until int64
	if err := db.QueryRow("SELECT expires_at FROM sessions WHERE token_hash=?", digest(remembered.Value)).Scan(&until); err != nil || until-time.Now().Unix() < 30*86400-10 {
		t.Fatal("persistent session expires too early")
	}
	call(200, remembered, "GET", "/api/me", "")
	call(200, remembered, "POST", "/api/logout", "{}")
	call(401, remembered, "GET", "/api/me", "")
	const bob = `{"username":"bob","password":"example-secret"}`
	call(200, admin, "POST", adminUsers, bob)
	call(409, admin, "POST", adminUsers, bob)
	call(403, admin, "DELETE", adminUsers+"/1", "")
	a, b := login(bob), login(bob)
	call(403, a, "DELETE", adminUsers+"/2", "")
	call(403, a, "PATCH", "/api/profile", `{"password":"changed-secret","old_password":"wrong"}`)
	call(200, a, "PATCH", "/api/profile", `{"nickname":"新名字","password":"changed-secret","old_password":"example-secret"}`)
	if Valid(db, b.Value, 2) || !Valid(db, a.Value, 2) || Valid(db, a.Value, 1) {
		t.Fatal("incorrect session state after password change")
	}
	call(401, nil, "POST", "/api/login", bob)
	if !strings.Contains(call(200, a, "GET", "/api/me", "").Body.String(), "新名字") {
		t.Fatal("nickname missing")
	}
	kicked = 0
	call(200, admin, "PATCH", adminUsers+"/2", `{"disabled":true}`)
	if kicked != 2 {
		t.Fatal("disabled user still connected")
	}
	call(401, a, "GET", "/api/me", "")
	const updated = `{"username":"bob","password":"changed-secret"}`
	call(401, nil, "POST", "/api/login", updated)
	call(200, admin, "PATCH", adminUsers+"/2", `{"disabled":false}`)
	call(401, a, "GET", "/api/me", "")
	fresh := login(updated)
	call(200, fresh, "POST", "/api/logout", "{}")
	call(401, fresh, "GET", "/api/me", "")
}

func TestLimit(t *testing.T) {
	s := &service{}
	for i := 0; i <= 12; i++ {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest("POST", "/", nil)
		if s.allow(c) != (i < 12) {
			t.Fatal("unexpected rate limit", i)
		}
	}
}
