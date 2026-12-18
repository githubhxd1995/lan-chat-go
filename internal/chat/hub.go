package chat

import (
	"database/sql"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

type client struct {
	uid             int64
	conn            *websocket.Conn
	refresh, online chan struct{}
}

type hub struct {
	mu      sync.Mutex
	clients map[*client]struct{}
}

// Clients re-fetch current state, so at most one pending event of each kind is needed.
func signal(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

func (h *hub) membership(cl *client, join bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if join {
		h.clients[cl] = struct{}{}
	} else {
		delete(h.clients, cl)
	}
	for c := range h.clients {
		signal(c.online)
	}
}

func (h *hub) ids() []int64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	unique := make(map[int64]bool)
	ids := []int64{}
	for c := range h.clients {
		if !unique[c.uid] {
			unique[c.uid] = true
			ids = append(ids, c.uid)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

func (h *hub) notify(a, b int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.clients {
		if a == 0 || c.uid == a || c.uid == b {
			signal(c.refresh)
		}
	}
}

func (h *hub) kick(uid int64) {
	h.mu.Lock()
	var targets []*client
	for c := range h.clients {
		if c.uid == uid {
			targets = append(targets, c)
		}
	}
	h.mu.Unlock()
	for _, c := range targets {
		c.conn.Close()
	}
}

func (s *server) socket(c *gin.Context) {
	uid := c.GetInt64("uid")
	token, _ := c.Cookie("session")
	up := websocket.Upgrader{HandshakeTimeout: 5 * time.Second}
	conn, err := up.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	cl := &client{uid, conn, make(chan struct{}, 1), make(chan struct{}, 1)}
	s.membership(cl, true)
	defer s.membership(cl, false)
	if !s.valid(s.db, token, uid) {
		return
	}
	conn.SetReadLimit(1024)
	reset := func(string) error { return conn.SetReadDeadline(time.Now().Add(65 * time.Second)) }
	conn.SetPongHandler(reset)
	reset("")
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}()
	tick := time.NewTicker(25 * time.Second)
	defer tick.Stop()
	for {
		var event gin.H
		select {
		case <-done:
			return
		case <-tick.C:
			if !s.valid(s.db, token, uid) || conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(5*time.Second)) != nil {
				return
			}
			continue
		case <-cl.refresh:
			event = gin.H{"type": "refresh"}
		case <-cl.online:
			event = gin.H{"type": "online", "ids": s.ids()}
		}
		conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if conn.WriteJSON(event) != nil {
			return
		}
	}
}

type server struct {
	hub
	db    *sql.DB
	valid func(*sql.DB, string, int64) bool
}

func Register(api *gin.RouterGroup, db *sql.DB, valid func(*sql.DB, string, int64) bool) func(int64) {
	s := &server{hub{clients: make(map[*client]struct{})}, db, valid}
	api.GET("/ws", s.socket)
	api.GET("/api/conversations", s.list)
	api.POST("/api/conversations", s.create)
	api.POST("/api/read", s.read)
	api.GET("/api/messages", s.messages)
	api.POST("/api/messages", s.send)
	api.DELETE("/api/messages/:id", s.remove)
	active.Store(&s.hub)
	return s.kick
}

var active atomic.Pointer[hub]

// Refresh tells clients to refetch after app-wide changes such as retention cleanup.
func Refresh() {
	if h := active.Load(); h != nil {
		h.notify(0, 0)
	}
}
