# V1 implementation contract
Module lanchat. Gin. JSON lower snake case. Errors {"error":"中文"}. All IDs integer, Unix seconds. Success {} unless specified. Go packages register functions below. DB SQLite maxOpenConns=1, close rows before next queries. Main handles same-origin, TLS, files, config, DB. api is authenticated group with no prefix. c.GetInt64("uid"). All POST/PATCH JSON except multipart.
## auth
auth.Register(r *gin.Engine,api *gin.RouterGroup,db *sql.DB,kick func(int64))
auth.Required(db *sql.DB) gin.HandlerFunc
auth.Bootstrap(db *sql.DB,password string) error (admin username admin, only create if empty)
auth.Valid(db *sql.DB,token string,uid int64) bool (raw cookie "session")
POST /api/login {username,password,remember?:boolean} -> user. POST /api/logout. GET /api/me -> user. GET /api/users -> [user] incl self. user={id,username,nickname,admin:bool,disabled:bool,avatar:string URL or empty}
PATCH /api/profile {nickname?,password?,old_password?} . POST /api/admin/users {username,nickname,password}. PATCH /api/admin/users/:id {disabled:bool}. DELETE /api/admin/users/:id (soft disable).
## chat
chat.Register(api *gin.RouterGroup, db *sql.DB,valid func(*sql.DB,string,int64)bool) func(int64) returns kick. WS GET /ws same cookie, send {"type":"refresh"} on changes to affected users, {"type":"online","ids":[1,2]} on connect/disconnect. Client refetch, no WS message content.
GET /api/conversations -> [{id,peer_id (0 group),last_id,unread}] incl group id 1. POST /api/conversations {peer_id} -> {id}. POST /api/read {conversation_id,message_id}
GET /api/messages?conversation_id=1&before=...&q=... -> [message] last 50 ascending. POST /api/messages {conversation_id,content,reply_to?,attachment_id?} -> message. DELETE /api/messages/:id own only (withdraw + remove). message={id,conversation_id,user_id,content,created_at,reply_to (id or 0),attachment_id (or 0),filename,mime}. 
## main 
POST /api/upload multipart file -> {id,filename,mime}, GET /api/files/:id inline safe image else download. POST /api/avatar multipart file. GET /api/config -> {retention_days,max_mb,x_media}. PATCH /api/config {retention_days:1..365} admin. 

## X 媒体
当 GET /api/config 返回 x_media=true 时可用。必须登录。
- POST /api/x/resolve {"id":"123"} 返回 [{type,token}]，最多四项，仅传十进制帖子编号。
- POST /api/x/media {"token":"…"} 返回媒体字节或 JSON 错误。凭据与当前用户绑定，五分钟内可用一次。发送时复用普通附件上传和消息发送接口。
