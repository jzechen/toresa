package mdb

import "time"

// 源素材状态（状态机：已采集 → 改造中 → 待审 → 上架/淘汰）
const (
	SourceMaterialCollected = "collected" // 已采集
)

// 采集任务状态（失败停留 failed 并记录错误，可重试）
const (
	CollectTaskPending   = "pending"   // 已创建待执行
	CollectTaskRunning   = "running"   // 执行中
	CollectTaskSucceeded = "succeeded" // 全部页完成
	CollectTaskFailed    = "failed"    // 失败，记录错误
)

// 采集任务类型
const (
	CollectTaskTypeOpenverse = "openverse"
)

// SourceMaterial 源素材：从开放许可聚合 API（Openverse）采集的原始素材元数据。
// 来源 URL 全局唯一约束保证重复采集不产生重复源素材；
// license/attribution/creator 字段满足 CC 署名义务。
type SourceMaterial struct {
	Id_               string    `bson:"_id"` // Openverse 素材标识
	MediaType         string    `bson:"media_type"` // 素材类型：image（音频/视频/3D 预留）
	TaskID            string    `bson:"task_id"`    // 采集自哪个任务
	Keyword           string    `bson:"keyword"`    // 采集关键词
	Title             string    `bson:"title"`
	SourceURL         string    `bson:"source_url"` // 原图 URL（源站 CDN），唯一
	ForeignLandingURL string    `bson:"foreign_landing_url"` // 源站落地页，署名指向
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
	Caption           string    `bson:"caption"` // 预留：改造阶段生成
	Status            string    `bson:"status"`
	CollectedAt       time.Time `bson:"collected_at"`
}

// CollectTask 采集任务：一次 Openverse 采集的配置与进度。
type CollectTask struct {
	Id_        string    `bson:"_id"`
	Type       string    `bson:"type"`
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
