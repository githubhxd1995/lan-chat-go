package chat

import (
	"context"
	"database/sql"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	_ "modernc.org/sqlite"
)

type singleConn struct{ net.Conn }

func (l *singleConn) Accept() (net.Conn, error) {
	if l.Conn == nil {
		return nil, io.EOF
	}
	conn := l.Conn
	l.Conn = nil
	return conn, nil
}
func (l *singleConn) Close() error   { return nil }
func (l *singleConn) Addr() net.Addr { return &net.TCPAddr{} }

func TestPrivateConversation(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	schema, err := os.ReadFile("../database/schema.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(string(schema) + `
 INSERT INTO users(username,nickname,password_hash) VALUES ('a','a',''),('b','b',''),('c','c','');
 INSERT INTO attachments(user_id,filename,mime,data) VALUES(1,'demo','text/plain',x'01');`); err != nil {
		t.Fatal(err)
	}

	r := gin.New()
	api := r.Group("", func(c *gin.Context) {
		id, _ := strconv.ParseInt(c.DefaultQuery("uid", "2"), 10, 64)
		c.Set("uid", id)
	})
	kick := Register(api, db, func(*sql.DB, string, int64) bool { return true })
	browser, back := net.Pipe()
	defer browser.Close()
	defer back.Close()
	go http.Serve(&singleConn{back}, r)
	d := websocket.Dialer{NetDialContext: func(context.Context, string, string) (net.Conn, error) { return browser, nil }, HandshakeTimeout: 3 * time.Second}
	ws, _, err := d.Dial("ws://chat.test/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	ws.SetReadDeadline(time.Now().Add(3 * time.Second))
	event := func(want string) {
		t.Helper()
		_, data, err := ws.ReadMessage()
		if err != nil || string(data) != want+"\n" {
			t.Fatalf("got %q %v, want %s", data, err, want)
		}
	}
	event(`{"ids":[2],"type":"online"}`)
	check := func(uid, method, path, body string, status int, want string) {
		t.Helper()
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(method, "/api/"+path+"uid="+uid, strings.NewReader(body)))
		if w.Code != status || !strings.Contains(w.Body.String(), want) {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body.String())
		}
	}
	check("1", "POST", "conversations?", `{"peer_id":2}`, 200, `"id":2`)
	event(`{"type":"refresh"}`)
	check("2", "POST", "conversations?", `{"peer_id":1}`, 200, `"id":2`)
	check("3", "GET", "messages?conversation_id=2&", "", 403, "")
	check("3", "POST", "messages?", `{"conversation_id":2,"content":"x"}`, 403, "")
	check("2", "POST", "messages?", `{"conversation_id":2,"attachment_id":1}`, 400, "")
	check("1", "POST", "messages?", `{"conversation_id":2,"attachment_id":1,"content":"hello"}`, 200, `"filename":"demo"`)
	event(`{"type":"refresh"}`)
	check("2", "GET", "conversations?", "", 200, `"unread":1`)
	check("2", "GET", "messages?conversation_id=2&q=HELLO&", "", 200, "hello")
	check("2", "POST", "messages?", `{"conversation_id":1,"reply_to":1,"content":"oops"}`, 400, "")
	check("2", "POST", "read?", `{"conversation_id":2,"message_id":1}`, 200, "")
	event(`{"type":"refresh"}`)
	check("2", "GET", "conversations?", "", 200, `"peer_id":1,"unread":0`)
	check("2", "DELETE", "messages/1?", "", 404, "")
	check("1", "DELETE", "messages/1?", "", 200, "")
	event(`{"type":"refresh"}`)
	var n int
	if err = db.QueryRow("SELECT count(*) FROM attachments").Scan(&n); err != nil || n != 0 {
		t.Fatal("attachment retained", err)
	}
	kick(2)
	if _, _, err = ws.ReadMessage(); err == nil {
		t.Fatal("socket still open")
	}
}
