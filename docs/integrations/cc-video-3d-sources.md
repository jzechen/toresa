# CC 视频 / 3D 素材采集源集成参考

为 toresa 采集端评估「开放许可短视频」与「开放许可 3D 资产」候选源的事实清单。与 `openverse.md` 同格式：每条 claim 标注来源 URL；标注 **实测** 的为 2026-12-14 对公开端点的轻量请求验证（每端点 1-3 次，无压测）；核验不了的写「未核验」，不编数字。

三要素 = toresa「源素材」落库必需：**来源 URL、许可证、作者信息**。

## 可用源总表

| 源 | 媒体类型 | 许可证 | 三要素 | API 形态 | 限速 | 接入难度 | 备注 |
|---|---|---|---|---|---|---|---|
| Wikimedia Commons | 视频 + 3D(STL) | 混合（PD/CC BY/BY-SA 为主，需按条过滤） | ✅ 均可 | MediaWiki Action API，无鉴权 | 200 req/min（合规 UA）；10/min 无 UA | 低 | 视频仅自由格式（WebM 优先），3D 仅 STL |
| Internet Archive | 视频 | 混合，靠 `licenseurl` 字段识别 | ✅ 均可 | advancedsearch + metadata + scrape，无鉴权 | 无官方数字；要求显式 bot UA、退避 | 低 | 许可混杂含 NC/ND，需按 licenseurl 过滤 |
| NASA Image and Video Library | 视频 + 图片 | 公有领域（NASA 作品） | ✅ 均可 | REST，完全无鉴权无 key | 无官方数字（未核验） | 低 | 全库 PD，质量高，视频为 mp4/mov |
| Smithsonian Open Access | 3D（及全类目元数据） | CC0（Open Access 范围） | ✅ 可得（3D 文件下载链路未核验） | REST，需免费 API key | 未核验 | 中 | 另有 AWS 全量元数据 dump |
| Poly Haven | 3D（glTF） | 全库 CC0 | ✅ 均可 | REST，无鉴权 | 无官方数字（未核验），社区惯例克制使用 | 低 | glTF 直链 + md5，落库字段最完整 |
| Sketchfab | 3D | 混合（license=cc0/by/... 可过滤） | ✅ 均可 | REST，搜索无鉴权；下载必须 Authorization token | 下载超限 429（官方文档明示） | 中 | ToS 明确允许经 API 下载，但禁抓取/再分发；**NoAI 内容禁入 AI 数据集**——对 toresa 是关键风险 |
| Quaternius | 3D 打包 | 全库 CC0（实测 license 页） | 需从包内/站点人工整理 | 无 API，zip 打包 | — | 高 | 首期一次性人工导入即可 |
| Kenney | 3D 打包 | CC0（官方 support 页） | 需从包内/站点人工记录 | 无 API | — | 高 | 同上 |
| Blender Open Movies | 视频 | CC-BY（版本未核验） | 官网页面人工维护 | 无 API（站点对爬虫 403，实测） | — | 高 | 片目少，一次性人工收录 |
| poly.pizza | 3D（聚合） | 聚合 CC0/CC-BY 来源 | API 返回字段未核验 | REST，需 API key（无 key 401 实测）；文档 404 | 未核验 | 中 | 文档缺失，暂缓 |

---

## 1. Wikimedia Commons（视频 + 3D）

- API 端点：`https://commons.wikimedia.org/w/api.php`（MediaWiki Action API，无鉴权）
- 视频搜索 **实测**（2026-12-14）：
  `action=query&generator=search&gsrsearch=filetype:video moon&gsrnamespace=6&prop=imageinfo&iiprop=url|mime|user|extmetadata&iiextmetadatafilter=LicenseShortName|Artist|LicenseUrl`
  返回：`imageinfo[0].url`（upload.wikimedia.org 直链，`.webm`）、`mime: "video/webm"`、`extmetadata.LicenseShortName`（"Public domain"）、`extmetadata.Artist`（HTML 片段）、`extmetadata.LicenseUrl`
