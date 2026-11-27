# `qingzhou-dock` 系统架构与设计方案

## 1. 核心定位与技术栈

- **定位**：自托管本地媒体库后端服务 + 内嵌 Web 管理后台（仅用于平台配置与元数据管理，**Web 端不播放视频**）；视频解码与播放全部交由原生/桌面客户端完成。
- **交付形态**：**Vue 3（Admin UI）+ Go（Backend）通过 `embed.FS` 编译打包为单个可执行二进制文件**。
- **技术选型**：
  - **后端语言**：Go
  - **数据库**：SQLite（推荐纯 Go 驱动 `modernc.org/sqlite`，零 CGO 依赖便于交叉编译单二进制；开启 WAL 模式 + FTS5 全文检索）
  - **媒体探测**：`ffprobe`（JSON 输出解析视频/音频/内封字幕流、HDR/Dolby Vision、时长、码率）
  - **文件名解析**：`github.com/itsrenoria/ptt-go`（电影/剧集） + `github.com/nssteinbrenner/anitogo`（动漫/番剧）
  - **文件监听**：`github.com/fsnotify/fsnotify`（本地挂载实时增量触发）
  - **定时调度**：`github.com/robfig/cron/v3`（定时扫库）
  - **管理前端**：Vue 3 + Vite + TypeScript（打包产物经 `//go:embed web/dist` 嵌入后端）

---

## 2. 工程目录规划

```text
qingzhou-dock/
├── cmd/server/main.go            # 程序入口、CLI 参数/环境变量、服务生命周期
├── embed.go                      # //go:embed web/dist/*
├── Makefile                      # 一键构建前端 dist + 编译单二进制
├── go.mod
├── internal/
│   ├── config/                   # 基础启动配置（端口、data_dir、日志级别）
│   ├── storage/                  # 存储抽象层 (VFS)：LocalDriver + 预留 WebDAV/Alist/302
│   ├── fingerprint/              # 文件指纹：Size + 头部/尾部 64KB 采样 SHA-256
│   ├── scanner/                  # 目录扫描、BDMV/ISO 识别、花絮归组、外挂字幕关联
│   ├── probe/                    # ffprobe 封装与流信息标准化
│   ├── parser/                   # 统一解析接口 (ptt-go + anitogo + {tmdb-id} 强绑定)
│   ├── scraper/                  # TMDB 客户端（代理支持、限流、zh-CN -> en-US 回退）
│   ├── image/                    # 海报/背景图/头像本地缓存、去重与 WebP 缩略图生成
│   ├── repository/               # SQLite 连接池、Schema 迁移、FTS5 检索、各实体 DAO
│   ├── service/                  # Auth、User、Library、Media、Playback/NextUp、Setting
│   ├── task/                     # 持久化异步任务队列、Worker Pool、Cron 定时任务、SSE 进度
│   └── server/                   # HTTP Router、Range/302 流分发、BDMV 树、PlaybackToken 中间件
└── web/                          # Vue 3 管理后台源码
    ├── package.json
    └── src/
```

---

## 3. 关键架构设计

### 3.1 源目录只读与数据隔离
- **源媒体目录严格只读**：不在视频目录写入 `.nfo`、海报图片或任何临时文件。
- **独立数据目录（`data_dir`）**：
  - `data_dir/qingzhou.db`：SQLite 主库及 WAL 文件
  - `data_dir/images/`：按实体与尺寸缓存的本地图片（`posters/`、`backdrops/`、`persons/`、`collections/`，同时保存原图与轻量 WebP 缩略图）
  - `data_dir/logs/`：运行日志

### 3.2 存储抽象层（面向未来挂载与 HTTP 302）
数据库不直接将物理绝对路径作为唯一依据，而是拆分为 `(mount_id, relative_path)`。

```go
type Driver interface {
    Type() string // "local", "webdav", "alist"
    Stat(ctx context.Context, relPath string) (FileInfo, error)
    ListDir(ctx context.Context, relPath string) ([]FileInfo, error)
    Open(ctx context.Context, relPath string) (ReadSeekCloser, error)
    // 支持直链/302 的挂载源返回 (directURL, true, nil)；本地盘返回 ("", false, nil)
    DirectURL(ctx context.Context, relPath string) (string, bool, error)
}
```

- **本地磁盘**：`LocalDriver` 通过 `os.Open` 实现 `io.ReadSeekCloser`，HTTP 分发由 `http.ServeContent` 处理 `Range`（`206 Partial Content`）。
- **未来网盘 / Alist / WebDAV**：若开启 `redirect_enabled`，视频流请求签发鉴权校验后直接返回 `HTTP 302 Found` 跳转到直链，减轻后端带宽压力；未开启时由后端中转 Range 流。

### 3.3 扫库、原盘识别、花絮归组与文件指纹

