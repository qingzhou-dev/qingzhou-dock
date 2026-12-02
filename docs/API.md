# `qingzhou-dock` 客户端与播放器对接 API 文档

本文档面向原生/桌面视频播放器客户端开发对接（基础路径默认为 `http://<host>:8090`）。

---

## 1. 认证与鉴权说明

### 1.1 登录认证（JWT）
- 登录成功后获取 `access_token`（有效期 7 天）。
- 除媒体流/字幕/图片外，所有客户端接口均需在请求头携带：
  ```http
  Authorization: Bearer <access_token>
  ```

### 1.2 媒体流临时凭据（`playback_token`）
考虑到外部播放器（如 mpv、IINA、PotPlayer、VLC）或原生播放器内核不方便携带复杂请求头，流媒体与外挂字幕接口支持使用 **24 小时有效期的临时 `token`**：
1. 客户端先带 JWT 调用 `POST /api/v1/sources/{sourceId}/playback-token` 申请播放凭据；
2. 拿到返回的 `stream_url`（形如 `/api/v1/stream/12?token=xxx`），直接传给播放器拉流；
3. 同一个 `token` 也适用于该 `sourceId` 下的 **外挂字幕下载** 与 **BDMV 内部文件** 读取；
4. 若播放器本身支持自定义 HTTP Header，也可直接传 `Authorization: Bearer <access_token>` 访问流接口，无需额外申请 `token`。

---

## 2. 对接典型流程

```text
1. POST /api/v1/auth/login                    ──▶ 获取 JWT access_token
2. GET  /api/v1/libraries                     ──▶ 获取当前账号可访问的媒体库（受 RBAC 权限控制）
3. GET  /api/v1/home/continue-watching        ──▶ 首页「继续观看」
   GET  /api/v1/home/next-up                  ──▶ 首页「下一集」
   GET  /api/v1/items?library_id=...          ──▶ 媒体库浏览、筛选、FTS5 全文搜索
4. GET  /api/v1/items/{id}                    ──▶ 获取详情、sources、音视频/外挂字幕 streams、演职员、播放进度
5. POST /api/v1/sources/{sourceId}/playback-token  ──▶ 获取免 Header 的 24h 播放地址
6. GET  /api/v1/stream/{sourceId}?token=...   ──▶ 拉取视频流（HTTP 206 Range / HTTP 302 / BDMV 清单）
   GET  /api/v1/subtitles/{streamId}?token=...──▶ 下载外挂字幕文件（.ass/.srt/.vtt 等）
7. POST /api/v1/playback/progress             ──▶ 定时上报当前播放秒数（达到阈值自动标记已看）
```

---

## 3. 认证与用户接口

### 3.1 检查初始化状态
- `GET /api/v1/auth/status`（无需鉴权）
- **响应**：
  ```json
  { "needs_setup": false }
  ```

### 3.2 登录
- `POST /api/v1/auth/login`（无需鉴权）
- **请求体**：
  ```json
  {
    "username": "alice",
    "password": "password123"
  }
  ```
- **响应**：
  ```json
  {
    "access_token": "<JWT>",
    "user": {
      "id": 2,
      "username": "alice",
      "role": "user",
      "is_active": true
    }
  }
  ```

### 3.3 当前用户信息与权限
- `GET /api/v1/auth/me`（需 JWT）
- **响应**：
  ```json
  {
    "user": { "id": 2, "username": "alice", "role": "user", "is_active": true },
    "is_admin": false,
    "allowed_library_ids": [1, 3]
  }
  ```

### 3.4 获取当前用户可访问的媒体库
- `GET /api/v1/libraries`（需 JWT）
- **响应**：`Library[]`（已按 RBAC 角色权限过滤）。

---

## 4. 首页聚合接口

> 以下接口均自动按当前用户的 RBAC 媒体库权限过滤，且只返回该用户个人的观影状态。

| 接口 | 说明 | 查询参数 |
| :--- | :--- | :--- |
| `GET /api/v1/home/continue-watching` | 未看完的电影与单集列表（`position_sec > 0` 且 `is_watched = false`） | `limit`（默认 `20`） |
| `GET /api/v1/home/next-up` | 根据最近观看的剧集/番剧，自动推算下一集待看正片（跳过 `Season 0` 特典，支持跨季） | `limit`（默认 `20`） |
| `GET /api/v1/home/recent` | 最近入库的电影与剧集 | `limit`（默认 `20`） |

`continue-watching` 与 `next-up` 单条结构示例：
```json
{
  "item": { "id": 105, "item_type": "episode", "season_number": 1, "episode_number": 4, "title": "第四集" },
  "series": { "id": 20, "item_type": "series", "title": "葬送的芙莉莲", "poster_path": "posters/series_209867" },
  "user_data": { "position_sec": 320, "duration_sec": 1440, "is_watched": false, "is_favorite": false }
}
```

