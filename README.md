# XFRPC

带 HTTPS 管理面板的 TCP 内网穿透工具。服务端和客户端使用同一份 `xfrpc` 二进制，通过子命令选择运行方式。

- 原生 **VLESS + TLS**：无需额外进程，校验证书，支持私有 CA 或公共证书。
- **VLESS + REALITY / XTLS Vision**：接入 Xray，初始化时生成配对配置，可由 XFRPC 托管并自动重启 Xray。
- Web 管理客户端、在线状态与端口映射；配置落盘并即时应用；端口绑定失败保留原映射。
- 客户端主动连接服务端，无需内网开放入站端口；心跳、指数退避重连、每客户端最多 256 条待建立或活动转发连接。
- Windows 原生服务：延迟自动启动、LocalService 账户、失败恢复、滚动日志。Linux 提供 systemd 示例。
- Docker、GitHub Actions、多架构 Release、SHA256 校验文件、GHCR 镜像。

这里的“流量隐形”指使用 TLS / REALITY 降低明文协议特征。不能保证无法被识别；原生 TLS 使用 Go 的握手特征，浏览器指纹由 REALITY 模式的 Xray 提供。当前实现 TCP 映射，可承载 SSH、RDP、HTTP 等 TCP 服务；不含 UDP，也不兼容 fatedier/frp 的配置或线协议。

## 二进制快速开始

从 Releases 下载对应平台压缩包，或者使用 Go 1.20+ 编译：

```sh
go build -trimpath -o xfrpc ./cmd/xfrpc
./xfrpc init -dir config -host tunnel.example.com
./xfrpc server -config config/server.json
```

将 `tunnel.example.com` 换成服务端真实域名或 IP。初始化目录必须不存在，避免覆盖密钥。生成的令牌、VLESS UUID、REALITY 密钥和 short ID 均为随机值。默认端口：隧道 `8443`，HTTPS 面板 `127.0.0.1:7500`，SSH 映射 `127.0.0.1:2222`。证书有效期一年。

将生成的 **`client.json` 和 `server.crt`** 复制到内网客户端同一个目录，运行：

```sh
./xfrpc client -config config/client.json
```

Windows 使用 `xfrpc.exe`。配置中的证书、Xray 与日志路径均相对于配置文件所在目录解析。客户端默认将服务名 `ssh` 映射到 `127.0.0.1:22`。例如映射 Windows 远程桌面，在客户端 `services` 添加 `"rdp": "127.0.0.1:3389"`，重启客户端后，在面板新增 `service=rdp` 的规则。

在服务端执行 `ssh -p 2222 user@127.0.0.1` 可访问内网 SSH。需对外提供映射时，将规则 `listen` 改为 `0.0.0.0:2222` 并开放防火墙端口。映射入口直接连接目标服务，其认证由 SSH/RDP/应用本身负责。

**不要将 `server.json`、`server.key` 或 `xray-server.json` 放到客户端。** 为客户端分配独立 ID 和令牌；客户端只能连接其本地 `services` 中明确允许的目标，服务端规则只能指定服务名。

## HTTPS 管理面板

默认只监听服务端环回接口。可从管理机建立 SSH 转发：

```sh
ssh -L 7500:127.0.0.1:7500 user@tunnel.example.com
```

浏览器打开 `https://localhost:7500`，确认自签名证书后，输入 `server.json` 中的 `admin_token`。也可以替换 `cert`、`key` 为有效证书，重启服务端。客户端使用公共证书时可删除 `ca` 字段，并设置证书对应的 `server_name`。

面板可创建和删除客户端、查看在线状态、添加和删除映射。新客户端令牌仅在创建响应中显示一次；复制初始化生成的客户端模板，替换 `id` 和 `token` 即可接入同一服务端。常规状态接口不会返回令牌。管理令牌仅保存在当前页面内存；刷新页面需重新登录。

映射变更在所有新端口绑定成功、配置原子保存后应用；删除规则会停止新连接，已有转发连接正常结束。删除客户端前须先删除其映射，删除客户端会断开其控制连接。外部手动修改配置需重启进程，运行期间应通过面板修改，避免覆盖。

若将 `web` 改为公网地址，仍强制使用 HTTPS；建议保留环回监听并使用 SSH 转发。管理令牌拥有全部管理权限。接口使用 Bearer 认证，不使用 Cookie：

