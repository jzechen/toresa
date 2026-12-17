# Openverse API 集成参考

采集器（`back/pkg/manager/openverse`）所依赖的 Openverse API 事实，2026-12-11 对生产 API 实测验证。改采集器前读这里，避免重爬文档。

## 基础

- Base URL：`https://api.openverse.org/v1/`；机读 schema：`/v1/schema/`（YAML）
- Openverse 是开放版权媒体搜索引擎，不托管素材：图片 `url` 指向源站 CDN（Flickr 等），下载走该字段，不滥用 Openverse 的 thumb 接口

## 认证

- **匿名可用**，但限速低（见下）
- **API Key（OAuth2 client credentials）**：
  1. 注册：`POST /v1/auth_tokens/register/`，字段 `name`（全局唯一）/`description`/`email`，返回 `client_id`+`client_secret`（**只显示一次**），需邮件验证后生效
  2. 换 token：`POST /v1/auth_tokens/token/`，**仅接受 `application/x-www-form-urlencoded`**，字段 `client_id`/`client_secret`/`grant_type=client_credentials`；返回 `access_token`，约 10 小时过期（`expires_in: 36000`）
  3. 携带：`Authorization: Bearer <access_token>`
  4. 验证怪癖（2026-12-11 实测）：验证邮件链接**只能点一次**，二次访问报 500 `"Invalid verification code. Did you validate your credentials already?"`（首点即已生效，不是失败）；但验证后 `/v1/rate_limit/` 仍返回 `verified: false`、搜索响应限速头仍是 `anon_*` 桶，而 page_size>20 可用（按 authenticated 计）——限速级别以实际可用 page_size 为准，勿按响应头判断

## 限速与分页（实测）

| 级别 | burst | sustained | page_size 上限 |
|---|---|---|---|
| 匿名 | 100/min | 1000/day | 20 |
| standard（注册后） | 100/min | 10000/day | 50 |
| enhanced（需申请） | 200/min | 20000/day | 240 |

- 每个响应带 `x-ratelimit-limit-*` / `x-ratelimit-available-*` 头，可用于客户端退避；超限返回 429
- **单 query 总可见结果 ≤240 条**（`MAX_RESULT_COUNT`），匿名即 12×20 页，认证后页大 50 约 5 页——拿更多数据要换关键词/筛选分桶，不能深翻页
- 匿名超 page_size 报错：`{"detail":"page_size may not exceed 20 for anonymous requests"}`

## 图片搜索

`GET /v1/images/?q=dog&license=by,cc0&page_size=20&page=1`

常用参数（多值逗号分隔）：`q`（≤200 字符）、`license`（`by/by-sa/cc0/pdm/by-nc/...`）、`license_type`（`commercial`/`modification`）、`page`/`page_size`、`category`（photograph/illustration/digitized_artwork）、`extension`、`source`、`mature`

响应（截取实现所需字段）：

```json
{
  "result_count": 240, "page_count": 120, "page_size": 20, "page": 1,
  "results": [{
    "id": "a3565050-...",
    "title": "A cute Dog 4",
    "foreign_landing_url": "https://www.flickr.com/photos/.../8728178651",
    "url": "https://live.staticflickr.com/.../8728178651_b.jpg",
    "creator": "Chen Vision", "creator_url": "https://...",
    "license": "by-nc", "license_version": "2.0",
    "license_url": "https://creativecommons.org/licenses/by-nc/2.0/",
    "attribution": "\"A cute Dog 4\" by Chen Vision is licensed under CC BY-NC 2.0...",
    "provider": "flickr", "source": "flickr",
    "width": 1024, "height": 683, "tags": [{"name": "dog"}]
  }]
}
```

音频端点 `GET /v1/audio/` 同构（音频第二里程碑直接复用客户端）。

音频响应的类型怪癖（2026-12-17 实测）：`sample_rate` 同一端点在不同来源下
可能是字符串（`"44100"`）、数字（`44100`）或 `null`；`bit_rate` / `duration`
为数字或 `null`。客户端 `AudioResult` 用 `FlexibleString` 兼容这三种形态
（固定 `string` 会让整页 JSON 解码失败，报 `cannot unmarshal number into
... sample_rate of type string`）。

中文关键词检索质量（2026-12-17 实测）：Openverse 搜索索引以英文为主，中文
`q`（如「冬天音效」）常返回 0 条或仅 `fields_matched=["description"]` 的
弱相关结果（如「海浪声」只命中一条标题无关的新闻播客，且响应的
`description` 字段为 `null`，无法在客户端复核）。对应英文查询
（`ocean waves` / `winter sound effects`）结果正常。采集器原样转发关键词，
不在客户端做相关度过滤。

## ToS 落点（docs.openverse.org/terms_of_service.html）

- 禁止绕过限速或抓取 Openverse 目录本体；遵守 429 退避
- CC 作品**必须署名**：落库保留 `attribution`/`creator`/`license_url`/`foreign_landing_url`（源素材模型的 license/author 字段即由此而来）
- 基于 Openverse 的产品需显著标明 "made using Openverse" 且不构成背书
