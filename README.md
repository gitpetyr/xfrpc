# XFRPC

通过服务端 Web 管理的 TCP 内网穿透工具。客户端仅需 **服务端地址、协议、接入令牌**；映射端口和内网目标在服务端配置，保存后用于新连接，无需修改或重启客户端。

服务端支持二进制、Docker、HTTPS 面板；客户端支持前台、Windows 服务和 systemd。原生 VLESS/TLS 无额外依赖，其他传输通过 Xray 提供。

## 快速开始

从 [Releases](https://github.com/gitpetyr/xfrpc/releases) 下载对应系统的程序，或用 Go 1.20+ 编译：

```sh
go build -trimpath -o xfrpc ./cmd/xfrpc
./xfrpc init -dir config -host tunnel.example.com
./xfrpc server -config config/server.json
```

域名替换为真实服务端域名或 IP。初始化目录必须不存在，以免覆盖密钥。默认隧道端口 8443、HTTPS 面板 127.0.0.1:7500、Xray 桥接 127.0.0.1:7001；示例规则把服务端 127.0.0.1:2222 映射到客户端 127.0.0.1:22。

**仅复制生成的 client.json 到客户端**，运行 `xfrpc client -config client.json`。Windows 使用 xfrpc.exe。不要复制 server.json、server.key 或 Xray 服务端配置。

## Web 远程管理

面板默认只监听环回接口。管理机可通过 SSH 转发：

```sh
ssh -L 7500:127.0.0.1:7500 user@tunnel.example.com
```

打开 https://localhost:7500，确认自签名证书后，输入 server.json 内的 admin_token。证书有效期一年，可替换 cert/key 为正式证书并重启。接入令牌包含客户端信任的 CA，不需要关闭证书校验。

1. 保存原生 TLS 对外地址，或添加 Xray 传输。
2. 创建客户端，每台机器分配独立 ID。
3. 选择传输，点击“接入令牌”，复制运行命令或下载配置。
4. 添加映射，选择客户端、服务端监听和内网目标。例如 0.0.0.0:13389 → 127.0.0.1:3389。
5. 在 Web 编辑、删除映射，客户端不需要维护 services 列表。已有连接正常结束，新连接使用最新目标。

客户端命令与最小配置：

```sh
xfrpc client -server tunnel.example.com:8443 -protocol vless-tls -token 'xfrp1.完整令牌'
# 保存配置供长期运行；不会覆盖已有配置
xfrpc enroll -server tunnel.example.com:8443 -protocol vless-tls -token 'xfrp1.完整令牌' -config client.json
xfrpc client -config client.json
```

```json
{
  "server": "tunnel.example.com:8443",
  "protocol": "vless-tls",
  "token": "xfrp1.完整令牌"
}
```

Xray 模式可额外指定 xray_binary，或直接运行时用 -xray /path/to/xray；默认查找工作目录的 ./xray（Windows 自动识别 .exe）。配置文件运行模式以配置文件所在目录为工作目录。

令牌包含客户端凭据和公共握手参数，应作为密码保管。服务端管理员可通过客户端访问其可达的内网地址。“重置令牌”会断开该客户端的控制及转发连接，使旧令牌失效，需重新接入。删除客户端前需先删除其映射。管理令牌只保存在页面内存，刷新后需重新登录。

## 传输模式

| protocol | 传输 | 客户端依赖 |
| --- | --- | --- |
| vless-tls | 原生 VLESS / TLS | 仅 XFRPC |
| vless-reality | VLESS / TCP / REALITY / XTLS Vision | Xray |
| vless-ws-tls | VLESS / WebSocket / TLS | Xray |
| vless-grpc-tls | VLESS / gRPC / TLS | Xray |
| vless-xhttp-tls | VLESS / XHTTP / TLS | Xray |
| vless-xhttp-reality | VLESS / XHTTP / REALITY，stream-one | Xray |
| trojan-tls | Trojan / TCP / TLS | Xray |

七种模式均使用 **Xray v26.11.9** 做真实 TCP 转发测试。Xray 从 [官方 Releases](https://github.com/XTLS/Xray-core/releases/tag/v26.11.9) 单独下载并校验；XFRPC 压缩包不捆绑 Xray。WebSocket/gRPC 保留作兼容选项，具体支持范围随 Xray 版本变化。

面板“Xray 传输”中填写服务端 Xray 路径，新增 ID、监听、对外地址、SNI。REALITY 还需服务端可达的 TLS 1.3 握手目标。路径留空时自动随机生成；密钥、short ID、UUID、密码由服务端生成。

保存前执行 Xray 配置检查。新端口占用时拒绝保存；保存或进程启动失败时恢复原配置。传输变更会重启 Xray，使现有连接重连。**修改协议、SNI、路径或密钥后，需要重新生成对应客户端令牌**；映射目标变化无需重新接入。

XFRPC 托管 Xray 启动、异常重启和正常停止。Windows 使用 Job Object，在父进程退出后清理 Xray。令牌不含服务端 REALITY 私钥；普通状态接口不返回 UUID、密码、私钥。Xray 所有出站被重定向到本地隧道，finalRules 仅放行该目标，不能作为通用代理。桥接和 SOCKS5 均限制到环回 IP。

原生 VLESS/TLS 使用 Go TLS 握手，Xray TLS/REALITY 使用 Chrome 指纹。这些传输用于加密和降低协议特征，不能保证无法识别。官方字段说明：[WebSocket](https://xtls.github.io/en/config/transports/websocket.html)、[gRPC](https://xtls.github.io/en/config/transports/grpc.html)、[XHTTP](https://xtls.github.io/en/config/transports/xhttp.html)、[Trojan](https://xtls.github.io/en/config/inbounds/trojan.html)。

## Windows 长期运行

| 包 | 目标系统 | 工具链 |
| --- | --- | --- |
| windows_amd64 / windows_arm64 | Windows 10 / Server 2016 及以上对应架构 | Go 1.26 |
| windows_amd64-legacy / windows_386-legacy | Windows 7 / 8 / Server 2008 R2 / 2012 对应架构 | Go 1.20.14 |

旧版包保留远程管理和原生 VLESS/TLS。兼容范围依据 [Go 官方表](https://go.dev/wiki/Windows)，未在旧 Windows 真机验证；旧工具链已停止维护。Xray 的系统要求独立，不将现代 Xray 标记为支持 Windows 7，也不承诺 XP/Vista 支持。

将二进制和下载的 client.json 放到 C:\xfrpc。管理员 PowerShell：

```powershell
New-Item -ItemType Directory -Force C:\xfrpc\logs
icacls C:\xfrpc /grant '*S-1-5-19:(OI)(CI)RX'
icacls C:\xfrpc\logs /grant '*S-1-5-19:(OI)(CI)M'
C:\xfrpc\xfrpc.exe service -config C:\xfrpc\client.json install
C:\xfrpc\xfrpc.exe service -config C:\xfrpc\client.json start
C:\xfrpc\xfrpc.exe service -config C:\xfrpc\client.json status
```

服务以 LocalService 运行、延迟自动启动，异常退出按 5/15/60 秒恢复；断网由客户端重连。日志在配置目录 logs/client.log，每份约 5 MiB，保留一份备份。仅允许管理员修改配置和程序，移除不必要的继承权限；Xray 同样需要 LocalService 的读取执行权限。

```powershell
C:\xfrpc\xfrpc.exe service -config C:\xfrpc\client.json stop
# 等待 status 返回 state=1 后更新程序或卸载
C:\xfrpc\xfrpc.exe service -config C:\xfrpc\client.json uninstall
```

-config 必须在 install/start/... 前。更换令牌或传输参数需重启服务，Web 修改映射无需重启。排障可先以前台模式运行，检查文件权限、证书和日志。

## Linux 与 Docker

systemd 示例见 deploy/xfrpc-server.service 和 deploy/xfrpc-client.service。创建 xfrpc 系统用户，将程序放到 /usr/local/bin/xfrpc，配置放到 /etc/xfrpc，目录所有者设为该账户。安装 unit 后执行 systemctl daemon-reload，再执行 systemctl enable --now xfrpc-server。客户端替换为 xfrpc-client。特权端口需要 AmbientCapabilities=CAP_NET_BIND_SERVICE 和 CapabilityBoundingSet=CAP_NET_BIND_SERVICE，或使用高端口。

Docker 镜像 ghcr.io/gitpetyr/xfrpc 支持 amd64/arm64，以 UID/GID 65532 运行。在 deploy/compose.yml 所在目录：

```sh
docker run --rm --user "$(id -u):$(id -g)" -v "$PWD:/work" -w /work \
  ghcr.io/gitpetyr/xfrpc:latest init -dir config -host tunnel.example.com
```

将 config/server.json 中 web 改为 0.0.0.0:7500、示例规则 listen 改为 0.0.0.0:2222。Compose 的宿主机面板端口仍限制到环回接口。复制客户端配置后启动：

```sh
sudo chown -R 65532:65532 config
docker compose up -d
docker compose logs -f
```

新增映射或 Xray 监听时也需在 Compose 发布端口。配置目录需可写以便 Web 保存配置。Xray 可挂载官方对应架构静态程序 ./xray:/opt/xray:ro，并在面板填写 /opt/xray。固定镜像版本可设置 XFRPC_VERSION=0.1.0。本地构建使用 docker build -t xfrpc:local .。

## 旧配置升级

- 旧版 id/token/uuid/ca/services 客户端继续支持，以 service 规则指定本地白名单。
- 新版使用 xfrp1. 接入令牌与 target 规则，同一规则不能同时指定 service 和 target。
- 旧服务端添加 "bridge_listen":"127.0.0.1:7001" 并重启，即可在 Web 管理多种 Xray 传输。
- public_address 可在 Web 修改，不改变实际监听。
- 初始化仍生成旧独立 REALITY 配置供兼容；新多协议管理使用 server.json 与 Web。
- 运行期间不要同时手改服务端配置，Web 保存可能覆盖外部修改。手动迁移后重启服务。

## API、验证与发布

管理接口均需 Authorization: Bearer <admin_token>，不使用 Cookie：

| API | 用途 |
| --- | --- |
| GET /api/state | 脱敏状态、映射和传输 |
| PUT /api/address | 设置原生对外地址，body 为 address |
| POST /api/clients | 创建客户端，body 为 id |
| POST /api/enroll | 生成接入配置，body 为 id、profile（native 或传输 ID） |
| POST /api/clients/rotate | 重置令牌并断开该客户端连接，body 为 id |
| DELETE /api/clients?id=office | 删除客户端，需先删除映射 |
| PUT /api/rules | 原子替换 name/client/listen/target 规则数组 |
| PUT /api/transports | 替换 xray_binary、profiles |

CI 检查 Linux/Windows 竞态测试、静态检查、旧版编译、Docker 构建及七种真实传输。推送版本 tag 后，自动创建 Release，上传 Linux amd64/arm64/ARMv7、macOS amd64/arm64、Windows amd64/arm64 和旧 Windows amd64/386 压缩包、SHA256SUMS，以及 GHCR 多架构镜像。工作流使用内置 GITHUB_TOKEN；预发布不更新 latest。

```sh
go test -race ./...
go vet ./...
go build -o xfrpc ./cmd/xfrpc
python scripts/smoke_xray.py --binary ./xfrpc --xray /path/to/xray
python scripts/smoke_managed.py --binary ./xfrpc --xray /path/to/xray
node scripts/smoke_panel.mjs ./xfrpc /path/to/chrome
```

Python 测试仅使用本地 TLS 1.3 握手目标，验证真实传输、令牌接入、即时更新目标、撤销令牌和重启恢复。可选 UI 测试需要 Node 22+ 与 Edge/Chrome，使用隔离的浏览器配置，验证登录、接入令牌、规则编辑落盘和移动布局。服务安装/开机恢复、旧 Windows 真机仍需在对应环境验证。

当前实现 TCP，不含 UDP，不兼容 fatedier/frp 线协议。映射入口的认证由目标应用或防火墙负责。MIT License，第三方许可见 THIRD_PARTY_NOTICES。
