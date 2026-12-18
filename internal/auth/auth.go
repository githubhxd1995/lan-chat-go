// Package auth handles local accounts and server-side sessions.
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/argon2"
)

type user struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	Nickname string `json:"nickname"`
	Admin    bool   `json:"admin"`
	Disabled bool   `json:"disabled"`
	Avatar   string `json:"avatar"`
}

const columns = "u.id,u.username,u.nickname,u.admin,u.disabled,coalesce(u.avatar,'')"

func (u *user) fields() []any {
	return []any{&u.ID, &u.Username, &u.Nickname, &u.Admin, &u.Disabled, &u.Avatar}
}

var usernameRule = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,32}$`)

func goodName(s string) bool {
	return len(s) > 0 && utf8.RuneCountInString(s) <= 32 && strings.IndexFunc(s, unicode.IsControl) == -1
}
func goodPassword(s string) bool { return len(s) >= 8 && len(s) <= 256 }

// Bound concurrent memory allocation for password hashing.
var hashing = make(chan struct{}, 2)

func derive(p string, salt []byte) []byte {
	hashing <- struct{}{}
	defer func() { <-hashing }()
	return argon2.IDKey([]byte(p), salt, 3, 64*1024, 2, 32)
}
func hash(p string) string {
	salt := make([]byte, 16)
	rand.Read(salt)
	return "argon2id-v1:" + hex.EncodeToString(append(salt, derive(p, salt)...))
}
func check(p, encoded string) bool {
	data, err := hex.DecodeString(strings.TrimPrefix(encoded, "argon2id-v1:"))
	valid := err == nil && len(data) == 48 && strings.HasPrefix(encoded, "argon2id-v1:")
	if !valid {
		data = make([]byte, 48)
	}
	return subtle.ConstantTimeCompare(derive(p, data[:16]), data[16:]) == 1 && valid
}
func digest(t string) string { d := sha256.Sum256([]byte(t)); return hex.EncodeToString(d[:]) }

func Bootstrap(db *sql.DB, password string) error {
	var exists bool
	if err := db.QueryRow("SELECT EXISTS(SELECT 1 FROM users)").Scan(&exists); err != nil {
		return err
	}
	if exists {
		return nil
	}
	if !goodPassword(password) {
		return errors.New("首次启动需设置 8 至 256 字节的管理员密码")
	}
	_, err := db.Exec("INSERT INTO users(username,nickname,password_hash,admin,disabled) VALUES ('admin','管理员',?,1,0)", hash(password))
	return err
}

const active = " FROM users u JOIN sessions s ON s.user_id=u.id WHERE u.disabled=0 AND s.token_hash=? AND s.expires_at>?"

func Valid(db *sql.DB, token string, uid int64) bool {
	var id int64
	return token != "" && db.QueryRow("SELECT u.id"+active, digest(token), time.Now().Unix()).Scan(&id) == nil && id == uid
}

func fail(c *gin.Context, code int, msg string) { c.AbortWithStatusJSON(code, gin.H{"error": msg}) }
func dbError(c *gin.Context, err error) bool {
	if err == nil {
		return false
	}
	fail(c, 500, "账号操作失败")
	return true
}

func Required(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		token, _ := c.Cookie("session")
		var u user
		if token == "" || db.QueryRow("SELECT "+columns+active, digest(token), time.Now().Unix()).Scan(u.fields()...) != nil {
			fail(c, 401, "请先登录")
			return
		}
		c.Set("uid", u.ID)
		c.Set("user", u)
		c.Set("admin", u.Admin)
		c.Set("token_hash", digest(token))
		c.Next()
	}
}

type service struct {
	db       *sql.DB
	kick     func(int64)
	mu       sync.Mutex
	attempts map[string]int
	reset    time.Time
}

func Register(r *gin.Engine, api *gin.RouterGroup, db *sql.DB, kick func(int64)) {
	if kick == nil {
		kick = func(int64) {}
	}
	s := &service{db: db, kick: kick}
	r.POST("/api/login", s.login)
	api.POST("/api/logout", s.logout)
	api.GET("/api/me", func(c *gin.Context) { c.JSON(200, c.MustGet("user")) })
	api.GET("/api/users", s.list)
	api.PATCH("/api/profile", s.profile)
	admin := api.Group("/api/admin/users", func(c *gin.Context) {
		if !c.GetBool("admin") {
			fail(c, 403, "需要管理员权限")
		}
	})
	admin.POST("", s.create)
	admin.PATCH("/:id", s.disable)
	admin.DELETE("/:id", s.disable)
}

// Limit credential checks using the socket peer, never untrusted proxy headers.
func (s *service) allow(c *gin.Context) bool {
	host, _, _ := net.SplitHostPort(c.Request.RemoteAddr)
	s.mu.Lock()
	if time.Now().After(s.reset) {
		s.reset = time.Now().Add(time.Minute)
		s.attempts = make(map[string]int)
	}
	s.attempts[host]++
	allowed := s.attempts[host] <= 12
	s.mu.Unlock()
	if !allowed {
		fail(c, 429, "尝试次数过多，请稍后再试")
	}
	return allowed
}

func bind(c *gin.Context, v any) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8192)
	if c.ShouldBindJSON(v) != nil {
		fail(c, 400, "请求格式有误")
		return false
	}
	return true
}

func cookie(c *gin.Context, token string, seconds int) {
	c.SetSameSite(http.SameSiteStrictMode)
	c.SetCookie("session", token, seconds, "", "", c.Request.TLS != nil, true)
}

func (s *service) login(c *gin.Context) {
	var req struct {
		Username, Password string
		Remember           bool `json:"remember"`
	}
	if !s.allow(c) || !bind(c, &req) {
		return
	}
	var u user
	var h string
	err := s.db.QueryRow("SELECT "+columns+",u.password_hash FROM users u WHERE u.username=?", strings.TrimSpace(req.Username)).Scan(append(u.fields(), &h)...)
	if !check(req.Password, h) || err != nil || u.Disabled {
		fail(c, 401, "账号或密码错误")
		return
	}
	token := rand.Text()
	now := time.Now().Unix()
	// A browser-session cookie by default. The absolute expiry never depends on activity.
	ttl := 24 * time.Hour
	maxAge := 0
	if req.Remember {
		ttl = 30 * 24 * time.Hour
		maxAge = int(ttl / time.Second)
	}
	expires := now + int64(ttl/time.Second)
	if _, err = s.db.Exec("DELETE FROM sessions WHERE expires_at<=?", now); dbError(c, err) {
		return
	}
	result, err := s.db.Exec("INSERT INTO sessions(token_hash,user_id,expires_at) SELECT ?,id,? FROM users WHERE id=? AND password_hash=? AND disabled=0", digest(token), expires, u.ID, h)
	if dbError(c, err) {
		return
	}
	if n, _ := result.RowsAffected(); n != 1 {
		fail(c, 401, "请重新登录")
		return
	}
	cookie(c, token, maxAge)
	c.JSON(200, u)
}
func (s *service) logout(c *gin.Context) {
	_, err := s.db.Exec("DELETE FROM sessions WHERE token_hash=?", c.GetString("token_hash"))
	if dbError(c, err) {
		return
	}
	cookie(c, "", -1)
	s.kick(c.GetInt64("uid"))
	c.JSON(200, gin.H{})
}

func (s *service) list(c *gin.Context) {
	rows, err := s.db.Query("SELECT " + columns + " FROM users u ORDER BY u.id")
	if dbError(c, err) {
		return
	}
	defer rows.Close()
	users := []user{}
	for rows.Next() {
		var u user
		if dbError(c, rows.Scan(u.fields()...)) {
			return
		}
		users = append(users, u)
	}
	if !dbError(c, rows.Err()) {
		c.JSON(200, users)
	}
}

func (s *service) create(c *gin.Context) {
	var req struct{ Username, Password, Nickname string }
	if !bind(c, &req) {
		return
	}
	username := strings.TrimSpace(req.Username)
	nick := strings.TrimSpace(req.Nickname)
	if nick == "" {
		nick = username
	}
	if !usernameRule.MatchString(username) || !goodName(nick) || !goodPassword(req.Password) {
		fail(c, 400, "账号需 1 至 32 位字母、数字或 ._-，昵称最多 32 字，密码 8 至 256 字节")
		return
	}
	result, err := s.db.Exec("INSERT INTO users(username,nickname,password_hash,admin,disabled) VALUES (?,?,?,0,0) ON CONFLICT(username) DO NOTHING", username, nick, hash(req.Password))
	if dbError(c, err) {
		return
	}
	if n, _ := result.RowsAffected(); n != 1 {
		fail(c, 409, "账号已存在")
		return
	}
	c.JSON(200, gin.H{})
}

func (s *service) disable(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		fail(c, 400, "用户编号无效")
		return
	}
	disabled := true
	if c.Request.Method != http.MethodDelete {
		var req struct{ Disabled *bool }
		if !bind(c, &req) {
			return
		}
		if req.Disabled == nil {
			fail(c, 400, "缺少账号状态")
			return
		}
		disabled = *req.Disabled
	}
	tx, err := s.db.Begin()
	if dbError(c, err) {
		return
	}
	defer tx.Rollback()
	res, err := tx.Exec("UPDATE users SET disabled=? WHERE id=? AND admin=0", disabled, id)
	if dbError(c, err) {
		return
	}
	if n, _ := res.RowsAffected(); n != 1 {
		fail(c, 403, "不能修改该账号")
		return
	}
	if disabled {
		if _, err = tx.Exec("DELETE FROM sessions WHERE user_id=?", id); dbError(c, err) {
			return
		}
	}
	if dbError(c, tx.Commit()) {
		return
	}
	if disabled {
		s.kick(id)
	}
	c.JSON(200, gin.H{})
}

func (s *service) profile(c *gin.Context) {
	var req struct {
		Nickname    *string
		Password    string
		OldPassword string `json:"old_password"`
	}
	if !bind(c, &req) {
		return
	}
	uid := c.GetInt64("uid")
	if req.Nickname != nil {
		*req.Nickname = strings.TrimSpace(*req.Nickname)
		if !goodName(*req.Nickname) {
			fail(c, 400, "昵称需要 1 至 32 个字符")
			return
		}
	}
	var old string
	var newHash *string
	if req.Password != "" {
		if !s.allow(c) {
			return
		}
		if !goodPassword(req.Password) {
			fail(c, 400, "密码需 8 至 256 字节")
			return
		}
		if dbError(c, s.db.QueryRow("SELECT password_hash FROM users WHERE id=?", uid).Scan(&old)) {
			return
		}
		if !check(req.OldPassword, old) {
			fail(c, 403, "当前密码不正确")
			return
		}
		h := hash(req.Password)
		newHash = &h
	}
	tx, err := s.db.Begin()
	if dbError(c, err) {
		return
	}
	defer tx.Rollback()
	res, err := tx.Exec("UPDATE users SET nickname=coalesce(?,nickname),password_hash=coalesce(?,password_hash) WHERE id=? AND disabled=0 AND (? IS NULL OR password_hash=?)", req.Nickname, newHash, uid, newHash, old)
	if dbError(c, err) {
		return
	}
	if n, _ := res.RowsAffected(); n != 1 {
		fail(c, 409, "账号状态已更改")
		return
	}
	if newHash != nil {
		_, err = tx.Exec("DELETE FROM sessions WHERE user_id=? AND token_hash<>?", uid, c.GetString("token_hash"))
		if dbError(c, err) {
			return
		}
	}
	if dbError(c, tx.Commit()) {
		return
	}
	if newHash != nil {
		s.kick(uid)
	}
	c.JSON(200, gin.H{})
}
