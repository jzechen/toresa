package mdb

import "time"

// 自有素材（Own Upload，#61/#79）：内置虚拟来源，不经来源站点、由用户
// 直接上传进平台。来源（creator）记上传人，许可证记自有（own），
// 地址为平台内部存储（minio:// URI），不依赖外部 URL。
const (
	SourceOwnUpload = "own-upload" // 内置虚拟来源标识（SourceMaterial.source）
	LicenseOwn      = "own"        // 自有许可证（SourceMaterial.license）
)

// 源素材状态（状态机：已采集 → 改造中 → 待审 → 上架/淘汰；
// 改造失败停留"改造中"并记录错误，可重试）
const (
	SourceMaterialCollected     = "collected"      // 已采集
	SourceMaterialRefining      = "refining"       // 改造中
	SourceMaterialPendingReview = "pending_review" // 待审（本票不做初筛，变体直接进入待审）
)

// 改造任务状态（失败停留 failed 并记录错误，可重试）
const (
	RefineTaskPending   = "pending"   // 已创建待执行
	RefineTaskRunning   = "running"   // 执行中
	RefineTaskSucceeded = "succeeded" // 全部源素材处理完成且无失败
	RefineTaskFailed    = "failed"    // 存在失败，错误已记录
)

// 改造任务素材类型（一任务一类型，#61）与改造方式。
// 历史任务（字段落库前创建）缺省视为 image + regeneration。
const (
	MediaTypeImage = "image" // 图像（现网流水线）
	MediaTypeAudio = "audio" // 音频（音乐/音效/TTS，#61）
	MediaTypeVideo = "video" // 视频（≤5s 短片段，#68/#73）
	MediaTypeModel = "model" // 3D 模型（glTF/STL，#68/#73）

	ModeRegeneration = "regeneration" // 再生成：源素材 → caption → 文生
	ModeTransform    = "transform"    // 变换：源素材为底 remix/repaint（音频 a2a，#61）
)

// 采集任务状态（失败停留 failed 并记录错误，可重试）
const (
	CollectTaskPending   = "pending"   // 已创建待执行
	CollectTaskRunning   = "running"   // 执行中
	CollectTaskSucceeded = "succeeded" // 全部页完成
	CollectTaskFailed    = "failed"    // 失败，记录错误
)

// 素材状态（状态机：待审 → 上架/淘汰。初筛产生淘汰（低分/判重），
// 终审裁决流转上架/淘汰；淘汰保留记录但不对外可见）
const (
	AssetPendingReview = "pending_review" // 待审（通过初筛）
	AssetPublished     = "published"      // 上架（终审通过）
	AssetRejected      = "rejected"       // 淘汰（初筛低分/感知指纹判重，或终审不通过），保留记录但不进入待审队列
	// AssetSuperseded 已被取代（GLOSSARY）：旧改造尝试中未上架的变体，因新尝试
	// 产出而不再作为当前结果（票 #115 不再删除而是标记留史）；不进入待审队列
	// 与浏览网格，可预览（spec §3.1）
	AssetSuperseded = "superseded"
)

// 改造尝试状态（spec material-lineage §2.2，票 #115）：尝试随执行推进，
// 终态 succeeded/failed；pending 为文档创建与执行解耦时的初值（当前分配即执行）
const (
	AttemptPending   = "pending"   // 已分配待执行
	AttemptRunning   = "running"   // 执行中
	AttemptSucceeded = "succeeded" // 变体全部产出
	AttemptFailed    = "failed"    // 执行失败，错误已记录
)

// 淘汰原因（初筛阶段）
const (
	AssetRejectLowScore  = "score_below_threshold" // 美学分低于初筛阈值
	AssetRejectDuplicate = "duplicate"             // 感知指纹判重（与未淘汰素材雷同）
)

// 终审裁决取值
const (
	ReviewDecisionPublish = "publish" // 通过 → 上架
	ReviewDecisionReject  = "reject"  // 淘汰 → 淘汰
)

// 采集任务类型（openverse 覆盖 image/audio；视频与 3D 走专用开放许可源，#73）
const (
	CollectTaskTypeOpenverse = "openverse"
	CollectTaskTypeNASA      = "nasa"      // NASA Image and Video Library（视频，全库 PD）
	CollectTaskTypeArchive   = "archive"   // Internet Archive（视频，licenseurl 过滤）
	CollectTaskTypeCommons   = "commons"   // Wikimedia Commons（视频，extmetadata 过滤）
	CollectTaskTypePolyHaven = "polyhaven" // Poly Haven（3D，全库 CC0）
)