```mermaid
flowchart TD
    A["遍历挂载目录"] --> B{"是否包含 BDMV/index.bdmv?"}
    B -- 是 --> C["父目录识别为单个 BDMV Source，停止向下递归"]
    B -- 否 --> D{"扩展名类型?"}
    D -- ".iso" --> E["识别为单个 ISO Source"]
    D -- "常规视频" --> F["按同目录主片/花絮规则归类"]
    D -- "字幕文件" --> G["关联至同前缀视频或同目录字幕池"]
    C & E & F --> H["计算文件指纹: size + head64K + tail64K"]
    H --> I{"指纹是否命中已存在 Source?"}
    I -- 命中(路径变化) --> J["更新 rel_path，保留元数据绑定与用户进度"]
    I -- 未命中 --> K["入库并投递 ffprobe + 刮削异步任务"]
```

- **BDMV / ISO 方案（方案 B）**：
  - 遇到 `BDMV/index.bdmv`（或 `BDMV/STREAM`），将父目录作为 1 个 `media_source`（`source_type = "bdmv"`），并把内部关键文件树（`PLAYLIST/*.mpls`、`STREAM/*.m2ts` 等）记录在关联清单中，通过 HTTP 文件树接口与 Range 接口暴露，由原生/桌面播放器自行解析播放。
- **不丢弃垃圾文件，多文件/花絮共存**：
  - 同目录下包含 `sample`、`trailer`、`featurette`、`behind the scenes` 等命名的小视频不丢弃，标记 `source_role`（`main` / `extra` / `sample` / `trailer`），与正片一同挂载在同一个 `media_item` 下；正片多清晰度（如 `1080p`、`4K`）均作为 `source_role = "main"` 共存。
- **外挂字幕**：
  - 扫描 `.srt`、`.ass`、`.ssa`、`.vtt`、`.sub`、`.idx`、`.sup`（同前缀或 `Subs/` 子目录），解析语言标签（`.chs`、`.cht`、`.zh`、`.en`、`.ja`），作为 `is_external = true` 的记录存入 `media_streams`，提供独立 HTTP 下载接口。
- **文件指纹**：
  - 常规文件取 `文件大小 + 头部 64KB + 尾部 64KB` 计算 SHA-256（小于 128KB 取全量）；移动或重命名后重新扫库时自动匹配回原条目，不丢失人工纠偏和播放进度。

### 3.4 文件名解析与 TMDB 刮削策略
- **按库隔离类型**：每个媒体库创建时固定类型（`movie` / `tv` / `anime`）：
  - `movie` / `tv` 库：优先使用 `ptt-go` 解析片名、年份、季/集号。
  - `anime` 库：优先使用 `anitogo` 解析字幕组命名与集数，`ptt-go` 兜底。
  - **强绑定标识**：前置正则识别路径或文件名中的 `{tmdb-12345}` / `[tmdb=12345]`，命中时跳过模糊搜索直接拉取详情。
- **TMDB 客户端能力**：
  - 支持数据库动态配置 API Key / Read Access Token、HTTP/SOCKS5 代理、自定义 API/图片反代域名、请求限流（Rate Limiter）。
  - **语言策略**：默认请求 `language=zh-CN`；若标题、简介、剧集名称或分集简介为空，自动补查 `language=en-US` 回退填充缺失字段。
  - **合集与演职员**：自动关联 `belongs_to_collection` 生成电影合集；按 `tmdb_person_id` 去重存储演职员（支持按演员反查库内作品）。
  - **人工纠偏与锁定**：低置信度或搜不到的文件进入 `match_status = 'unmatched'` 待匹配队列；后台手动搜索绑定或编辑字段后写入 `locked_fields`，防止定时重扫覆盖。

---

## 4. 核心 SQLite 表结构概览

