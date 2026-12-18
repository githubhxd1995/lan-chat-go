package chat

import (
	"database/sql"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
)

func fail(c *gin.Context, status int, msg string) { c.JSON(status, gin.H{"error": msg}) }
func invalid(c *gin.Context)                      { fail(c, 400, "请求参数无效") }
func denied(c *gin.Context)                       { fail(c, 403, "无权访问该会话") }
func dbError(c *gin.Context)                      { fail(c, 500, "聊天数据操作失败") }

func bind(c *gin.Context, v any) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 256<<10)
	if c.ShouldBindJSON(v) != nil {
		invalid(c)
		return false
	}
	return true
}

func (s *server) list(c *gin.Context) {
	rows, err := s.db.Query(`SELECT cm.conversation_id,coalesce(p.user_id,0),
 coalesce((SELECT max(id) FROM messages WHERE conversation_id=cm.conversation_id),0),
 (SELECT count(*) FROM messages WHERE conversation_id=cm.conversation_id AND id>cm.last_read AND user_id<>cm.user_id)
 FROM conversation_members cm LEFT JOIN conversation_members p ON cm.conversation_id<>1
 AND p.conversation_id=cm.conversation_id AND p.user_id<>cm.user_id
 WHERE cm.user_id=? ORDER BY cm.conversation_id=1 DESC,3 DESC`, c.GetInt64("uid"))
	if err != nil {
		dbError(c)
		return
	}
	defer rows.Close()
	out := []gin.H{}
	for rows.Next() {
		var id, peer, last, unread int64
		if rows.Scan(&id, &peer, &last, &unread) != nil {
			dbError(c)
			return
		}
		out = append(out, gin.H{"id": id, "peer_id": peer, "last_id": last, "unread": unread})
	}
	if rows.Err() != nil {
		dbError(c)
		return
	}
	c.JSON(200, out)
}

func (s *server) create(c *gin.Context) {
	var in struct {
		Peer int64 `json:"peer_id"`
	}
	if !bind(c, &in) {
		return
	}
	uid := c.GetInt64("uid")
	if in.Peer <= 0 || in.Peer == uid {
		invalid(c)
		return
	}
	tx, err := s.db.Begin()
	if err != nil {
		dbError(c)
		return
	}
	defer tx.Rollback()
	var ok int
	if tx.QueryRow("SELECT 1 FROM users WHERE id=? AND disabled=0", in.Peer).Scan(&ok) != nil {
		invalid(c)
		return
	}
	key := fmt.Sprintf("%d:%d", min(uid, in.Peer), max(uid, in.Peer))
	res, err := tx.Exec("INSERT OR IGNORE INTO conversations(pair_key) VALUES(?)", key)
	if err != nil {
		dbError(c)
		return
	}
	n, _ := res.RowsAffected()
	var id int64
	if tx.QueryRow("SELECT id FROM conversations WHERE pair_key=?", key).Scan(&id) != nil {
		dbError(c)
		return
	}
	if _, err = tx.Exec("INSERT OR IGNORE INTO conversation_members(conversation_id,user_id) VALUES(?,?),(?,?)", id, uid, id, in.Peer); err != nil || tx.Commit() != nil {
		dbError(c)
		return
	}
	if n > 0 {
		s.notify(uid, in.Peer)
	}
	c.JSON(200, gin.H{"id": id})
}

func (s *server) read(c *gin.Context) {
	var in struct {
		CID int64 `json:"conversation_id"`
		MID int64 `json:"message_id"`
	}
	if !bind(c, &in) {
		return
	}
	uid := c.GetInt64("uid")
	res, err := s.db.Exec(`UPDATE conversation_members SET last_read=? WHERE conversation_id=? AND user_id=? AND last_read<?
 AND EXISTS(SELECT 1 FROM messages WHERE id=? AND conversation_id=?)`, in.MID, in.CID, uid, in.MID, in.MID, in.CID)
	if err != nil {
		dbError(c)
		return
	}
	if n, _ := res.RowsAffected(); n > 0 {
		s.notify(uid, 0)
	} else {
		var ok int
		if s.db.QueryRow("SELECT 1 FROM conversation_members WHERE user_id=? AND conversation_id=? AND last_read>=?", uid, in.CID, in.MID).Scan(&ok) != nil {
			invalid(c)
			return
		}
	}
	c.JSON(200, gin.H{})
}

type message struct {
	ID         int64  `json:"id"`
	CID        int64  `json:"conversation_id"`
	UID        int64  `json:"user_id"`
	Content    string `json:"content"`
	Created    int64  `json:"created_at"`
	Reply      int64  `json:"reply_to"`
	Attachment int64  `json:"attachment_id"`
	Filename   string `json:"filename"`
	Mime       string `json:"mime"`
}

const fields = `SELECT m.id,m.conversation_id,m.user_id,m.content,m.created_at,m.reply_to,
 coalesce(m.attachment_id,0),coalesce(a.filename,''),coalesce(a.mime,'')
 FROM messages m LEFT JOIN attachments a ON a.id=m.attachment_id `

