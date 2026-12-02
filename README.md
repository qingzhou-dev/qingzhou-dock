# qingzhou-dock

本地媒体库后端服务与内嵌管理后台（Go + SQLite + Vue 3 单二进制交付）。

## 核心特性

- **单文件与多架构镜像交付**：Vue 3 管理端通过 `embed.FS` 内嵌进零 CGO 的 Go 二进制（`CGO_ENABLED=0` + `modernc.org/sqlite`），同时提供内置 `ffmpeg`/`ffprobe` 的多架构 Docker 镜像（`linux/amd64`、`linux/arm64`）。
- **源目录只读**：刮削数据（SQLite + FTS5）与本地图片/截帧缩略图缓存统一保存在独立 `data` 目录，不向媒体源目录写入文件。
- **存储抽象与扩展**：内置 `local` 本地磁盘驱动，抽象 `Driver` 接口预留 WebDAV / Alist 及 **HTTP 302** 重定向直链。
- **扫库、截帧与原盘识别**：
  - 正确识别 `BDMV` 蓝光原盘目录（停止递归 `STREAM/*.m2ts`）及 `.iso` 镜像，通过清单与 Range 接口交由原生播放器消费；
  - 保留同目录多版本、花絮、`sample`/`trailer` 并归组到同一媒体条目；
  - 自动关联同目录及 `Subs/` 子目录外挂字幕；
  - `文件大小 + 头部/尾部 64KB SHA-256` 文件指纹追踪移动/改名；
  - 未匹配 TMDB 的本地视频可通过 `ffmpeg` 自动抽取视频帧作为封面展示，或手动上传封面/标记为本地媒体。
- **解析与 TMDB 刮削**：集成 `ptt-go` + `anitogo` + `{tmdb-id}` 强绑定，支持电影/电视剧/动漫按库隔离、TMDB API Base（v3/v4）与代理配置、密钥状态脱敏回显、`zh-CN -> en-US` 字段回退、合集与去重演职员、人工纠偏与字段锁定。
- **多用户权限与流分发**：支持自定义角色与按媒体库粒度授权、多用户独立观影进度/收藏/`Next Up` 推算；HTTP `Range (206)` 直出与临时 `playback_token` 鉴权。
- **操作审计日志**：完整记录登录认证、挂载与媒体库变更、刮削纠偏、角色用户权限调整、系统设置修改（密钥仅记录键名不泄露明文）及播放令牌签发，支持按类别/状态/关键词检索与按天清理历史日志。

---

## Docker 部署（推荐）

### 1. 使用 Docker Compose

仓库已提供 [docker-compose.yml](docker-compose.yml)：

```bash
# 创建数据与媒体目录（或修改 docker-compose.yml 中的挂载路径）
mkdir -p data media

# 启动服务（默认拉取 qingzhoudev/qingzhou-dock:latest）
docker compose up -d

# 查看运行日志
docker compose logs -f
```

> 如需使用 `dev` 分支自动构建的开发版镜像，可将 `docker-compose.yml` 中的镜像标签改为 `qingzhoudev/qingzhou-dock:dev`。

启动后访问 `http://<服务器IP>:8090` 完成首次管理员初始化；添加「本地存储挂载」时，路径填写容器内挂载路径（例如 `/media`）。

### 2. 局域网自动发现与 Docker 网络模式说明

服务端默认在 **`8091/udp`** 监听局域网广播发现探测（`QINGZHOU_DISCOVERY_PORT=8091`），配合 `qingzhou-deck` 客户端登录页可免输 IP 自动发现服务：

- **`host` 模式（`docker-compose.yml` 默认配置，推荐 Linux / NAS）**：容器直接共享宿主机网络，开箱支持局域网 UDP 广播发现。
- **`macvlan` 模式（不希望使用 `host` 时可选）**：为容器分配局域网独立 IP，容器处于同一二层网络内，无需 `host` 模式也可正常收到 UDP 广播。
- **默认 `bridge` 网桥模式（`-p 8090:8090`）**：**无法接收**客户端发来的二层 UDP 广播包（即便额外映射 `-p 8091:8091/udp`，Docker DNAT 也只转发发往宿主机单播 IP 的流量，不会转发 `255.255.255.255`/网段广播）。使用 `bridge` 模式或跨网段公网访问时，在客户端登录页手动输入 `http://<服务器IP>:8090` 即可，其它功能均完全一致。

### 3. 使用 `docker run`

```bash
# 方式 A：Linux / NAS 推荐使用 host 网络（支持 UDP 局域网自动发现）
docker run -d \
  --name qingzhou-dock \
  --restart unless-stopped \
  --network host \
  -e TZ=Asia/Shanghai \
  -v $(pwd)/data:/data \
  -v /path/to/your/media:/media:ro \
  qingzhoudev/qingzhou-dock:latest

# 方式 B：bridge 端口映射模式（不支持 UDP 自动发现，客户端需手动填写服务器地址）
docker run -d \
  --name qingzhou-dock \
  --restart unless-stopped \
  -p 8090:8090 \
  -e TZ=Asia/Shanghai \
  -v $(pwd)/data:/data \
  -v /path/to/your/media:/media:ro \
  qingzhoudev/qingzhou-dock:latest
```

### 4. 本地构建镜像

```bash
docker build -t qingzhou-dock:latest .
```

---

## 本地源码构建与运行

环境要求：Go `1.27+`、Node.js `22+`（可选安装 `ffmpeg`/`ffprobe` 以启用流探测和视频截帧封面）。

```bash
# 编译 Vue 3 前端并构建单二进制文件 ./bin/qingzhou-dock
make build

# 运行全量单元测试（需先执行前端构建或 make build 生成 web/dist）
go test -count=1 ./...

# 运行服务（默认监听 0.0.0.0:8090，数据目录 ./data）
./bin/qingzhou-dock
```

---

## 环境变量

| 变量名 | 默认值 | 说明 |
| :--- | :--- | :--- |
| `QINGZHOU_HOST` | `0.0.0.0` | 监听地址 |
| `QINGZHOU_PORT` | `8090` | HTTP 监听端口 |
| `QINGZHOU_DISCOVERY_PORT` | `8091` | 局域网 UDP 广播自动发现端口（设为 `0` 可关闭；Docker `bridge` 模式下无法接收广播） |
| `QINGZHOU_DATA_DIR` | `./data` | 数据根目录（容器内默认为 `/data`） |
| `QINGZHOU_DB_PATH` | `<DATA_DIR>/qingzhou.db` | SQLite 数据库文件路径 |
| `QINGZHOU_IMAGES_DIR` | `<DATA_DIR>/images` | 本地封面、剧照与截帧缓存目录 |
| `QINGZHOU_FFPROBE_PATH` | `ffprobe` | `ffprobe` 可执行文件路径 |
| `QINGZHOU_FFMPEG_PATH` | `ffmpeg` | `ffmpeg` 可执行文件路径（用于本地视频截帧封面） |
| `QINGZHOU_JWT_SECRET` | 自动生成并持久化 | JWT 签名密钥（留空则保存在 `<DATA_DIR>/.jwt_secret`） |
| `QINGZHOU_LOG_LEVEL` | `info` | 日志级别 |

---

## 文档

- [系统架构与设计方案](docs/ARCHITECTURE.md)
- [客户端与播放器 API 接口文档](docs/API.md)
