package main

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"gopkg.in/yaml.v3"
	"lanchat/internal/auth"
	"lanchat/internal/chat"
	"lanchat/internal/database"
	"lanchat/web"
)

type config struct {
	Listen     string `yaml:"listen"`
	Data       string `yaml:"data_dir"`
	Cert       string `yaml:"cert_file"`
	Key        string `yaml:"key_file"`
	LegacyLock int    `yaml:"lock_minutes"` // Accepted for older config files only.
	Max        int    `yaml:"max_mb"`
	DisableX   bool   `yaml:"disable_x_media"`
}

func routes(db *sql.DB, cfg config) http.Handler {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.SetTrustedProxies(nil)
	r.Use(func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		c.Header("Referrer-Policy", "no-referrer")
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("Cross-Origin-Resource-Policy", "same-origin")
		c.Header("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' blob: data:; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
		if origin := c.GetHeader("Origin"); origin != "" && origin != "https://"+c.Request.Host && !(c.Request.TLS == nil && origin == "http://"+c.Request.Host) {
			fail(c, 403, "请求来源无效")
			return
		}
		if c.Request.URL.Path != "/api/upload" && c.Request.URL.Path != "/api/avatar" {
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 128<<10)
		}
		c.Next()
	})
	api := r.Group("", auth.Required(db))
	kick := chat.Register(api, db, auth.Valid)
	auth.Register(r, api, db, kick)
	registerFiles(api, db, cfg.Max)
	if !cfg.DisableX {
		registerX(api, cfg.Max, mediaClient())
	}
	api.GET("/api/config", func(c *gin.Context) {
		var days int
		if db.QueryRow("SELECT value FROM settings WHERE key='retention_days'").Scan(&days) != nil {
			fail(c, 500, "配置读取失败")
			return
		}
		c.JSON(200, gin.H{"retention_days": days, "max_mb": cfg.Max, "x_media": !cfg.DisableX})
	})
	api.PATCH("/api/config", func(c *gin.Context) {
		if !c.GetBool("admin") {
			fail(c, 403, "无权修改")
			return
		}
		var v struct {
			Days int `json:"retention_days"`
		}
		if c.ShouldBindJSON(&v) != nil || v.Days < 1 || v.Days > 365 {
			fail(c, 400, "保留天数应为 1 至 365")
			return
		}
		if _, e := db.Exec("UPDATE settings SET value=? WHERE key='retention_days'", v.Days); e != nil {
			fail(c, 500, "保存失败")
			return
		}
		cleanup(db)
		chat.Refresh()
		c.JSON(200, gin.H{})
	})
	assets := gin.WrapH(web.Handler())
	for _, p := range []string{"/", "/app.js", "/style.css"} {
		r.GET(p, assets)
	}
	return r
}
func cleanup(db *sql.DB) {
	changed, e := database.Cleanup(db)
	if e != nil {
		log.Print("清理失败 ", e)
	}
	if changed {
		chat.Refresh()
	}
}
func initDB(cfg config) (*sql.DB, error) {
	db, e := database.Open(filepath.Join(cfg.Data, "lanchat.db"))
	if e != nil {
		return nil, e
	}
	if e = upgradeMedia(db); e != nil {
		db.Close()
		return nil, e
	}
	if _, e = db.Exec("INSERT OR IGNORE INTO settings VALUES('retention_days',7)"); e != nil {
		db.Close()
		return nil, e
	}
	var n int
	if e = db.QueryRow("SELECT count(*) FROM users").Scan(&n); e != nil {
		db.Close()
		return nil, e
	}
	if n == 0 {
		password := os.Getenv("LANCHAT_ADMIN_PASSWORD")
		random := password == ""
		if random {
			password = rand.Text()[:20]
		}
		if e = auth.Bootstrap(db, password); e != nil {
			db.Close()
			return nil, e
		}
		if random {
			fmt.Printf("首次登录 admin，随机密码 %s，请登录后修改并妥善保管。\n", password)
		}
	}
	return db, nil
}
func run() error {
	file := flag.String("config", "config.yaml", "YAML 配置文件")
	flag.Parse()
	cfg := config{Listen: ":1111", Data: "data", Max: 16}
	f, e := os.Open(*file)
	if e == nil {
		defer f.Close()
		dec := yaml.NewDecoder(f)
		dec.KnownFields(true)
		if e = dec.Decode(&cfg); e != nil {
			return e
		}
	} else if !os.IsNotExist(e) || *file != "config.yaml" {
		return e
	}
	if cfg.Max < 1 || cfg.Max > 64 || strings.ContainsAny(cfg.Data, "?#") {
		return errors.New("请检查 max_mb 和 data_dir")
	}
	if e = os.MkdirAll(cfg.Data, 0700); e != nil {
		return e
	}
	pair, e := certificates(cfg)
	if e != nil {
		return e
	}
	ln, e := net.Listen("tcp", cfg.Listen)
	if e != nil {
		return e
	}
	defer ln.Close()
	db, e := initDB(cfg)
	if e != nil {
		return e
	}
	defer db.Close()
	srv := &http.Server{Handler: routes(db, cfg), TLSConfig: &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12}, ReadHeaderTimeout: 8 * time.Second, ReadTimeout: 2 * time.Minute, WriteTimeout: 2 * time.Minute, IdleTimeout: 90 * time.Second}
	cleanup(db)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	host, port, _ := net.SplitHostPort(cfg.Listen)
	if host == "" || host == "0.0.0.0" || host == "::" {
		for _, ip := range localIPs() {
			if ip.To4() != nil {
				fmt.Printf("https://%s\n", net.JoinHostPort(ip.String(), port))
			}
		}
	} else {
		fmt.Printf("https://%s\n", cfg.Listen)
	}
	done := make(chan error, 1)
	go func() { done <- srv.ServeTLS(ln, "", "") }()
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			grace, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			return srv.Shutdown(grace)
		case e := <-done:
			return e
		case <-tick.C:
			cleanup(db)
		}
	}
}
func main() {
	if e := run(); e != nil {
		log.Fatal(e)
	}
}
