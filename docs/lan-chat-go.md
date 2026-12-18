# EI3247/lan-chat 后端迁移到 Go

[上游项目](https://github.com/EI3247/lan-chat)采用 MIT 许可，前端是原生 HTML、CSS 和 JavaScript。若沿用页面，建议先用原前端验证 Go 的登录、历史消息和实时收发，再处理网盘和管理后台。复用代码时保留原版权与许可声明。

## 需要兼容的接口

- [登录与身份](https://github.com/EI3247/lan-chat/blob/main/app/main.py#L789-L953)涉及 `GET /api/config`、`POST /api/login`、`GET /api/join-token`、`POST /api/join`、`GET /api/me`。恢复身份时还需处理临时账号的数据合并。
- [历史和发言](https://github.com/EI3247/lan-chat/blob/main/app/main.py#L1033-L1106)共用 `/api/messages`。GET 支持 before、after、around、start、end、limit、scope。POST 写库后才通过 WebSocket 推送 `{"type":"message","message":…}`。按消息 ID 去重，避免发送者重复显示。
- [实时通道](https://github.com/EI3247/lan-chat/blob/main/app/main.py#L1509-L1555)为 `/ws`，读取 `lanchat_auth` Cookie，缺失时可用 `GET /api/ws-token` 返回的令牌。保留 JSON 心跳及 `p2p_*` 定向信令。若限定四人使用，应在加入、连接与重连时验证成员身份，拒绝匿名订阅。
- [上传](https://github.com/EI3247/lan-chat/blob/main/app/main.py#L1107-L1216)包含普通上传和分块会话。若只实现文字群聊，应同步隐藏未支持的前端入口。

## 旧数据与验收

[SQLite 初始化和增量迁移](https://github.com/EI3247/lan-chat/blob/main/app/main.py#L132-L231)使用 `chat.db`，包含 settings、users、messages、files。用户、消息和文件 ID 均为文本。建表后还会增加 id_code、secret_hash、private、reply_to_id、pinned 等字段及部分唯一索引。个人密码哈希依赖 SECRET_KEY，迁移时需保留密钥及原派生算法。备份整个 data 目录，先在副本验证。

**private=1 表示仅本人可见**，不要当成两人私聊。用两个账号和同一账号的两个浏览器测试历史、搜索、附件访问、撤回恢复和实时推送，确保另一账号看不到私人内容。

以上为上游 main 分支源码静态核对，未固定提交或联调。Cookie 签名、历史库版本、旧文件路径及客户端异常响应兼容性仍需实测。

## 建议的 Go 首版

按新部署、单实例、保留原界面、允许重新登录估算。一名熟悉 Go 和 Web 前端的开发者，约 1～2 个工作日验证登录、双浏览器收发和刷新回查，累计 3～5 个工作日完成固定成员群聊、基础附件、重连和权限测试。若追求全量功能兼容，预留 2～4 周再根据接口测试调整。以上是工作量判断，不含端到端加密、真正的两人私聊或正式安全审计。

- 使用 net/http、embed、SQLite 和 WebSocket 库，复用[原网页入口](https://github.com/EI3247/lan-chat/blob/main/app/main.py#L750-L790)。保留标题转义及配置注入。页面可内嵌，数据库和附件继续放可写的数据目录。
- [发送消息的处理逻辑](https://github.com/EI3247/lan-chat/blob/main/app/main.py#L1092-L1107)还处理管理暗号。新部署建议移除该入口，管理员独立认证。WebSocket 在验证会话和来源后才允许订阅，退出或移除成员时断开旧连接。
- 可暂缓网盘、分片续传、P2P 直传、HEIF 和视频缩略图。若完整保留[预览功能](https://github.com/EI3247/lan-chat/blob/main/app/main.py#L463-L545)，应评估 Go 图像库及外部 FFmpeg 依赖。同步替换 Docker 启动命令和旧 Python 维护脚本，避免上游更新覆盖改造。
- [上游的隐私限制](https://github.com/EI3247/lan-chat#readme)仍适用。HTTPS 保护网络传输，不能阻止有主机权限的人读取明文数据库和附件。若要求主机也读不到正文，先确定浏览器端的密钥管理和历史恢复方案，再决定是否保留服务端搜索与预览。
