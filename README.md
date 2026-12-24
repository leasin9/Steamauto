# Steamauto (Go 重构版 · Steam + 悠悠有品)

专为云服务器部署重构的纯 Go 单二进制版本，**零外部依赖、内置 HTTPS Web 控制台、一次性链接授权设备**，默认聚焦 **Steam + 悠悠有品 (UU)**，所有登录与配置均可直接在 Web 控制台完成。

## 核心特性

1. **单二进制部署**：100% Go 标准库实现（无 CGO、无 Python 运行时），内置前端静态资源，支持直接交叉编译到 Linux 云服务器（amd64 / arm64）。
2. **默认 Steam + 悠悠有品**：
   - Steam Protobuf 协议登录、JWT 令牌缓存、`refresh_token` 自动续期、Steam Guard 2FA 与移动确认 (`mobileconf`) 自动处理。
   - 悠悠有品手机号短信登录（自动兼容验证码 & 上行短信）与 Token 登录。
   - **默认启用**：悠悠有品自动发货 (`uu_auto_accept`) + 悠悠饰品看板只读同步 (`monitor_sync`)。
   - **可选启用**：悠悠自动上架出租（含定时改价、自动 0CD）、悠悠自动上架出售、Steam 自动接受礼物报价、多渠道消息通知（飞书 / 钉钉 / Telegram / Server酱 / Bark / Webhook）。
3. **HTTPS 与设备授权**：
   - 启动时自动检测云服务器公网 IP（也可通过 `--public-ip` 指定），自动生成包含该公网 IP SAN 的自签名 HTTPS 证书（也支持 `--tls-cert` / `--tls-key` 指定自定义证书）。
   - 控制台、静态资源和 API 默认拒绝访问。只有授权链接的打开和兑换入口对外开放。
   - 仅服务器上的 `./steamauto auth-link` 命令可生成一次性链接。启动、重启和 Web 控制台都不会生成链接。授权只对打开链接的浏览器生效，共用 IP 的其他设备仍需单独授权。
4. **纯 Web 控制台登录与配置**：无需手动编辑配置文件或命令行交互，启动后打开控制台即可完成 Steam 登录、悠悠有品登录、所有任务配置、查看实时日志与饰品看板。

## 换电脑开始开发

安装 Git、Go 1.27.5（见 `go.mod`）和 Make。以下命令适用于 macOS 或 Linux，Windows 可在 WSL 中运行。先配置有仓库访问权限的 GitHub SSH 密钥。

```bash
git clone git@github.com:leasin9/Steamauto.git
cd Steamauto
go test ./...
make dev
```

打开第二个终端，在同一个仓库目录执行 `make dev-link`，使用输出的一次性链接打开控制台。开发服务只监听 `127.0.0.1:8443`，初次访问会使用本机自签名证书。按 Ctrl+C 停止开发服务。

前端位于 `internal/web/static/`，由 Go 嵌入，无需安装 Node。修改后重启 `make dev`。本机开发数据保存在 `data/dev/`，新克隆默认不含任何账号。测试和编译无需登录。调试时避免与生产服务同时对相同账号执行交易任务。

### 多台电脑同步源码

每次开始开发前先执行 `git pull --ff-only`。日常开发只需要 Git 和 Go，以下发布步骤还需要 Python 3.9+、Gitleaks 8.30+ 和 SSH。macOS 可用 `brew install gitleaks`。仅在要执行同步的电脑上配置，使用自己的 GitHub noreply 邮箱和服务器 SSH 别名。

```bash
git config --local user.name "你的 GitHub 用户名"
git config --local user.email "你的 GitHub 隐私邮箱"
git config --local steamauto.ssh "你的服务器SSH别名"
```

确认 SSH 别名可免交互登录，远端账号可写 `/srv/steamauto-source`。不要把私钥、登录状态或生产数据复制进源码目录。

```bash
git status
git add -p
# 新增文件请逐个 git add
git diff --cached
git commit -m "说明改动"
make sync-check
make sync
```