// 导出包状态（状态机：pending → packing → ready；失败 failed 并记录错误。
// 打包异步进行：素材文件在 MinIO，同步打包会撞请求超时，进度落库供轮询）
const (
	ExportPending = "pending" // 已创建待打包
	ExportPacking = "packing" // 打包中
	ExportReady   = "ready"   // 打包完成，zip 可下载
	ExportFailed  = "failed"  // 打包失败，错误已记录
)

// SourceMaterial 源素材：从开放许可聚合 API（Openverse）与专用开放许可源
// （NASA/Internet Archive/Wikimedia Commons/Poly Haven，#73）采集的原始素材
// 元数据。来源 URL 全局唯一约束保证重复采集不产生重复源素材；
// license/attribution/creator 字段满足 CC 署名义务。
// 音频源素材（#63）：采集时即下载文件入 MinIO（duration/filetype 为音频元数据，
// storage_key 指向 sources/… 对象）；图像链路维持实时代理，storage_key 为空。
// 视频/3D 源素材（#73）：同音频采集即下载（视频单文件 / 3D 为 glTF 打包 zip），
// _id 带来源前缀（如 nasa:…/polyhaven:…）防跨源冲突。
// 自有素材（#79）：业务端上传，License/Source 标记 own，storage_key/file_type
// 指向本地对象（ADR-0004）。
type SourceMaterial struct {
	Id_               string    `bson:"_id"`        // 源站素材标识（openverse 原样；#73 各源带前缀）
	MediaType         string    `bson:"media_type"` // 素材类型：image/audio（#61）、video/model（#73）
	TaskID            string    `bson:"task_id"`    // 采集自哪个任务
	Keyword           string    `bson:"keyword"`    // 采集关键词
	Title             string    `bson:"title"`
	SourceURL         string    `bson:"source_url"`            // 原图/音频 URL（源站 CDN），唯一
	Thumbnail         string    `bson:"thumbnail"`             // 缩略图 URL（源站/聚合 API 提供，可空）
	StorageKey        string    `bson:"storage_key,omitempty"` // 本地存储对象 key（ADR-0004）：音频采集（#63）与自有素材（#79）文件在 MinIO 的对象 key；图像采集为空
	FileType          string    `bson:"file_type,omitempty"`   // 本地存储对象 Content-Type（取流回传用，#79）；采集音频为空（按 Filetype 推导）
	ForeignLandingURL string    `bson:"foreign_landing_url"`   // 源站落地页，署名指向
	License           string    `bson:"license"`
	LicenseVersion    string    `bson:"license_version"`
	LicenseURL        string    `bson:"license_url"`
	Creator           string    `bson:"creator"`
	CreatorURL        string    `bson:"creator_url"`
	Attribution       string    `bson:"attribution"`
	Provider          string    `bson:"provider"`
	Source            string    `bson:"source"`
	Width             int32     `bson:"width"`
	Height            int32     `bson:"height"`
	Duration          int32     `bson:"duration"`                // 音频时长（毫秒，#63）；图像恒为 0
	Filetype          string    `bson:"filetype"`                // 容器格式：音频 mp3/ogg/wav…（#63）、视频 mp4/webm、3D 打包 zip（#73）
	Caption           string    `bson:"caption"`                 // 特征描述：改造阶段生成（ADR-0003）
	RefineError       string    `bson:"refine_error"`            // 最近一次改造失败的错误，成功后清空
	ArchivedAt        time.Time `bson:"archived_at,omitempty"`   // 图片源按需归档完成时间（#114）；未归档为零值
	ArchiveError      string    `bson:"archive_error,omitempty"` // 最近一次按需归档失败原因（#114）；成功后清空
	// ArchiveExt 归档对象扩展名（#114）：首次派生（URL 扩展名白名单 → 响应
	// Content-Type 回退）后即持久化，重试复用同一扩展名复写同一对象——派生
	// 依赖响应 Content-Type，不持久化则重试时类型变化会换对象 key 留孤儿
	// （CODING_STANDARDS 规则 5）
	ArchiveExt  string    `bson:"archive_ext,omitempty"`
	Status      string    `bson:"status"`
	CollectedAt time.Time `bson:"collected_at"`
	UpdatedAt   time.Time `bson:"updated_at"`
}