- 3D 搜索 **实测**：同上，`gsrsearch=filemime:application/sla`，返回 STL 直链、CC BY-SA 4.0 等许可元数据。Commons 3D 仅支持 STL（`application/sla`），**不支持 glTF/GLB 上传**（Extension:3D 文档 https://www.mediawiki.org/wiki/Extension:3D ）——对生成端（偏好 glTF/GLB）是减分项，STL 需自行转换
- 视频格式政策：WebM（AV1/VP9/VP8）为推荐格式，Ogg Theora 等允许；**H.264/MP4 不允许上传**（Commons:Video https://commons.wikimedia.org/wiki/Commons:Video ）——天然专利洁癖，与 toresa 兼容性好
- 许可证过滤：API 无按许可过滤参数，`extmetadata.LicenseShortName/LicenseUrl` 拿到后**客户端过滤**（PD/CC0/CC BY/BY-SA 收，NC/ND 拒）。也可用检索关键词（如 `incategory:` 类目）收窄，类目名未核验
- 作者：`extmetadata.Artist`（HTML，需清洗）是作品作者；`imageinfo[0].user` 是上传者账号（常是 bot，如实测 OptimusPrimeBot）——落库应存 Artist，上传者仅辅助
- 限速（官方数字）：
  - 合规 User-Agent 的未登录 bot：**200 req/min**；不报 UA（仅 IP）：10 req/min；429/503 带 `Retry-After`（https://www.mediawiki.org/wiki/Wikimedia_APIs/Rate_limits ）
  - Action API Etiquette：读请求无硬限速但不许伤站点，建议串行、批量（`titles=A|B|C`）、gzip、设 `maxlag`（https://www.mediawiki.org/wiki/API:Etiquette ）
  - User-Agent 政策（强制，含联系方式）：https://foundation.wikimedia.org/wiki/Policy:Wikimedia_Foundation_User-Agent_Policy
- 坑：Artist 是 HTML；大文件直链响应可能带 `utm_` 追踪参数（实测有），下载时去除即可；批量全量导出官方不建议走 Action API（Etiquette 明说，转 https://dumps.wikimedia.org ）

## 2. Internet Archive

- 三个无鉴权 API（均已 **实测**，2026-12-14）：
  1. 搜索：`https://archive.org/advancedsearch.php?q=collection:nasa AND mediatype:movies&fl[]=identifier&fl[]=licenseurl&fl[]=creator&fl[]=title&rows=2&page=1&output=json` —— Lucene 语法；`collection:nasa` 实测 13,781 条 mediatype:movies
  2. 条目元数据：`https://archive.org/metadata/{identifier}` → `metadata{title,creator,licenseurl?}` + `files[]`（`format: "h.264"` 的 `.mp4`、`Ogg Video` 的 `.ogv`）；文件下载 `https://archive.org/download/{id}/{filename}`
  3. 批量列举：`https://archive.org/services/search/v1/scrape?q=...&fields=identifier,licenseurl,creator&count=100` —— **count 最小 100**（实测传 2 报 `RangeException`），cursor 分页，适合采集器走这个而不是深翻 advancedsearch
- 许可证：`licenseurl` 字段指向 CC deed（实测 feature_films 集合 `licenseurl:[* TO *]` 命中 9,200 条，其中混有 CC BY 4.0、**CC BY-NC 4.0**、CC BY-NC-ND——必须按 deed 过滤 NC/ND）。`licenseurl` 是可选字段，无该字段的条目许可状态不明，需默认排除或人工核
- 查询注意：`licenseurl:*:*` 会把字段解析器搞挂（实测报 malformed），通配用 `licenseurl:[* TO *]`
- 限速：**无官方数字**。官方 bots 指南（https://archive.org/developers/bots.html ）：自动化请求必须带可识别 UA（LLM/agent 需标明所用模型）、批量操作加延时、遵守 429 + `Retry-After`、指数退避
- ToS 落点：https://archive.org/about/terms.php （页面为 JS 渲染，条款细节未核验）；数据本身许可在条目级 licenseurl/metadata 中标注
- 大集合：feature_films、nasa（NASA 官方镜像，许可多为 PD/CC）；逐条 metadata 获取是 N+1 请求，量级大时优先 scrape API

