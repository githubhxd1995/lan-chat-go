package main

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"lanchat/internal/database"
)

func TestVideoPlayback(t *testing.T) {
	data := []byte("\x00\x00\x00\x18ftypisom\x00\x00\x02\x00isommp42")
	if fixture := os.Getenv("LANCHAT_TEST_MP4"); fixture != "" {
		var err error
		data, err = os.ReadFile(fixture)
		if err != nil {
			t.Fatal(err)
		}
	}
	for typ, b := range map[string][]byte{
		"video/mp4":                data,
		"video/webm":               []byte("\x1a\x45\xdf\xa3\x9f\x42\x82\x84webm"),
		"video/quicktime":          []byte("\x00\x00\x00\x14ftypqt  \x00\x00\x00\x00qt  "),
		"application/octet-stream": []byte("<html>not a video</html>"),
	} {
		if got := safeType(b); got != typ {
			t.Fatalf("got %s want %s", got, typ)
		}
	}
	db, err := database.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`INSERT INTO users(username,nickname,password_hash) VALUES('a','a','test');
 INSERT INTO attachments(user_id,filename,mime,data) VALUES(1,'test.mp4','application/octet-stream',?);
 INSERT INTO messages(conversation_id,user_id,attachment_id) VALUES(1,1,1)`, data); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err = upgradeMedia(db); err != nil {
			t.Fatal(err)
		}
	}
	r := gin.New()
	uid := int64(1)
	registerFiles(r.Group("", func(c *gin.Context) { c.Set("uid", uid) }), db, 4)
	get := func(method, query, part string, status int) *httptest.ResponseRecorder {
		t.Helper()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, "/api/files/1"+query, nil)
		if part != "" {
			req.Header.Set("Range", "bytes="+part)
		}
		r.ServeHTTP(rec, req)
		if rec.Code != status {
			t.Fatalf("status %d want %d", rec.Code, status)
		}
		return rec
	}
	head := get("HEAD", "", "", 200)
	if head.Body.Len() != 0 || head.Header().Get("Content-Type") != "video/mp4" || head.Header().Get("Accept-Ranges") != "bytes" || !strings.HasPrefix(head.Header().Get("Content-Disposition"), "inline") {
		t.Fatal(head.Header())
	}
	part := get("GET", "", "4-11", 206)
	if !bytes.Equal(data[4:12], part.Body.Bytes()) || part.Header().Get("Content-Range") != fmt.Sprintf("bytes 4-11/%d", len(data)) {
		t.Fatal("seek failed")
	}
	if !bytes.Equal(get("GET", "", "-4", 206).Body.Bytes(), data[len(data)-4:]) {
		t.Fatal("suffix")
	}
	get("GET", "", "99999999-", http.StatusRequestedRangeNotSatisfiable)
	full := get("GET", "?download=1", "", 200)
	if !bytes.Equal(full.Body.Bytes(), data) || !strings.HasPrefix(full.Header().Get("Content-Disposition"), "attachment") {
		t.Fatal("download failed")
	}
	uid = 2
	get("GET", "", "0-9", 404)
}
