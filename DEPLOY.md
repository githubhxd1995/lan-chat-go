# LAN Chat Go 部署指南

一台常开的主机运行服务，其他成员用浏览器访问。Windows 和 Linux 安装包均为 x86-64 架构，包含网页资源，无需另外安装 Go、Python、Node.js 或数据库。两个系统只需选一个部署。

| 主机系统 | 发布包 | 可执行文件 |
| --- | --- | --- |
| Windows x64 | `lan-chat-go-v1.0.0-windows-amd64.zip` | `lan-chat.exe` |
| Linux x86-64 | `lan-chat-go-v1.0.0-linux-amd64.tar.gz` | `lan-chat-linux-amd64` |

## 1. 准备主机

- 选择固定局域网地址，以下以 `192.168.1.100` 为例。默认端口为 TCP 1111。仅允许授权设备或网段访问，避免向公网转发。默认配置会监听所有网卡。
- 从同一 Release 下载对应系统的压缩包和 `SHA256SUMS`，核对摘要后解压到专用可写目录。程序未做操作系统代码签名。
- 服务相对**启动时工作目录**读取 `config.yaml` 和 `data/`。每次先进入同一个目录再启动。新版本安装包不包含任何现有用户、数据库、证书或私钥。

## 2. 启动

### Windows PowerShell

在下载目录打开 PowerShell。执行前两行后核对哈希，匹配后再解压。

```powershell
Get-FileHash .\lan-chat-go-v1.0.0-windows-amd64.zip -Algorithm SHA256
Get-Content .\SHA256SUMS
Expand-Archive .\lan-chat-go-v1.0.0-windows-amd64.zip -DestinationPath "$HOME\Applications"
Set-Location "$HOME\Applications\lan-chat-go"
Copy-Item config.example.yaml config.yaml
notepad.exe config.yaml
.\lan-chat.exe
```

### Linux

```bash
grep 'linux-amd64.tar.gz$' SHA256SUMS | sha256sum --check
mkdir -p "$HOME/apps"
tar -xzf lan-chat-go-v1.0.0-linux-amd64.tar.gz -C "$HOME/apps"
cd "$HOME/apps/lan-chat-go"
chmod 700 .
cp config.example.yaml config.yaml
# 先编辑 config.yaml，再启动
./lan-chat-linux-amd64
```

以上复制配置的步骤仅用于首次安装。运行后保持窗口打开，按 Ctrl+C 停止。Linux 可在初次设置完账号后使用下文的 systemd 配置。

## 3. 配置与 HTTPS

```yaml
listen: "192.168.1.100:1111"
data_dir: data
max_mb: 16
cert_file: ""
key_file: ""
disable_x_media: true
```

替换成主机真实内网 IP。仅本机试用可以填 `127.0.0.1:1111`。单个附件限制为 1 至 64 MiB，建议小团队先用 16。可通过 `-config 文件路径` 指定其他配置，修改后需重启。

- 推荐使用公司签发的 TLS 证书，证书 SAN 要覆盖实际访问的 IP 或主机名。将 PEM 证书链和私钥的路径分别填入 cert_file 和 key_file，确保服务账号可读。
- 两项都留空时，首次运行会在 data 中创建 server.crt 和 server.key，证书有效期一年，包含生成时发现的局域网 IP。客户端可能提示不受信任。通过可信渠道核对控制台打印的 SHA-256 指纹，再由 IT 按公司政策配置证书信任。不要分发私钥或忽略浏览器警告。地址变化或证书过期时应更换证书。
- 普通聊天不需要公网。上面的示例关闭了 X 媒体提取，原始配置模板默认允许用户手动点击提取。该功能会将公开帖子编号发送给 FxTwitter，需要服务端访问 api.fxtwitter.com、pbs.twimg.com 和 video.twimg.com。

## 4. 创建账号和验收

1. 控制台首次显示账号 admin 和随机密码，登录后立即修改并妥善保存。也可在首次启动之前通过安全环境变量 LANCHAT_ADMIN_PASSWORD 提供初始密码，长度 8 至 256 字节。已有用户时该变量无效。不要把密码放进 Git 或日志。
2. 在浏览器打开 `https://192.168.1.100:1111`，管理员进入「管理工作区」创建成员。用另一台电脑登录独立账号，确认群聊、私聊、图片、视频和文件收发正常。群聊历史在保留期内对新成员可见。
3. 在未登录窗口确认无法打开附件。断开公网、保留局域网后刷新页面，确认仍能聊天。仅在个人设备勾选「记住密码」，最长保持登录 30 天，页面不会因闲置退出。
4. 若其他电脑无法访问，检查监听 IP、端口占用、防火墙、无线客户端隔离和证书 SAN。若升级后出现全新管理员密码，请先停服检查工作目录和 data_dir，避免在空库中继续操作。

## 5. Linux 后台运行（可选）

先在终端完成首次登录并更换密码，停掉前台进程。在同一账户下新建 `~/.config/systemd/user/lan-chat.service`。

```ini
[Unit]
Description=LAN Chat Go
After=network-online.target

[Service]
WorkingDirectory=%h/apps/lan-chat-go
ExecStart=%h/apps/lan-chat-go/lan-chat-linux-amd64
Restart=on-failure
RestartSec=5
UMask=0077
NoNewPrivileges=true

[Install]
WantedBy=default.target
```

```bash
systemctl --user daemon-reload
systemctl --user enable --now lan-chat.service
systemctl --user status lan-chat.service
```

用户服务通常随用户登录启动。停止用 `systemctl --user stop lan-chat.service`。

## 6. Docker Compose（需源码）

从源码根目录操作。准备与宿主机地址匹配的证书和私钥，放到 deploy/certs/server.crt 与 deploy/certs/server.key，确保容器 UID 65532 可以读取。检查 deploy/config.yaml 和端口映射。首次构建需要下载镜像与 Go 依赖。

```bash
docker compose -f deploy/compose.yaml up --build -d
docker compose -f deploy/compose.yaml logs chat
```

初始密码可能出现在容器日志，注意限制访问并及时修改。数据保存在 chat-data 命名卷。备份前停止服务，不要删除数据卷。

## 7. 数据、备份与升级

SQLite 数据库 `data/lanchat.db` 包含账号、会话、消息、头像和附件。HTTPS 保护传输，服务器上的消息及附件未做端到端加密。默认保留 7 天，运行时和启动时都会清理过期记录，缩短期限可能立即删除数据。

1. 停止服务。将整个数据目录、实际配置、证书和密钥备份到仅管理员可访问的加密位置。不要把备份、数据库或私钥上传到 GitHub。
2. 在另一目录解压新版。确认校验值，保留旧程序，只替换原目录里的可执行文件。不要覆盖配置，不要更改工作目录。
3. 重新启动，核对账号、旧消息和附件。若需回滚，先停服，再恢复与旧程序配套的数据库备份，避免用旧程序直接操作已升级的库。