## 3. NASA Image and Video Library

- Base URL：`https://images-api.nasa.gov`；**完全无鉴权、无 key**（实测直接 GET 成功）
- 端点（均 **实测**）：
  - `GET /search?q=jupiter&media_type=video&page_size=2&page=1` → COSMOS 风格 `collection.items[].data[0]`：`nasa_id`、`title`、`description`、`center`、`photographer`、`secondary_creator`、`date_created`、`keywords`、`album`；`links[]` 提供缩略图与 `captions` srt
  - `GET /asset/{nasa_id}` → 全部文件 URL 列表：`~orig.mov`、`~medium.mp4`、`~mobile.mp4`、`~preview.mp4`、`.srt`
  - `GET /metadata/{nasa_id}` → 指向 metadata.json；`GET /album/{name}` 可用
  - `page_size=200` 实测被接受（文档化上限未核验）
- 许可证：全库为 NASA 作品，公有领域（NASA 官方媒体使用指南；具体指南页未核验 URL）。署名惯例保留 `photographer`/`center` 即可满足
- 三要素：来源 URL 用 images.nasa.gov 详情页（`https://images.nasa.gov/details/{nasa_id}`，未实测跳转）+ asset 文件 URL；许可 = PD；作者 = `photographer`/`secondary_creator`
- 限速：**未核验**（官方 PDF 文档 https://images.nasa.gov/docs/images.nasa.gov_api.pdf 现返回 JS 壳，实测无速率头）。建议客户端保守自限（如 5 req/s）并处理 429
- 格式：mp4（多码率）+ mov 原始 + srt 字幕；无 webm，生成端需自行转码或接受 mp4

## 4. Smithsonian Open Access（3D）

- Base URL：`https://api.si.edu/openaccess/api/v1.0/`；**需要免费 API key**（实测无 key 返回 `API_KEY_MISSING`；申请入口 `https://edan.si.edu/openaccess/signup/form`，来源 edan 文档页 https://edan.si.edu/openaccess/docs/ ）
- `/search`（q/rows/start 参数）与 `/content/{id}` 端点为公开常见用法，但官方技术文档页（si.edu/openaccess/api、technical-documentation）当前返回 403，**参数细节未核验**
- Open Access 内容按 SI 政策为 **CC0**（https://www.si.edu/openaccess ，条款页未核验细节）；全库 1100 万+ 元数据另有 AWS Registry of Open Data 全量 dump（按单位分桶的 line-delimited JSON，官方 repo https://github.com/Smithsonian/OpenAccess ，2026-05 已归档转 AWS）
- 3D：3d.si.edu 的 3D 模型属 Open Access（CC0）；**经 API 拿到 3D 文件下载链路（3d-api.si.edu / voyager）未核验**——实测盲猜 id 返回 404，需先拿 key 后按真实记录的 `mediaResources` 核验。接入难度评级主要卡在这里
- 适合：博物馆级精品模型补充；不适合作为首期主力（key 审批 + 下载链路不透明）

## 5. Poly Haven

- 全库 **CC0**（站点描述、每个 asset 描述均标 CC0，实测）；无鉴权
- API（均 **实测**，2026-12-14）：
  - `GET https://api.polyhaven.com/assets?type=models` → 全量资产字典（一次性拿全，含 `authors`、`categories`、`tags`、`polycount`、`thumbnail_url`、`download_count`）
  - `GET https://api.polyhaven.com/info/{id}` → `authors: {"名字": "All"}`（作者）等元数据；注意 asset id 大小写敏感（`ArmChair_01`，实测小写 404）
  - `GET https://api.polyhaven.com/files/{id}` → 每分辨率 `gltf` 段：`ArmChair_01.gltf` + `.bin` + 贴图 jpg 的**直链 URL + size + md5**（CDN `dl.polyhaven.org`）
- 三要素：来源 URL `https://polyhaven.com/a/{id}`；许可 = CC0（全库）；作者 = `info.authors`
- 格式：glTF（.gltf + .bin + 贴图）实测存在；GLB/USDZ/blend 是否也有未核验（files 响应按格式分节）
- 限速：无官方数字（未核验）；官方未提供鉴权，社区惯例是克制使用、本地缓存全量索引（assets 端点一次即全量，天然适合）
- 落库最省事的源：全量索引 + md5 直链 + 全库 CC0 无许可歧义