---

## 5. 媒体浏览、检索与详情

### 5.1 媒体列表与 FTS5 搜索
- `GET /api/v1/items`（需 JWT）
- **查询参数**：
  - `library_id`：指定媒体库 ID（无权限返回 `403`）
  - `type`：条目类型，逗号分隔，默认 `movie,series`（可选 `movie`、`series`、`season`、`episode`）
  - `match_status`：`matched` / `manual` / `local` / `unmatched`
  - `watch_status`：`watched`（已看）/ `unwatched`（未看）/ `in_progress`（观看中）
  - `favorite`：`true` / `1`（仅返回当前用户已收藏的条目）
  - `genre_id`：流派 ID
  - `year`：发行年份
  - `q`：搜索关键词（走 SQLite FTS5 全文检索标题、原标题、简介）
  - `sort`：`added`（默认，按入库时间）、`rating`、`year`、`title`
  - `limit`（默认 `48`，最大 `200`）、`offset`（默认 `0`）
- **响应**：
  ```json
  {
    "items": [
      {
        "id": 1,
        "library_id": 1,
        "item_type": "movie",
        "title": "盗梦空间",
        "year": 2010,
        "poster_path": "posters/movie_27205",
        "user_data": {
          "position_sec": 300,
          "duration_sec": 8880,
          "is_watched": false,
          "is_favorite": false
        }
      }
    ],
    "total": 1
  }
  ```
  > 注：`/api/v1/items`、`/api/v1/home/recent`、`/api/v1/collections/{id}`、`/api/v1/persons/{id}` 以及 `/api/v1/items/{id}` 的 `children` 均会按当前登录用户附带 `user_data`（存在观影记录或剧集分集进度时返回；剧集/季额外包含 `watched_episodes`、`total_episodes`）。

### 5.2 媒体条目详情
- `GET /api/v1/items/{id}`（需 JWT）
- **响应**：聚合返回媒体条目、物理源文件列表（含音视频与外挂字幕流）、子条目（剧集返回季、季返回单集）、流派、演职员、所属合集与当前用户播放状态：
  ```json
  {
    "item": {
      "id": 1,
      "library_id": 1,
      "item_type": "movie",
      "title": "盗梦空间",
      "original_title": "Inception",
      "overview": "...",
      "runtime_sec": 8880,
      "rating": 8.4,
      "poster_path": "posters/movie_27205",
      "backdrop_path": "backdrops/movie_27205"
    },
    "sources": [
      {
        "id": 10,
        "source_type": "file",
        "source_role": "main",
        "rel_path": "Inception.2010/Inception.2010.2160p.mkv",
        "file_size": 25400000000,
        "container": "matroska",
        "duration_sec": 8880,
        "width": 3840,
        "height": 2160,
        "video_codec": "hevc",
        "hdr_type": "Dolby Vision",
        "streams": [
          { "id": 101, "stream_index": 0, "stream_type": "video", "codec": "hevc", "is_external": false },
          { "id": 102, "stream_index": 1, "stream_type": "audio", "codec": "truehd", "language": "eng", "channels": 8, "is_default": true, "is_external": false },
          { "id": 103, "stream_index": 2, "stream_type": "subtitle", "codec": "ass", "language": "zh-hans", "title": "chs&eng", "is_external": true, "rel_path": "Inception.2010/Inception.2010.chs&eng.ass" }
        ]
      }
    ],
    "genres": [ { "id": 1, "name": "科幻" } ],
    "credits": [
      {
        "credit_type": "actor",
        "character_name": "Dom Cobb",
        "person": { "id": 5, "name": "莱昂纳多·迪卡普里奥", "profile_path": "persons/person_6193" }
      }
    ],
    "collection": { "id": 1, "name": "合集名称" },
    "user_data": { "position_sec": 120, "duration_sec": 8880, "is_watched": false, "is_favorite": true }
  }
  ```

### 5.3 流派、合集与演职员接口
- `GET /api/v1/genres`：全部流派列表
- `GET /api/v1/collections`：当前用户可见的系列合集列表
- `GET /api/v1/collections/{id}`：合集详情及其包含的电影列表
- `GET /api/v1/persons?q=&limit=48&offset=0`：搜索或分页列出当前权限内关联的演职员
- `GET /api/v1/persons/{id}`：演职员详情（简介、生日、出生地、头像）及其在权限库内的所有参演作品

---

## 6. 播放拉流、BDMV 原盘、字幕与图片分发

### 6.1 签发临时播放 Token
- `POST /api/v1/sources/{sourceId}/playback-token`（需 JWT）
- **响应**：
  ```json
  {
    "token": "64位随机hex字符串",
    "expires_at": "2026-12-01T16:25:00Z",
    "stream_url": "/api/v1/stream/10?token=..."
  }
  ```