func (m *message) scan(row interface{ Scan(...any) error }) error {
	return row.Scan(&m.ID, &m.CID, &m.UID, &m.Content, &m.Created, &m.Reply, &m.Attachment, &m.Filename, &m.Mime)
}

type queryer interface{ QueryRow(string, ...any) *sql.Row }

// A zero peer denotes the shared group, never a missing conversation.
func member(c *gin.Context, db queryer, cid int64, send bool) (int64, bool) {
	uid := c.GetInt64("uid")
	var peer int64
	err := db.QueryRow(`SELECT CASE WHEN cm.conversation_id=1 THEN 0 ELSE (
 SELECT p.user_id FROM conversation_members p JOIN users u ON p.user_id=u.id
 WHERE p.conversation_id=cm.conversation_id AND p.user_id<>cm.user_id AND (NOT ? OR u.disabled=0)) END
 FROM conversation_members cm WHERE cm.user_id=? AND cm.conversation_id=?`, send, uid, cid).Scan(&peer)
	if err != nil {
		denied(c)
		return 0, false
	}
	return peer, true
}

func (s *server) messages(c *gin.Context) {
	cid, err := strconv.ParseInt(c.Query("conversation_id"), 10, 64)
	before, e := strconv.ParseInt(c.DefaultQuery("before", "0"), 10, 64)
	q := c.Query("q")
	if err != nil || e != nil || before < 0 || len(q) > 4096 {
		invalid(c)
		return
	}
	if _, ok := member(c, s.db, cid, false); !ok {
		return
	}
	sqlText := fields + "WHERE m.conversation_id=?"
	args := []any{cid}
	if before > 0 {
		sqlText += " AND m.id<?"
		args = append(args, before)
	}
	if q != "" {
		sqlText += " AND (instr(lower(m.content),lower(?)) OR instr(lower(a.filename),lower(?)))"
		args = append(args, q, q)
	}
	rows, err := s.db.Query(sqlText+" ORDER BY m.id DESC LIMIT 50", args...)
	if err != nil {
		dbError(c)
		return
	}
	defer rows.Close()
	result := []message{}
	for rows.Next() {
		var m message
		if m.scan(rows) != nil {
			dbError(c)
			return
		}
		result = append(result, m)
	}
	if rows.Err() != nil {
		dbError(c)
		return
	}
	for i, j := 0, len(result)-1; i < j; i, j = i+1, j-1 {
		result[i], result[j] = result[j], result[i]
	}
	c.JSON(200, result)
}

func (s *server) send(c *gin.Context) {
	var m message
	if !bind(c, &m) {
		return
	}
	m.UID = c.GetInt64("uid")
	if len(m.Content) > 65536 || m.Attachment < 0 || m.Reply < 0 || (m.Attachment == 0 && strings.TrimSpace(m.Content) == "") {
		invalid(c)
		return
	}
	tx, err := s.db.Begin()
	if err != nil {
		dbError(c)
		return
	}
	defer tx.Rollback()
	peer, ok := member(c, tx, m.CID, true)
	if !ok {
		return
	}
	var one int
	if m.Reply != 0 && tx.QueryRow("SELECT 1 FROM messages WHERE id=? AND conversation_id=?", m.Reply, m.CID).Scan(&one) != nil {
		invalid(c)
		return
	}
	if m.Attachment != 0 && tx.QueryRow(`SELECT 1 FROM attachments WHERE id=? AND user_id=?
 AND NOT EXISTS(SELECT 1 FROM messages WHERE attachment_id=?)`, m.Attachment, m.UID, m.Attachment).Scan(&one) != nil {
		invalid(c)
		return
	}
	res, err := tx.Exec("INSERT INTO messages(conversation_id,user_id,content,reply_to,attachment_id) VALUES(?,?,?,?,nullif(?,0))", m.CID, m.UID, m.Content, m.Reply, m.Attachment)
	if err != nil {
		dbError(c)
		return
	}
	id, err := res.LastInsertId()
	if err != nil || m.scan(tx.QueryRow(fields+"WHERE m.id=?", id)) != nil || tx.Commit() != nil {
		dbError(c)
		return
	}
	s.changed(m.UID, peer)
	c.JSON(200, m)
}

func (s *server) changed(uid, peer int64) {
	if peer == 0 {
		s.notify(0, 0)
	} else {
		s.notify(uid, peer)
	}
}

func (s *server) remove(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		invalid(c)
		return
	}
	uid := c.GetInt64("uid")
	tx, err := s.db.Begin()
	if err != nil {
		dbError(c)
		return
	}
	defer tx.Rollback()
	var cid int64
	if tx.QueryRow("SELECT conversation_id FROM messages WHERE id=? AND user_id=?", id, uid).Scan(&cid) != nil {
		fail(c, 404, "消息不存在或无权撤回")
		return
	}
	peer, ok := member(c, tx, cid, false)
	if !ok {
		return
	}
	if _, err = tx.Exec("DELETE FROM messages WHERE id=? AND user_id=?", id, uid); err != nil || tx.Commit() != nil {
		dbError(c)
		return
	}
	s.changed(uid, peer)
	c.JSON(200, gin.H{})
}