| 表名 | 核心字段与职责 |
| :--- | :--- |
| `users` | `id`, `username`, `password_hash`, `role (admin/user)`, `is_active` |
| `user_library_permissions` | `user_id`, `library_id`, `can_access`（家庭成员媒体库可见权限隔离） |
| `playback_tokens` | `id`, `user_id`, `source_id`, `token_hash`, `expires_at`（供外部/原生播放器免 Cookie 拉流） |
| `storage_mounts` | `id`, `name`, `driver_type (local/webdav/alist)`, `base_path`, `config_json`, `redirect_enabled` |
| `libraries` | `id`, `name`, `media_type (movie/tv/anime)`, `mount_id`, `root_paths_json`, `scan_cron`, `scraper_config_json` |
| `media_items` | `id`, `library_id`, `item_type (movie/series/season/episode)`, `parent_id`, `season_number`, `episode_number`, `title`, `original_title`, `sort_title`, `overview`, `release_date`, `runtime_sec`, `rating`, `tmdb_id`, `imdb_id`, `poster_path`, `backdrop_path`, `locked_fields_json`, `match_status` |
| `media_items_fts` | SQLite FTS5 虚拟表（索引 `title`, `original_title`, `overview`） |
| `media_sources` | `id`, `media_item_id`, `mount_id`, `rel_path`, `source_type (file/bdmv/iso)`, `source_role (main/extra/sample/trailer)`, `edition`, `file_size`, `fingerprint`, `mtime_unix`, `container`, `duration_sec`, `width`, `height`, `video_codec`, `hdr_type`, `is_missing` |
| `media_streams` | `id`, `source_id`, `stream_index`, `stream_type (video/audio/subtitle)`, `codec`, `language`, `title`, `channels`, `is_default`, `is_external`, `rel_path` |
| `persons` / `media_credits` | 全局去重人物表（`tmdb_person_id` 唯一）及作品演职员关联表（`credit_type`, `character_name`, `sort_order`） |
| `collections` / `collection_items` | TMDB 系列合集表与条目关联表 |
| `user_media_data` | `user_id`, `media_item_id`, `position_sec`, `duration_sec`, `is_watched`, `watch_count`, `is_favorite`, `last_played_at` |
| `system_settings` | KV 配置表（TMDB Key、代理 URL、图片反代、已看判定阈值如 90% 等） |
| `scan_tasks` | 任务状态、进度统计、错误明细（重启可恢复与历史审计） |

---

## 5. 核心 API 接口规划

### 5.1 原生/桌面客户端接口
- **认证与授权**：登录换取 Access Token；申请/刷新媒体源临时 `playback_token`。
- **首页聚合**：
  - `GET /api/v1/home/continue-watching`：当前用户未看完的电影与剧集。
  - `GET /api/v1/home/next-up`：基于当前用户最新观看集自动推算下一集（支持跨季推算，跳过 `Season 0` 特典）。
  - `GET /api/v1/home/recent`：最近入库媒体（受用户库权限过滤）。
- **浏览与检索**：媒体库列表、多维筛选（类型/年份/流派/排序/仅看未看）、FTS5 搜索、合集详情、演员详情与参演作品。
- **媒体详情与播放上报**：
  - `GET /api/v1/items/{id}`：聚合多版本 `sources`、音视频/外挂字幕 `streams`、演职员、当前用户播放状态。
  - `POST /api/v1/playback/progress`：上报实时秒数；达到阈值自动标记 `is_watched = true`。
  - `POST /api/v1/items/{id}/favorite` & `watched`：收藏与手动标记已看/未看。
- **流分发与资产**：
  - `GET /api/v1/stream/{sourceId}?token=...`：HTTP Range 直出或 HTTP 302 重定向。
  - `GET /api/v1/stream/{sourceId}/bdmv/*path?token=...`：BDMV 原盘内部文件树与 Range 读取。
  - `GET /api/v1/subtitles/{streamId}?token=...`：外挂字幕下载。
  - `GET /api/v1/images/{category}/{id}?size=thumb|medium|orig`：本地图片与缩略图缓存分发。

### 5.2 Web 管理后台接口（仅配置与管理）
- 存储挂载管理、媒体库 CRUD、手动触发全量/增量扫库、任务实时进度（SSE）。
- 待匹配队列（`unmatched`）查看、TMDB 关键词搜索、手动重匹配（Re-identify）、元数据编辑与字段锁定。
- 用户管理（新增家庭成员、重置密码、分配媒体库访问权限）。
- 系统设置（TMDB Key、HTTP/SOCKS5 代理、代理连通性测试、默认定时扫库 Cron）。

---

## 6. 分阶段实施路线（MVP -> 完整版）

1. **Phase 1：工程骨架与单二进制构建体系**
   - 初始化 Go Module、SQLite（`modernc.org/sqlite`）+ 自动 Schema 迁移、Config 加载、Vue 3 (Vite + TS) 工程与 `embed.go`、`Makefile` 单文件打包验证。
2. **Phase 2：存储抽象、扫库与媒体探测**
   - 实现 `LocalDriver`、`fsnotify` 监听、BDMV/ISO 识别、花絮归组、外挂字幕扫描、头部/尾部采样指纹、`ffprobe` 探测。
3. **Phase 3：解析、TMDB 刮削与图片缓存**
   - 接入 `ptt-go` + `anitogo`、实现 TMDB 客户端（代理、`zh-CN -> en-US` 回退、合集与演员去重）、图片本地化与 WebP 缩略图、异步任务池与 Cron 定时扫库。
4. **Phase 4：多用户、流分发与客户端 API**
   - 多用户与库权限中间件、Playback Token 签名校验、HTTP Range / BDMV 文件流接口、播放进度上报与 `Next Up` 算法。
5. **Phase 5：Vue 3 管理后台界面**
   - 实现系统设置（TMDB/代理）、挂载与媒体库管理、扫库任务监控、待匹配队列手动纠偏、用户权限分配页面。