| 接口 | 用途 |
| --- | --- |
| `GET /api/state` | 客户端在线状态、映射与连接数，不含凭据 |
| `POST /api/clients` | 请求 `{"id":"office"}`，返回新 ID 与令牌 |
| `DELETE /api/clients?id=office` | 撤销客户端，须先删除对应规则 |
| `PUT /api/rules` | 用 JSON 数组整体更新映射规则 |

## REALITY 模式

`init` 同时生成 `server-reality.json`、`client-reality.json`、`xray-server.json` 和 `xray-client.json`。配置已与 **Xray v26.11.9** 实测。Xray 由 [官方发布页](https://github.com/XTLS/Xray-core/releases) 单独下载并校验，不打包进 XFRPC Release。

初始化时可指定握手目标：

```sh
./xfrpc init -dir config -host tunnel.example.com -reality-target www.apple.com:443
```

目标须支持 TLS 1.3，并从服务端可达；应根据实际网络选择并验证。默认目标仅为配置起点。两端配置的 SNI、short ID 和公钥须配对。

1. 服务端将 Xray 放在配置目录的 `xray`（Windows 为 `xray.exe`），或修改 `server-reality.json` 的 `xray_binary` 为绝对路径。
2. 客户端只复制 `client-reality.json`、`xray-client.json` 和对应平台 Xray，设置 `xray_binary` 路径。REALITY 客户端无需 `server.crt`。
3. 服务端运行 `xfrpc server -config config/server-reality.json`，客户端运行 `xfrpc client -config config/client-reality.json`。

XFRPC 会启动、监控并重启配置指定的 Xray 子进程，正常退出时停止子进程。也可以删除配置里的 `xray_binary`、`xray_config` 两个字段，自行管理 Xray。公网默认使用 `443`；非特权账户需绑定权限，或同时修改两端 Xray 配置为可用的高端口。

数据路径：

```text
访问者 → 服务端映射端口 → XFRPC 服务端
                              ↑ 本地 127.0.0.1:7000
                          Xray 服务端
                              ↑ VLESS + REALITY / Vision
                          Xray 客户端
                              ↑ 本地 SOCKS5 127.0.0.1:10808
                          XFRPC 客户端 → 内网服务
```

明文隧道仅允许绑定环回 **IP**；SOCKS5 也仅允许使用环回 IP。生成的 Xray 服务端将所有请求强制重定向到本地隧道，并仅允许该目标的 TCP 出站。新版 Xray 默认拦截私网出站，配置已显式添加仅放行 `127.0.0.1:7000` 的 `finalRules`。若修改隧道端口，应同时修改 `redirect`、`finalRules[0].port` 和客户端 `server`。

## Windows 长期运行

| 客户端包 | 目标系统 | 构建工具 |
| --- | --- | --- |
| `windows_amd64` / `windows_arm64` | Windows 10 / Server 2016 及以上对应架构 | Go 1.26 |
| `windows_amd64-legacy` / `windows_386-legacy` | Windows 7 / 8 / Server 2008 R2 / 2012 对应架构 | Go 1.20.14 |

旧版包保留原生 VLESS + TLS 能力；旧工具链已经停止维护，兼容范围依据 [Go 官方 Windows 支持表](https://go.dev/wiki/Windows)。未在旧 Windows 真机上验证；不承诺 XP/Vista 支持。REALITY 还取决于所用 Xray 的系统要求，不将现代 Xray 标记为兼容 Windows 7；旧机可通过同一受信任主机上的兼容 SOCKS 接入，默认仍限制为本机环回。

把二进制和客户端配置放到固定目录，例如 `C:\xfrpc`。管理员 PowerShell 中预建日志目录并为 LocalService 设置权限：

```powershell
New-Item -ItemType Directory -Force C:\xfrpc\logs
icacls C:\xfrpc /grant '*S-1-5-19:(OI)(CI)RX'
icacls C:\xfrpc\logs /grant '*S-1-5-19:(OI)(CI)M'
C:\xfrpc\xfrpc.exe service -config C:\xfrpc\client.json install
C:\xfrpc\xfrpc.exe service -config C:\xfrpc\client.json start
C:\xfrpc\xfrpc.exe service -config C:\xfrpc\client.json status
```

REALITY 客户端将命令中的配置路径改为 `client-reality.json`。`-config` 参数必须放在 `install/start/...` 前。服务以 **LocalService** 运行，不显示窗口，开机延迟启动；异常退出由 SCM 按 5 秒、15 秒、60 秒重启，网络断开由客户端自行重连。日志位于配置目录 `logs/client.log`，每份约 5 MiB，保留一个备份。请确保配置和二进制仅管理员可修改，并移除目录上不必要的继承权限。

停止、更新、卸载：

```powershell
C:\xfrpc\xfrpc.exe service -config C:\xfrpc\client.json stop
# 等待 status 显示 state=1 后替换程序或卸载
C:\xfrpc\xfrpc.exe service -config C:\xfrpc\client.json uninstall
```

修改客户端配置后需重启服务。故障排查先使用普通 `client -config ...` 前台运行，检查配置路径、证书、服务名与端口；服务启动失败时检查 LocalService 的读取和日志写入权限。

## Linux systemd

将二进制放到 `/usr/local/bin/xfrpc`，配置放到 `/etc/xfrpc`，创建系统账户 `xfrpc`，并将配置目录所有者设为该账户。复制 `deploy/xfrpc-server.service` 或 `deploy/xfrpc-client.service` 到 `/etc/systemd/system/`，执行：

```sh
sudo systemctl daemon-reload
sudo systemctl enable --now xfrpc-server
journalctl -u xfrpc-server -f
```

客户端将服务名改为 `xfrpc-client`。REALITY 模式调整 unit 中的配置文件名、安装 Xray；监听 443 时需给 unit 添加 `AmbientCapabilities=CAP_NET_BIND_SERVICE` 与 `CapabilityBoundingSet=CAP_NET_BIND_SERVICE`。

## Docker 服务端

镜像为 `ghcr.io/gitpetyr/xfrpc`，支持 `linux/amd64` 和 `linux/arm64`。镜像以 UID/GID **65532** 运行，配置目录需允许该用户写入，以便面板保存配置。

在放置 `deploy/compose.yml` 的目录运行：

```sh
docker run --rm --user "$(id -u):$(id -g)" -v "$PWD:/work" -w /work \
  ghcr.io/gitpetyr/xfrpc:latest init -dir config -host tunnel.example.com
```

编辑 `config/server.json`，将 `web` 改为 `0.0.0.0:7500`、SSH 规则 `listen` 改为 `0.0.0.0:2222`。容器端需监听全部接口，Compose 已将宿主机面板端口限制到 `127.0.0.1`。然后：

```sh
sudo chown -R 65532:65532 config
docker compose up -d
docker compose logs -f
```

增加映射时也须在 Compose 发布对应端口。使用 `XFRPC_VERSION=1.0.0 docker compose up -d` 固定版本。本地构建用 `docker build -t xfrpc:local .`。

REALITY 可使用 Linux 的 `deploy/compose.reality.yml`，该示例采用 host 网络，使 Xray 与环回隧道位于同一网络命名空间；将官方对应架构的静态 Xray 可执行文件放到 Compose 目录下的 `xray`，并设置可执行权限。该例使用高端口 `8443`，具体配置步骤见该文件注释。Windows/macOS Docker Desktop 不使用此 host 网络示例。

## 自动编译和发布

CI 在 Linux/Windows 运行竞态测试、静态检查，检查旧版 Go 构建，并验证 Docker 构建。推送 `v1.0.0` 这样的语义版本 tag 会触发：

1. 测试、跨平台编译 Linux amd64/arm64/ARMv7、macOS amd64/arm64、Windows amd64/arm64 与旧 Windows amd64/386。
2. 创建 GitHub Release，上传 `.tar.gz` / `.zip` 与 `SHA256SUMS`。
3. 构建并上传 GHCR 多架构镜像，生成版本、主次版本与 `latest` 标签；预发布版本不更新 `latest`。

使用仓库内置 `GITHUB_TOKEN`，无需额外 Docker 密码。仓库 Actions 需允许工作流写入 Contents/Packages；首次 GHCR 包的可见性由仓库管理员在 GitHub 设置。工作流也支持手动指定已存在的 tag，便于重试。发布命令示例：

```sh
git tag v1.0.0
git push origin v1.0.0
```

## 开发与验证

```sh
go test -race ./...
go vet ./...
go build -o xfrpc ./cmd/xfrpc
python scripts/smoke_xray.py --binary ./xfrpc --xray /path/to/xray
```

Go 测试覆盖并发真实 TLS 隧道、半关闭、凭据拒绝、证书校验、管理鉴权、落盘和端口绑定失败回滚。Python 脚本使用本地 TLS 1.3 握手目标和真实 Xray，验证生成的 REALITY 配置、进程托管与 TCP 数据转发，不依赖外部握手站点。Windows 服务安装/开机恢复、旧系统运行、Docker 和 GitHub 发布仍需在对应环境验证。

MIT License。