## 6. Sketchfab

- 搜索（**实测**，无鉴权）：
  `GET https://api.sketchfab.com/v3/search?type=models&downloadable=true&license=cc0&count=2`
  - `license` 为**单值**（实测 `license=cc0,cc3` 报 400 `Select a valid choice`）；合法值（官方 swagger https://docs.sketchfab.com/data-api/v3/swagger.json ）：`by, by-sa, by-nd, by-nc, by-nc-sa, by-nc-nd, cc0, ed, st`（ed=Editorial，st=Standard/无 CC）→ toresa 只采 `cc0` / `by` / `by-sa`，每个值单独一轮查询
  - 其他参数（swagger）：`q`、`animated`、`categories`、`tags`、`user`、`sort_by`、`min/max_face_count`、`published_since`、`staffpicked`
  - 响应含 `uid`、`name`、`viewerUrl`（署名用的来源 URL）、`user`（作者）、`isDownloadable`、cursor 分页（`cursors.next` / `next` URL）
- 下载（**关键风险点**）：
  - `GET /v3/models/{uid}/download` **必须带鉴权**（实测无 token 返回 `Authentication credentials were not provided.`）；swagger 定义 `security: Token`（`Authorization` 请求头）。官方下载文档页 docs.sketchfab.com 当前 403，token 应为 API token 或 OAuth2、以及是否限本人可下载模型，**未核验**
  - 成功返回临时 URL（swagger `ModelDownload.gltf.{url,expires}`，expires 示例 300 秒），下载 gltf 归档
  - **429 明示存在**（swagger 响应码定义："Too many requests"），无具体数字
- ToS（https://sketchfab.com/terms ，2026-10-27 版）：
  - §4.2.4 官方**允许**经下载 API 在第三方应用中下载内容，但要求鉴权、遵守账号计划限制，且下载者对内容许可合规负责
  - §5 **禁止**为向他人发布/分发而收集、聚合、爬取 Sketchfab 内容——采集器应只经 API 按需取、落库后对外提供的是我们自己的署名信息而非批量再分发原目录
  - §5 / §15a **禁止收集 NoAI 标记内容用于生成式 AI 数据集/训练**——toresa 是 AI 素材再造平台，接入时必须识别并排除带 NoAI 声明的模型（字段/过滤参数未核验），否则违规
  - §5 公平使用：用量超过 Self-Serve 用户 99% 时平台可收费、要求升级或封号
- 结论：可接入但属「中」难度——搜索便宜（无鉴权），下载必须账号 + token，且 NoAI 禁令与平台 AI 属性存在结构性冲突，建议只作补充源并严格过滤

## 7. Quaternius / Kenney（打包直下，无 API）

- Quaternius：官网 license 页明示 **CC0**（https://quaternius.com/license.html 实测含 CC0 字样）；整包 zip 下载（每包含 GLB/glTF/FBX 等多格式，包内格式清单未核验）
- Kenney：官方 support 页明示 "public domain licensed (CC0)、Attribution is not required"（https://kenney.nl/support ）
- 均无搜索/列表 API；格式与文件清单以包内 LICENSE/README 为准
- 接入方式建议：首期人工下载精选包，解包后按 toresa 源素材三要素补来源 URL + CC0 + 作者，一次性入库；不做程序化采集

## 8. Blender Open Movies

- 影片（Big Buck Bunny、Sintel、Spring、Charge 等）以 Creative Commons Attribution 授权开放下载（历史事实；站点 studio.blender.org 对爬虫 403，**实测**无法在线核验具体 CC-BY 版本——未核验）
- 无 API、无搜索；片目固定且少
- 建议：与 Quaternius 同路——人工收录片目（源 URL + CC-BY + Blender 基金会署名），一次性入库

---

## 不可用 / 不推荐源及理由

