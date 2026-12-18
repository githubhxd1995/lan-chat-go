package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestBridge(t *testing.T) {
	if os.Getenv("TEST_BRIDGE") == "" {
		t.Skip()
	}
	cfg := config{Data: t.TempDir(), Max: 4}
	t.Setenv("LANCHAT_ADMIN_PASSWORD", "admin-test")
	db, e := initDB(cfg)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	h := routes(db, cfg)
	cookies := map[string]*http.Cookie{}
	s := bufio.NewScanner(os.Stdin)
	for s.Scan() {
		var v struct{ User, URL, Method, Body string }
		if e := json.Unmarshal(s.Bytes(), &v); e != nil {
			t.Fatal(e)
		}
		r := httptest.NewRequest(v.Method, "https://localhost"+v.URL, strings.NewReader(v.Body))
		r.Header.Set("Content-Type", "application/json")
		if ck := cookies[v.User]; ck != nil {
			r.AddCookie(ck)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		for _, c := range w.Result().Cookies() {
			cookies[v.User] = c
		}
		out, _ := json.Marshal([]any{w.Code, w.Body.String()})
		fmt.Println(string(out))
	}
}