// RefineTask 改造任务：对一批源素材执行 Caption → 再生成 的配置与进度。
// 失败的源素材停留"改造中"并记录错误，可再次触发重试。
type RefineTask struct {
	Id_             string    `bson:"_id"`
	MediaType       string    `bson:"media_type"`       // 素材类型：image/audio，一任务一类型（#61）
	Mode            string    `bson:"mode"`             // 改造方式：regeneration/transform
	CaptionProfile  string    `bson:"caption_profile"`  // 视觉理解 profile 名
	GenerateProfile string    `bson:"generate_profile"` // 图片生成 profile 名
	VariantCount    int32     `bson:"variant_count"`    // 每条源素材的变体数（4~8）
	SourceIDs       []string  `bson:"source_ids"`
	Status          string    `bson:"status"`
	DoneCount       int32     `bson:"done_count"`      // 已处理完（成功+失败）的源素材数
	SucceededCount  int32     `bson:"succeeded_count"` // 全部变体产出的源素材数
	FailedCount     int32     `bson:"failed_count"`    // 改造失败的源素材数
	Error           string    `bson:"error"`
	CreatedAt       time.Time `bson:"created_at"`
	UpdatedAt       time.Time `bson:"updated_at"`
}

// Asset 素材：由源素材改造产出的变体（ADR-0003：caption 再生成）。
// 初筛在入库前完成：美学分与感知指纹随变体持久化；低于阈值或判重淘汰的
// 变体保留完整记录（含分数与淘汰原因），但不出现在待审队列。
// 文件在 MinIO，这里只存元数据（ADR-0004）。
type Asset struct {
	Id_       string `bson:"_id"`
	MediaType string `bson:"media_type"` // image（音频/视频/3D 预留）
	SourceID  string `bson:"source_id"`  // 所属源素材
	TaskID    string `bson:"task_id"`    // 产出该变体的改造任务
	VariantNo int32  `bson:"variant_no"` // 同源素材同一尝试内的序号（1 起）
	// Attempt 所属改造尝试（票 #115，spec material-lineage §2.1）：变体唯一键
	// (source_id, attempt, variant_no) 的一维；存量数据回填 1
	Attempt      int32   `bson:"attempt"`
	Status       string  `bson:"status"`
	StorageKey   string  `bson:"storage_key"`             // MinIO 对象 key
	Profile      string  `bson:"profile"`                 // 生成 profile 名
	Model        string  `bson:"model"`                   // 生成模型
	Prompt       string  `bson:"prompt"`                  // 由 Caption 驱动的生成提示词
	Seed         int64   `bson:"seed"`                    // 随机种子，可追溯可复现
	Score        float64 `bson:"score"`                   // 初筛美学分（未启用初筛时为 0）
	Phash        int64   `bson:"phash"`                   // 感知指纹（64 位 pHash，位型保存在 int64 中）
	Afp          int64   `bson:"afp"`                     // 音频指纹（#84，chromaprint 64 位规约，位型保存在 int64 中，0 表示无指纹）
	Vfp          int64   `bson:"vfp"`                     // 视频指纹（#71 预留，位型保存在 int64 中，0 表示无指纹；#74 v1 抽帧指纹缺席恒 0，见票-resolution）
	RejectReason string  `bson:"reject_reason,omitempty"` // 淘汰原因（未淘汰为空）
	// SnapshotKey 3D 变体的快照对象 key（#75，assets/{src}/v{n}.snapshot.png）：
	// 生成工作流顺带产出的预览帧，仅作 3D 初筛 vl 打分输入与备查，UI 不消费
	//（#71 定稿）；非 3D 变体为空
	SnapshotKey string `bson:"snapshot_key,omitempty"`
	// 终审审计三件套（票 #120，spec material-lineage §2.2/§6）：审核人取管理端
	// JWT username，ReviewedAt 为裁决时间，ReviewNote 为可空裁决理由（旧调用
	// 不传 = 无理由）。待审素材三字段均为零值。
	ReviewedBy string    `bson:"reviewed_by,omitempty"`
	ReviewedAt time.Time `bson:"reviewed_at,omitempty"`
	ReviewNote string    `bson:"review_note,omitempty"`
	CreatedAt  time.Time `bson:"created_at"`
}

