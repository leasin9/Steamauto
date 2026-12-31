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

## 悠悠短租定价

首次上架和定时改价使用同一规则。程序按平台默认顺序读取市场报价，按原有押金范围筛选。有效短租报价不足 10 条时继续翻页，最多读取 10 页。取已读取报价中最低的 10 条，同价挂单分别计数。

从高到低排列，从第 3 条与第 4 条开始比较。相邻价格下降至少 2 分、且跌幅达到较高价格的 15% 时，在第一次这样的下降前取价，再减 1 分。没有符合条件的下降或不足 4 条时，取最低价减 1 分。日租金最低 1 分，已启用的固定租金比例下限仍生效。没有有效短租报价或押金样本时跳过。

例如，报价依次为 50、19、12、11、10、10、10、9、9、7 分时，跳过前两处价差，从 12 分开始比较。9 分降至 7 分时跌幅超过 15%，最终短租为每天 8 分。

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
