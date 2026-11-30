# qingzhou-dock

本地媒体库后端服务与内嵌管理后台（Go + SQLite + Vue 3 单二进制交付）。

## 核心特性

- **单文件交付**：Vue 3 管理端通过 `embed.FS` 打包进零 CGO 的 Go 二进制（`CGO_ENABLED=0` + `modernc.org/sqlite`）。
- **源目录只读**：刮削数据（SQLite + FTS5）与本地图片/缩略图缓存统一保存在独立 `data` 目录，不向媒体源目录写入文件。
- **存储抽象与扩展**：内置 `local` 本地磁盘驱动，抽象 `Driver` 接口预留 WebDAV / Alist 及 **HTTP 302** 重定向直链。
- **扫库与原盘识别**：
  - 正确识别 `BDMV` 蓝光原盘目录（停止递归 `STREAM/*.m2ts`）及 `.iso` 镜像，通过清单与 Range 接口交由原生播放器消费；
  - 保留同目录多版本、花絮、`sample`/`trailer` 并归组到同一媒体条目；
  - 自动关联同目录及 `Subs/` 子目录外挂字幕；
  - `文件大小 + 头部/尾部 64KB SHA-256` 文件指纹追踪移动/改名。
- **解析与 TMDB 刮削**：集成 `ptt-go` + `anitogo` + `{tmdb-id}` 强绑定，支持电影/电视剧/动漫按库隔离、TMDB 代理、`zh-CN -> en-US` 字段回退、合集与去重演职员、人工纠偏与字段锁定。
- **多用户与流分发**：多用户独立观影进度、收藏、`Next Up` 推算、媒体库可见权限；HTTP `Range (206)` 直出与临时 `playback_token` 鉴权。

## 快速构建与运行

```bash
# 编译 Vue 3 前端并构建单二进制文件 ./bin/qingzhou-dock
make build

# 运行服务（默认监听 0.0.0.0:8090，数据目录 ./data）
./bin/qingzhou-dock
```

## 环境变量

| 变量名 | 默认值 | 说明 |
| :--- | :--- | :--- |
| `QINGZHOU_HOST` | `0.0.0.0` | 监听地址 |
| `QINGZHOU_PORT` | `8090` | 监听端口 |
| `QINGZHOU_DATA_DIR` | `./data` | SQLite 数据库与图片缓存根目录 |
| `QINGZHOU_FFPROBE_PATH` | `ffprobe` | `ffprobe` 可执行文件路径 |
| `QINGZHOU_FFMPEG_PATH` | `ffmpeg` | `ffmpeg` 可执行文件路径（用于本地视频截帧封面） |
| `QINGZHOU_JWT_SECRET` | 自动生成并持久化 | JWT 签名密钥 |

## 文档

- [系统架构与设计方案](docs/ARCHITECTURE.md)
- [客户端与播放器 API 接口文档](docs/API.md)