// SourceAttempt 改造尝试（票 #115，spec material-lineage §2.2 / ADR-0013 §2）：
// 同一源素材的每次改造是一次尝试，只增不覆盖。特征描述（caption）按尝试留存
// 于本文档；source_material.caption 继续保存最新值，供列表与再次改造复用。
// 唯一约束 (source_id, attempt)（并发触发由唯一索引兜底，CODING_STANDARDS 规则 5）。
// task_id 记录产出该尝试的改造任务（#117 事件按 source/task/attempt 关联）。
type SourceAttempt struct {
	Id_             string    `bson:"_id"`
	SourceID        string    `bson:"source_id"`        // 所属源素材
	Attempt         int32     `bson:"attempt"`          // 尝试序号（1 起，该源内递增）
	TaskID          string    `bson:"task_id"`          // 产出该尝试的改造任务
	MediaType       string    `bson:"media_type"`       // 素材类型：image/audio/video/model
	Mode            string    `bson:"mode"`             // 改造方式：regeneration/transform
	CaptionProfile  string    `bson:"caption_profile"`  // 视觉理解 profile 名（model 任务为空）
	GenerateProfile string    `bson:"generate_profile"` // 生成 profile 名
	Model           string    `bson:"model"`            // 生成模型（profile 快照解析值）
	Caption         string    `bson:"caption"`          // 本次尝试的特征描述/转写（成功后写入）
	Status          string    `bson:"status"`           // pending/running/succeeded/failed
	Error           string    `bson:"error"`            // 失败原因（failed 时有效，成功为空）
	StartedAt       time.Time `bson:"started_at"`       // 尝试开始时间
	FinishedAt      time.Time `bson:"finished_at"`      // 尝试终态时间（未终态为零值）
}

// CollectTask 采集任务：一次 Openverse / 专用开放许可源（#73）采集的配置与进度。
type CollectTask struct {
	Id_        string    `bson:"_id"`
	Type       string    `bson:"type"`
	MediaType  string    `bson:"media_type"` // 素材类型：image（历史任务缺省）/audio（#63）/video、model（#73）
	Keyword    string    `bson:"keyword"`
	Pages      int32     `bson:"pages"`
	Licenses   []string  `bson:"licenses"`
	Status     string    `bson:"status"`
	DonePages  int32     `bson:"done_pages"`
	FoundCount int32     `bson:"found_count"`
	SavedCount int32     `bson:"saved_count"`
	Error      string    `bson:"error"`
	CreatedAt  time.Time `bson:"created_at"`
	UpdatedAt  time.Time `bson:"updated_at"`
}

// 导出选择项类别（票 #118，spec material-lineage §4.1）：谱系上的阶段产物。
// log 类别随 #119（流程日志）加入。
const (
	ExportKindSource   = "source"   // 源素材原文件
	ExportKindCaption  = "caption"  // 某次尝试的特征描述
	ExportKindVariant  = "variant"  // 改造变体
	ExportKindSnapshot = "snapshot" // 3D 变体快照
	ExportKindLog      = "log"      // 源素材流程日志（JSONL，#119）
)

// ExportItem 导出选择项（票 #118，spec §4.1）：勾选的谱系阶段产物，
// 归一化后落库于 exports.items。attempt 仅 caption 语义必需（第几次尝试的
// 特征描述，缺省取最新）；variant/snapshot 的 id 为全局唯一 assetID，
// attempt 随文档，请求值仅作提示不参与寻址。
type ExportItem struct {
	Kind    string `bson:"kind"`
	ID      string `bson:"id"`
	Attempt int32  `bson:"attempt,omitempty"`
}