### 6.2 视频流分发（`file` / `iso` / `bdmv`）
- `GET /api/v1/stream/{sourceId}?token=...`（支持 `?token=` 或 `Authorization: Bearer ...`）
- **行为说明**：
  1. **常规视频 (`source_type = "file"`) 或 ISO 镜像 (`"iso"`)**：
     - 本地磁盘：原生支持 HTTP `Range` 请求（返回 `206 Partial Content` 与 `Accept-Ranges: bytes`），支持任意拖动进度条与断点续传；
     - 未来开启 `redirect_enabled` 的远程直链挂载：直接返回 **`HTTP 302 Found`** 重定向到直链地址。
  2. **蓝光原盘目录 (`source_type = "bdmv"`)**（方案 B）：
     - 返回 `200 OK` JSON 清单，列出内部所有 `BDMV` 文件及其可直接拉流的带 Token 地址：
       ```json
       {
         "source_id": 11,
         "source_type": "bdmv",
         "rel_path": "Avatar.2009.BDMV",
         "files": [
           { "rel_path": "BDMV/index.bdmv", "size": 120, "url": "/api/v1/stream/11/bdmv/BDMV/index.bdmv?token=..." },
           { "rel_path": "BDMV/STREAM/00001.m2ts", "size": 32100000000, "url": "/api/v1/stream/11/bdmv/BDMV/STREAM/00001.m2ts?token=..." }
         ]
       }
       ```
     - 原生客户端可通过 `GET /api/v1/stream/{sourceId}/bdmv/{rel_path}?token=...`（同样支持 `Range` / `302`）按需读取 `.mpls` 播放列表或对应的 `.m2ts` 正片流。

### 6.3 外挂字幕下载
- `GET /api/v1/subtitles/{streamId}?token=...`
- 传入 `sources[].streams[]` 中 `is_external = true` 的流 `id`（可使用该 `sourceId` 的 `playback_token` 或用户 JWT），直接返回 `.srt` / `.ass` / `.vtt` 等外挂字幕文件。

### 6.4 缓存图片获取
- `GET /api/v1/images/{category}/{key}?size=thumb|medium|orig`
- 说明：媒体与人员接口返回的 `poster_path`、`backdrop_path`、`profile_path` 格式均为 `<category>/<key>`（例如 `posters/movie_27205`），直接拼接为：
  - 缩略图（推荐海报墙列表使用）：`/api/v1/images/posters/movie_27205?size=thumb`
  - 中等图（详情页）：`/api/v1/images/posters/movie_27205?size=medium`
  - 原图：`/api/v1/images/posters/movie_27205?size=orig`

---

## 7. 播放进度上报与用户操作

### 7.1 上报播放进度（心跳 / 暂停 / 退出）
- `POST /api/v1/playback/progress`（需 JWT）
- **请求体**：
  ```json
  {
    "item_id": 105,
    "position_sec": 640,
    "duration_sec": 1440
  }
  ```
- **说明**：
  - 自动更新 `user_media_data`；
  - 当 `position_sec / duration_sec >= watched_threshold`（默认 `0.90`）时，自动将 `is_watched` 置为 `true`、累加 `watch_count`，并将断点位置清零；下一次请求 `GET /api/v1/home/next-up` 会自动推进到下一集。

### 7.2 手动标记已看 / 未看
- `POST /api/v1/items/{id}/watched`（需 JWT）
- **请求体**：`{ "watched": true }`

### 7.3 收藏 / 取消收藏
- `POST /api/v1/items/{id}/favorite`（需 JWT）
- **请求体**：`{ "favorite": true }`

---

## 8. 附：管理后台接口速览（均需管理员权限 `is_admin`）

- **健康检查**：`GET /api/v1/health`
- **目录浏览**：`GET /api/v1/admin/fs/browse`、`GET /api/v1/admin/mounts/{id}/browse`
- **挂载与媒体库**：`/api/v1/admin/mounts`、`/api/v1/admin/libraries`、`POST /api/v1/admin/libraries/{id}/scan`
- **刮削与纠偏**：`GET /api/v1/admin/unmatched`、`GET /api/v1/admin/tmdb/search`、`GET /api/v1/admin/tmdb/preview-image`、`POST /api/v1/admin/items/{id}/reidentify`、`POST /api/v1/admin/items/{id}/mark-local`、`POST /api/v1/admin/items/{id}/poster`、`PUT /api/v1/admin/items/{id}`、`POST /api/v1/admin/persons/{id}/refresh`
- **RBAC 角色与用户**：`/api/v1/admin/roles`、`/api/v1/admin/users`、`PUT /api/v1/admin/users/{id}/roles`
- **系统设置与监控**：`GET/PUT /api/v1/admin/settings`、`POST /api/v1/admin/settings/test-tmdb`、`GET /api/v1/admin/tasks`、`GET /api/v1/admin/tasks/events`（SSE）、`GET /api/v1/admin/system/stats`