| 源 | 理由 |
|---|---|
| Openverse | 仅 images + audio 两个媒体端点，无 video/3D（见 `openverse.md`）；不适用本里程碑 |
| YouTube | 无开放许可检索维度；CC-BY 视频存在但下载一律违反 YouTube ToS |
| Vimeo | 无按许可过滤的公开搜索 API；开放许可内容零散 |
| ccMixter | 纯音频，本里程碑不涉及 |
| poly.pizza | API 存在但需 key 且官方文档 404（实测），三要素返回结构、限速、署名要求均未核验；等文档出现再评估 |
| Sketchfab 作为首期主力 | 见上：NoAI 禁令 + 下载鉴权 + 99% 用量条款，结构性风险大于收益 |

## 接入难度评级依据（对齐 openverse 客户端骨架）

- **低** = 无鉴权 REST + 可按许可过滤（或全库单一许可）+ 三要素字段稳定可得 + 文档明确限速 → Wikimedia Commons、Internet Archive、NASA、Poly Haven
- **中** = 搜索无鉴权但下载/全量需账号鉴权、或需 API key 审批、或关键链路未核验 → Sketchfab（OAuth/token + ToS 约束）、Smithsonian（key + 3D 下载未核验）
- **高** = 无 API 纯人工/爬虫 → Quaternius、Kenney、Blender Open Movies（但均为一次性人工成本，量小可接受）

## 首期推荐

1. **NASA Image and Video Library**（低）：零鉴权零限速文档负担，全库 PD 无许可歧义，`photographer` + `nasa_id` + asset 直链即三要素，视频 mp4 现成
2. **Internet Archive**（低）：scrape API 批量列举 + metadata 逐条落库，`licenseurl` 过滤 CC BY/BY-SA/PD，feature_films/nasa 两个集合起量
3. **Wikimedia Commons**（低）：与 IA/NASA 补差集，extmetadata 三要素齐全，注意 200 req/min 与 UA 政策、Artist HTML 清洗
4. **Poly Haven**（低）：3D 侧唯一「全库 CC0 + glTF 直链 + md5」源，`assets?type=models` 一次全量，最省事
5. 缓做：Smithsonian（先申请 key 核验 3D 下载链路）、Sketchfab（先核验 NoAI 过滤与 token 类型再评估）、Quaternius/Kenney/Blender（走人工一次性导入，不写采集器）

## 真机核对项（#73 采集实现遗留）

实现：`back/pkg/manager/ccsources/`（客户端）与 `back/pkg/manager/services/material/collect_video.go`、`collect_model.go`（采集落库）。以下请求/响应形状仅对 httptest fake 验证过，真实端点行为需真机核对（CODING_STANDARDS 规则 8）；来源标注为「官方文档 / #70 实测 / 假设」。

| 源 | 已有一手材料 | 仅 fake 验证、真机待核对 |
|---|---|---|
| NASA | /search 与 /asset 响应形状（#70 实测）；文件直链优先级（~medium.mp4）为**假设**（文档未给码率清单） | page_size 实际上限；429 是否带 Retry-After |
| Internet Archive | advancedsearch `fl[]`/`output=json` 与 /metadata `files[].format`（#70 实测） | /download 302 到分布节点的跟随与限速（fake 只验了请求形状；HTTP 客户端标准跟随）；批量采集时的退避行为 |
| Wikimedia Commons | generator=search + imageinfo 响应形状（#70 实测） | `gsroffset` 翻页与 `iiextmetadatafilter` 组合的真实响应（#70 只实测了首页）；LicenseShortName 全量值域（解析器只认 PD/CC0/CC BY/BY-SA 形态，其余拒收——拒收属安全侧） |
| Poly Haven | /assets?type=models 与 /files/{id} 响应形状（#70 实测） | **`files.gltf.<分辨率>.include` 的键名为「相对路径文件名」是假设**（#70 记录了 .bin/贴图直链存在，未记录键名形态）；若真机键名不同，zip 成员路径需适配。`2k` 分辨率键存在性同为假设，缺失时回退字典序首档 |
| 四源共用 | — | 统一 1 req/s 自限速（从紧方向，无需放宽验证）；UA 合规性（Wikimedia UA 政策要求的联系方式字段当前只有仓库链接） |