// Export 导出包：一次批量导出（勾选的谱系阶段产物）的异步打包任务。
// 素材文件与 zip 产物都在 MinIO，这里只存任务状态与产物指针（ADR-0004）。
type Export struct {
	Id_ string `bson:"_id"`
	// AssetIDs 兼容字段：本次导出的变体素材 id（去重保序）。items 契约（票 #118）
	// 下由归一化的 variant 项回填，旧 assetIDs 请求原样保留，旧查询不破坏。
	AssetIDs []string `bson:"asset_ids,omitempty"`
	// Items 归一化后的选择项（票 #118，spec §4.1）：assetIDs 旧契约折算为
	// variant 项后与显式 items 合并去重，打包只消费本字段
	Items []ExportItem `bson:"items,omitempty"`
	// includeUpstream/includeLogs 打包开关（spec §4.1，缺省均 true）：
	// upstream 补全选中项的源文件与对应尝试 caption；logs 随包每源一份
	// JSONL 谱系日志（#119）
	IncludeUpstream bool `bson:"include_upstream"`
	IncludeLogs     bool `bson:"include_logs"`
	// IncludeDownstream 完整谱系开关（spec §4.1，缺省 false，#119）：选中
	// source 时带入该源全部尝试的变体/快照/caption/日志（含 superseded 与
	// rejected，状态如实标注）
	IncludeDownstream bool `bson:"include_downstream"`
	// Warnings 打包警告（图片源归档失败等，票 #118）：非致命、同步进 manifest
	Warnings []string `bson:"warnings,omitempty"`
	// Summary 展开后的清单摘要（spec §2.2，票 #119）：打包完成时按 manifest
	// 实际打包条目按 kind 计数（includeUpstream/includeDownstream 补全后的
	// 全量，非请求侧 items），供状态查询回读；完整清单以包内 manifest.json 为准
	Summary   *ExportSummary `bson:"summary,omitempty"`
	Status    string         `bson:"status"`
	ObjectKey string         `bson:"object_key,omitempty"` // zip 产物的 MinIO key（ready 后有效）
	SizeBytes int64          `bson:"size_bytes"`           // zip 字节数（ready 后有效）
	Error     string         `bson:"error,omitempty"`      // 失败原因（failed 时有效）
	CreatedAt time.Time      `bson:"created_at"`
	UpdatedAt time.Time      `bson:"updated_at"`
}

// ExportSummary 导出包展开后的清单摘要（票 #118/#119，spec §2.2「存储展开后
// 的清单摘要与 warnings，供状态查询回读」）：打包完成时按 manifest 实际打包
// 条目按 kind 计数；warnings 与 zip 字节数在 Export 顶层（warnings/size_bytes），
// 完整清单以包内 manifest.json 为准，这里只留轻量计数。
type ExportSummary struct {
	SourceCount   int32 `bson:"source_count"`
	CaptionCount  int32 `bson:"caption_count"`
	VariantCount  int32 `bson:"variant_count"`
	SnapshotCount int32 `bson:"snapshot_count"`
	LogCount      int32 `bson:"log_count"`
}

// AdminAccount 管理端管理员账号（ADR-0006）：settings 集合中 `_id` 固定为
// "admin" 的单文档；密码只存 bcrypt 哈希，首启无账号时从 yaml/env 引导初始化。
type AdminAccount struct {
	Id_          string    `bson:"_id"` // 恒为 "admin"
	Username     string    `bson:"username"`
	PasswordHash string    `bson:"password_hash"`
	CreatedAt    time.Time `bson:"created_at"`
	UpdatedAt    time.Time `bson:"updated_at"`
}

type Account struct {
	Id_      string `bson:"_id"`
	Password string `bson:"password"`
	Cookie   string `bson:"cookie"`
	Status   string `bson:"status"`
}

type Tweets struct {
	Id_             string `bson:"_id"`
	WeiboUrl        string `bson:"weibo_url"`
	CreatedAt       string `bson:"created_at"`
	LikeNum         int32  `bson:"like_num"`
	RepostNum       int32  `bson:"repost_num"`
	CommentNum      int32  `bson:"comment_num"`
	Content         string `bson:"content"`
	UserId          string `bson:"user_id"`
	Tool            string `bson:"tool"`
	ImageUrl        string `bson:"image_url"`
	VideoUrl        string `bson:"video_url"`
	OriginWeibo     string `bson:"origin_weibo"`
	LocationMapInfo string `bson:"location_map_info"`
	CrawlTime       int32  `bson:"crawl_time"`
}

type Information struct {
	Id_               string `bson:"_id"`
	Nickname          string `bson:"nick_name"`
	Gender            string `bson:"gender"`
	Province          string `bson:"province"`
	City              string `bson:"city"`
	BriefIntroduction string `bson:"brief_introduction"`
	Birthday          string `bson:"birthday"`
	TweetsNum         int32  `bson:"tweets_num"`
	FollowsNum        int32  `bson:"follows_num"`
	FansNum           int32  `bson:"fans_num"`
	SexOrientation    string `bson:"sex_orientation"`
	Sentiment         string `bson:"sentiment"`
	VipLevel          string `bson:"vip_level"`
	Authentication    string `bson:"authentication"`
	Labels            string `bson:"labels"`
	CrawlTime         int32  `bson:"crawl_time"`
}

