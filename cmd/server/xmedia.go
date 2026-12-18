package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

const fxBase = "https://api.fxtwitter.com/2/status/"

var postID = regexp.MustCompile(`^[1-9][0-9]{0,19}$`)

// No arbitrary URL proxy, redirects, cookies or client credentials.
func publicAddr(addr netip.Addr) bool {
	ip := addr.Unmap()
	return ip.IsGlobalUnicast() && !ip.IsPrivate() && !ip.IsLoopback() && !ip.IsLinkLocalUnicast() &&
		!netip.MustParsePrefix("100.64.0.0/10").Contains(ip) && !netip.MustParsePrefix("64:ff9b::/96").Contains(ip)
}
func mediaClient() *http.Client {
	dialer := new(net.Dialer)
	dialer.Timeout = 10 * time.Second
	tr := &http.Transport{IdleConnTimeout: 30 * time.Second, ResponseHeaderTimeout: 15 * time.Second}
	tr.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil || port != "443" || (host != "api.fxtwitter.com" && host != "pbs.twimg.com" && host != "video.twimg.com") {
			return nil, fmt.Errorf("invalid media destination")
		}
		ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if err != nil {
			return nil, err
		}
		for _, ip := range ips {
			if !publicAddr(ip) {
				continue
			}
			conn, e := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			if e == nil {
				return conn, nil
			}
		}
		return nil, fmt.Errorf("media host unreachable")
	}
	return &http.Client{Transport: tr, Timeout: 60 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

type fxFormat struct {
	URL, Container, Codec string
	Bitrate, Size         int64
}
type fxItem struct {
	Type, URL string
	Formats   []fxFormat
}
type fxResponse struct {
	Status struct {
		ID    string
		Media struct{ All, Photos, Videos []fxItem }
	}
}

func trustedMedia(raw string) bool {
	u, e := url.Parse(raw)
	return e == nil && u.Scheme == "https" && u.User == nil && (u.Host == "pbs.twimg.com" || u.Host == "video.twimg.com") && u.Path != "" && u.Fragment == ""
}

func (item fxItem) sources(limit int64) []string {
	var result []string
	seen := map[string]bool{}
	add := func(raw string) {
		if trustedMedia(raw) && !seen[raw] && len(result) < 5 {
			result = append(result, raw)
			seen[raw] = true
		}
	}
	if item.Type == "video" || item.Type == "gif" {
		sort.SliceStable(item.Formats, func(i, j int) bool { return item.Formats[i].Bitrate > item.Formats[j].Bitrate })
		for _, f := range item.Formats {
			if f.Container == "mp4" && (f.Codec == "h264" || f.Codec == "") && f.Size <= limit {
				add(f.URL)
			}
		}
	}
	add(item.URL)
	return result
}

type xTicket struct {
	owner   int64
	expires time.Time
	sources []string
}
type xImporter struct {
	client  *http.Client
	max     int64
	slots   chan struct{}
	mu      sync.Mutex
	pending map[string]xTicket
}

func registerX(api *gin.RouterGroup, maxMB int, client *http.Client) {
	x := &xImporter{client: client, max: int64(maxMB) << 20, slots: make(chan struct{}, 3), pending: map[string]xTicket{}}
	group := api.Group("/api/x", func(c *gin.Context) {
		select {
		case x.slots <- struct{}{}:
			defer func() { <-x.slots }()
			c.Next()
		default:
			fail(c, 429, "正在提取其他文件，请稍后再试")
		}
	})
	group.POST("/resolve", x.resolve)
	group.POST("/media", x.download)
}
func (x *xImporter) get(ctx context.Context, raw string, limit int64) ([]byte, int) {
	req, err := http.NewRequestWithContext(ctx, "GET", raw, nil)
	if err != nil {
		return nil, 502
	}
	req.Header.Set("User-Agent", "LANChatGo/1.0")
	r, err := x.client.Do(req)
	if err != nil {
		return nil, 502
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return nil, r.StatusCode
	}
	if r.ContentLength > limit {
		return nil, 413
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil {
		return nil, 502
	}
	if int64(len(data)) > limit {
		return nil, 413
	}
	return data, 200
}

func (x *xImporter) resolve(c *gin.Context) {
	var in struct{ ID string }
	if c.ShouldBindJSON(&in) != nil || !postID.MatchString(in.ID) {
		fail(c, 400, "无效的 X 帖子编号")
		return
	}
	data, status := x.get(c.Request.Context(), fxBase+in.ID, 2<<20)
	var r fxResponse
	if status == 429 {
		fail(c, 429, "解析服务限流，请稍后重试")
		return
	}
	if status == 403 || status == 404 {
		fail(c, 404, "帖子不可访问，可能已删除或受保护")
		return
	}
	if status != 200 || json.Unmarshal(data, &r) != nil {
		fail(c, 502, "无法访问 FxTwitter，请检查服务器外网连接或稍后重试")
		return
	}
	if r.Status.ID != in.ID {
		fail(c, 404, "未找到公开帖子")
		return
	}
	m := r.Status.Media
	items := m.All
	if len(items) == 0 {
		items = append(m.Photos, m.Videos...)
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	now := time.Now()
	for k, t := range x.pending {
		if !now.Before(t.expires) {
			delete(x.pending, k)
		}
	}
	if len(x.pending) >= 128 {
		fail(c, 429, "待处理请求过多，请稍后重试")
		return
	}
	result := []gin.H{}
	for _, item := range items {
		if item.Type != "photo" && item.Type != "video" && item.Type != "gif" {
			continue
		}
		sources := item.sources(x.max)
		if len(sources) == 0 {
			continue
		}
		token := rand.Text()
		x.pending[token] = xTicket{c.GetInt64("uid"), now.Add(5 * time.Minute), sources}
		result = append(result, gin.H{"type": item.Type, "token": token})
		if len(result) == 4 {
			break
		}
	}
	if len(result) == 0 {
		fail(c, 404, "该帖子没有可提取的公开图片或视频")
		return
	}
	c.JSON(200, result)
}
func (x *xImporter) download(c *gin.Context) {
	var in struct{ Token string }
	if c.ShouldBindJSON(&in) != nil {
		fail(c, 400, "无效请求")
		return
	}
	x.mu.Lock()
	t, ok := x.pending[in.Token]
	if ok && t.owner == c.GetInt64("uid") {
		delete(x.pending, in.Token)
	} else {
		ok = false
	}
	x.mu.Unlock()
	if !ok || time.Now().After(t.expires) {
		fail(c, 404, "请求已失效，请重新提取")
		return
	}
	tooLarge := false
	for _, src := range t.sources {
		data, status := x.get(c.Request.Context(), src, x.max)
		if status == 413 {
			tooLarge = true
		}
		if status != 200 {
			continue
		}
		typ := safeType(data)
		if strings.HasPrefix(typ, "video/") || strings.HasPrefix(typ, "image/") {
			c.Header("Content-Disposition", "attachment")
			c.Data(200, typ, data)
			return
		}
	}
	if tooLarge {
		fail(c, 413, fmt.Sprintf("文件超过 %d MB", x.max>>20))
		return
	}
	fail(c, 502, "文件不可用或服务器无法访问 X 媒体站点")
}