- `make sync-check` 拉取远端基准，检查待推送提交和干净副本，运行 Go 测试及构建。扫描无法替代人工检查。
- `make sync` 重复检查，快进推送 master 到 GitHub，再通过 SSH 传输同一提交的独立 Git 工作副本，校验 SHA-256 后切换 `/srv/steamauto-source/current`。也可以用 `STEAMAUTO_SSH` 指定 SSH 目标。
- 服务器仅接收源码及其 Git 历史，不需要安装 Git。旧副本保留在 `releases/<提交号>`。同步不会重启服务或改动生产数据。若 GitHub 成功而服务器传输失败，排除故障后可重跑 `make sync`。
- 推送被拒时先检查远端变化。不要强推，也不要使用 `git push --all` 发布本地备份分支。若扫描发现敏感信息，需从未发布的提交历史中清除后再同步。

## 快速编译与部署

### 1. 编译 Linux 二进制（在本地或服务器）

```bash
# 编译 Linux x86_64 静态二进制
make build-linux

# 或编译 Linux ARM64
make build-linux-arm64
```

将 `dist/steamauto-linux-amd64` 上传到云服务器（例如 `/opt/steamauto/steamauto`）并赋予执行权限：

```bash
chmod +x /opt/steamauto/steamauto
```

### 2. 防火墙放行端口

在云服务器安全组 / 防火墙放行 `8443/tcp`（或你通过 `--listen` 指定的端口）。

### 3. 启动服务

```bash
cd /opt/steamauto
./steamauto --listen :8443 --data-dir ./data
```

启动后终端会打印控制台地址和生成授权链接的命令。未授权的浏览器直接访问控制台会收到 `403`。

### 4. 在服务器上为每台设备生成链接

保持服务运行，在服务器的另一个终端中使用相同的数据目录。

```bash
cd /opt/steamauto
./steamauto auth-link --data-dir ./data --note "我的手机"
```

用目标设备常用的浏览器打开完整链接（包括 `#` 后的内容）。浏览器会自动保存授权并跳转到控制台。以后直接打开控制台首页即可。请妥善保管未使用的链接，避免在其他浏览器中预先打开。

- 每条链接只能使用一次，默认有效期为 15 分钟。可用 `--ttl 30` 改为 30 分钟。`--note` 是可选的设备备注。
- 链接到期不影响已授权设备。授权记录和未过期链接保存在数据目录的 `devices.json`，服务重启或升级时请保留该目录。升级自旧版时，IP 白名单、私密链接和旧会话全部失效。
- 授权跟随浏览器配置和站点地址。浏览器 Cookie 有效期为一年，每次打开首页会续期。切换 Wi-Fi 或移动网络无需重新授权。清除 Cookie、更换浏览器、退出无痕模式或更换访问主机后需要新链接。
- 在控制台「授权」页可查看和撤销设备。撤销当前浏览器后，需重新生成链接才能再次访问。
- 自签名证书可能触发浏览器警告。需要免证书配置时，使用受浏览器信任且匹配访问地址的 HTTPS 证书。

### 5. systemd 后台托管（推荐）

参考 `deploy/steamauto.service`：

```bash
sudo cp deploy/steamauto.service /etc/systemd/system/steamauto.service
sudo systemctl daemon-reload
sudo systemctl enable --now steamauto
sudo journalctl -u steamauto -f
```

### 6. Docker 部署

```bash
docker build -f deploy/Dockerfile -t steamauto:go .
docker run -d --name steamauto \
  -p 8443:8443 \
  -v $(pwd)/data:/app/data \
  -e STEAMAUTO_PUBLIC_IP=<你的公网IP> \
  steamauto:go

docker exec steamauto /app/steamauto auth-link --data-dir /app/data --note "我的手机"
```

## 常用启动参数与环境变量

| 参数 | 环境变量 | 默认值 | 说明 |
| --- | --- | --- | --- |
| `--listen` | `STEAMAUTO_LISTEN` | `:8443` | HTTPS 监听地址 |
| `--public-ip` | `STEAMAUTO_PUBLIC_IP` | 自动检测 | 服务器公网 IP（写入证书 SAN 与授权链接） |
| `--data-dir` | `STEAMAUTO_DATA_DIR` | `data` | 配置、证书、会话、设备授权和日志存储目录 |
| `--tls-cert` | `STEAMAUTO_TLS_CERT` | 空 | 自定义 TLS 证书路径（留空则自动生成自签名证书） |
| `--tls-key` | `STEAMAUTO_TLS_KEY` | 空 | 自定义 TLS 私钥路径 |
