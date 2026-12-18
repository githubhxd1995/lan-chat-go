package main

import (
	"bytes"
	"database/sql"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"mime"
	"net/http"
	"path"
	"strings"
	"time"
	"unicode"

	"github.com/gin-gonic/gin"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

func fail(c *gin.Context, code int, msg string) { c.AbortWithStatusJSON(code, gin.H{"error": msg}) }

func readUpload(c *gin.Context, limit int64) (string, []byte) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit+65536)
	f, h, err := c.Request.FormFile("file")
	if err != nil {
		fail(c, 400, "请选择文件并检查大小限制")
		return "", nil
	}
	defer f.Close()
	name := path.Base(strings.ReplaceAll(h.Filename, "\\", "/"))
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, name)
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || len(b) == 0 || int64(len(b)) > limit || len(name) > 255 || strings.TrimSpace(name) == "" {
		fail(c, 400, "文件为空、超出限制或名称无效")
		return "", nil
	}
	return name, b
}
func safeType(data []byte) string {
	switch t := http.DetectContentType(data); t {
	case "image/jpeg", "image/png", "image/gif", "image/webp", "video/mp4", "video/webm":
		return t
	}
	// Some phone cameras write QuickTime or ISO base media brands only.
	if len(data) >= 16 && string(data[4:8]) == "ftyp" {
		switch string(data[8:12]) {
		case "qt  ":
			return "video/quicktime"
		case "isom", "iso2", "iso5", "iso6", "avc1", "M4V ":
			return "video/mp4"
		}
	}
	return "application/octet-stream"
}

// Older builds classified all videos as downloads. Inspect only the header,
// without loading full videos or relying on user-controlled extensions.
func upgradeMedia(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec("INSERT OR IGNORE INTO settings(key,value) VALUES('video_mime_v1',1)")
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return tx.Commit()
	}
	rows, err := tx.Query("SELECT id,substr(data,1,512) FROM attachments WHERE mime='application/octet-stream'")
	if err != nil {
		return err
	}
	defer rows.Close()
	updates := map[int64]string{}
	for rows.Next() {
		var id int64
		var prefix []byte
		if err = rows.Scan(&id, &prefix); err != nil {
			return err
		}
		if typ := safeType(prefix); strings.HasPrefix(typ, "video/") {
			updates[id] = typ
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	for id, typ := range updates {
		if _, err = tx.Exec("UPDATE attachments SET mime=? WHERE id=?", typ, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func registerFiles(api *gin.RouterGroup, db *sql.DB, maxMB int) {
	api.POST("/api/upload", func(c *gin.Context) {
		name, b := readUpload(c, int64(maxMB)<<20)
		if b == nil {
			return
		}
		typ := safeType(b)
		res, err := db.Exec("INSERT INTO attachments(user_id,filename,mime,data) VALUES(?,?,?,?)", c.GetInt64("uid"), name, typ, b)
		if err != nil {
			fail(c, 500, "附件保存失败")
			return
		}
		id, _ := res.LastInsertId()
		c.JSON(200, gin.H{"id": id, "filename": name, "mime": typ})
	})
	serveFile := func(c *gin.Context) {
		var data []byte
		var name, typ string
		e := db.QueryRow(`SELECT a.filename,a.mime,a.data FROM attachments a
 JOIN messages m ON m.attachment_id=a.id
 JOIN conversation_members cm ON cm.conversation_id=m.conversation_id
 WHERE cm.user_id=? AND a.id=?`, c.GetInt64("uid"), c.Param("id")).Scan(&name, &typ, &data)
		if e != nil {
			fail(c, 404, "文件不存在")
			return
		}
		disp := "attachment"
		if (strings.HasPrefix(typ, "image/") || strings.HasPrefix(typ, "video/")) && c.Query("download") != "1" {
			disp = "inline"
		}
		c.Header("Content-Disposition", mime.FormatMediaType(disp, map[string]string{"filename": name}))
		c.Header("Content-Security-Policy", "default-src 'none'; sandbox")
		c.Header("Content-Type", typ)
		http.ServeContent(c.Writer, c.Request, name, time.Time{}, bytes.NewReader(data))
	}
	api.GET("/api/files/:id", serveFile)
	api.HEAD("/api/files/:id", serveFile)
	api.POST("/api/avatar", func(c *gin.Context) {
		_, b := readUpload(c, 4<<20)
		if b == nil {
			return
		}
		cfg, _, e := image.DecodeConfig(bytes.NewReader(b))
		if e != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 5000 || cfg.Height > 5000 {
			fail(c, 400, "头像需为 JPG、PNG、WebP 或 GIF，最长边不超过 5000 像素")
			return
		}
		src, _, e := image.Decode(bytes.NewReader(b))
		if e != nil {
			fail(c, 400, "无效图片")
			return
		}
		dst := image.NewRGBA(image.Rect(0, 0, 192, 192))
		r := src.Bounds()
		size := min(r.Dx(), r.Dy())
		p := r.Min.Add(image.Pt((r.Dx()-size)/2, (r.Dy()-size)/2))
		draw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, image.Rectangle{Min: p, Max: p.Add(image.Pt(size, size))}, draw.Src, nil)
		var out bytes.Buffer
		if jpeg.Encode(&out, dst, nil) != nil {
			fail(c, 500, "头像生成失败")
			return
		}
		uid := c.GetInt64("uid")
		url := fmt.Sprintf("/api/avatars/%d?v=%d", uid, time.Now().UnixMilli())
		tx, e := db.Begin()
		if e == nil {
			defer tx.Rollback()
			_, e = tx.Exec("INSERT OR REPLACE INTO avatars(user_id,data) VALUES(?,?)", uid, out.Bytes())
			if e == nil {
				_, e = tx.Exec("UPDATE users SET avatar=? WHERE id=?", url, uid)
			}
			if e == nil {
				e = tx.Commit()
			}
		}
		if e != nil {
			fail(c, 500, "头像保存失败")
			return
		}
		c.JSON(200, gin.H{"avatar": url})
	})
	api.GET("/api/avatars/:id", func(c *gin.Context) {
		var b []byte
		if db.QueryRow("SELECT data FROM avatars WHERE user_id=?", c.Param("id")).Scan(&b) != nil {
			fail(c, 404, "头像不存在")
			return
		}
		c.Data(200, "image/jpeg", b)
	})
}