type Relationships struct {
	Id_        string `bson:"_id"`
	FanId      string `bson:"fan_id"`
	FollowedId string `bson:"followed_id"`
	CrawlTime  int32  `bson:"crawl_time"`
}

type Comment struct {
	Id_           string `bson:"_id"`
	CommentUserId string `bson:"comment_user_id"`
	Content       string `bson:"content"`
	WeiboUrl      string `bson:"weibo_url"`
	CreatedAt     string `bson:"created_at"`
	LikeNum       int32  `bson:"like_num"`
	CrawlTime     int32  `bson:"crawl_time"`
}

// agent 消息角色（OpenAI 兼容 chat message role）
const (
	AgentRoleSystem    = "system"
	AgentRoleUser      = "user"
	AgentRoleAssistant = "assistant"
	AgentRoleTool      = "tool"
)

// AgentToolCall 内嵌在 assistant 消息里的工具调用请求（OpenAI 兼容协议子集）。
type AgentToolCall struct {
	ID        string `bson:"id"`
	Name      string `bson:"name"`
	Arguments string `bson:"arguments"` // JSON 字符串（协议如此）
}

// AgentChatMessage agent 会话内嵌消息（spec §8：单会话单文档内嵌，不单独成集合）。
// 工具协议消息（role=tool / 携带 tool_calls 的 assistant）同样入库保全过程，
// 对外历史（GET /messages）过滤后只呈现 user/assistant 可读文本。
type AgentChatMessage struct {
	Id_        string          `bson:"_id"` // 消息级 ID（SSE done 帧 messageID 取此值）
	Role       string          `bson:"role"`
	Content    string          `bson:"content"`
	ToolCalls  []AgentToolCall `bson:"tool_calls,omitempty"`
	ToolCallID string          `bson:"tool_call_id,omitempty"`
	CreatedAt  time.Time       `bson:"created_at"`
}

// AgentChat agent 会话：会话元信息 + 内嵌全部消息。库内保留全量，
// 发送给模型的上下文取最近 AgentContextWindow 条滚动窗口（spec §8）。
type AgentChat struct {
	Id_       string             `bson:"_id"`     // chatID（ObjectID hex）
	Summary   string             `bson:"summary"` // 会话列表摘要：首条用户消息截断
	Messages  []AgentChatMessage `bson:"messages"`
	CreatedAt time.Time          `bson:"created_at"`
	UpdatedAt time.Time          `bson:"updated_at"`
}

// agent 确认卡状态
const (
	AgentConfirmPending = "pending" // 待确认（唯一可被 confirm/cancel 的状态）
	AgentConfirmDone    = "done"    // 已终态（确认执行或取消）
)

// AgentConfirm 待确认的写工具调用（确认卡，spec §8）：暂停时的对话快照
// 一并入库，确认后续跑不依赖内存状态；expires_at 到期未处理即作废
// （Mongo TTL 兜底清理 + 解析时显式校验双保险）。
type AgentConfirm struct {
	Id_       string             `bson:"_id"` // confirmID
	ChatID    string             `bson:"chat_id"`
	Tool      string             `bson:"tool"`
	Args      string             `bson:"args"`       // 原始 JSON 参数
	Summary   string             `bson:"summary"`    // 确认卡参数摘要
	CallID    string             `bson:"call_id"`    // 暂停处 tool_call 的协议 ID
	Messages  []AgentChatMessage `bson:"messages"`   // 暂停时完整对话（含系统提示词）
	ToolNames []string           `bson:"tool_names"` // 暂停时工具集名（续跑需同一声明）
	// ADK 续跑锚点（票 #107）：确认续跑复用挂起轮的 ADK 会话（工具确认
	// 事件流完整保留其中，续跑以原生确认应答回灌触发框架重派）；
	// window_len 记录快照中对话窗口的长度（前缀注入据此切片）。
	AdkSessionID     string `bson:"adk_session_id,omitempty"`
	AdkConfirmCallID string `bson:"adk_confirm_call_id,omitempty"`
	WindowLen        int    `bson:"window_len,omitempty"`
	// 护栏计数（本轮已确认发起的采集任务数 / 改造批数）
	CollectsUsed int       `bson:"collects_used"`
	RefinesUsed  int       `bson:"refines_used"`
	RoundsUsed   int       `bson:"rounds_used"` // 暂停前已用 tool-call 轮数
	Status       string    `bson:"status"`
	CreatedAt    time.Time `bson:"created_at"`
	ExpiresAt    time.Time `bson:"expires_at"`
}
