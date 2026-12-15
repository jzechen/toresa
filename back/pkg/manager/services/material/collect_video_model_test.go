/**
 * @Time: 2026/12/15 12:00
 * @Author: jzechen
 * @File: collect_video_model_test.go
 * @Software: GoLand toresa
 */

package material_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jzechen/toresa/pkg/manager/config"
	"github.com/jzechen/toresa/pkg/manager/mdb"
	"github.com/jzechen/toresa/pkg/manager/storage"
	managergin "github.com/jzechen/toresa/pkg/manager/server/engine/gin"
	"github.com/jzechen/toresa/pkg/manager/services"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

// newSourcesTestEngine 装配视频/3D 采集源（#73）测试环境：四个源客户端全部
// 指向同一假源站（路径区分 NASA/IA/Commons/PolyHaven），对象存储用真 MinIO
// testcontainer（采集即下载链路要对真实对象存储断言）。
func newSourcesTestEngine(t *testing.T) (http.Handler, mdb.Interface, *storage.Client) {
	t.Helper()
	mgo := startMongo(t)
	cfg := newTestConfig("http://unused-openverse.invalid")
	store, storageCfg := startMinIOStorage(t)
	cfg.Storage = storageCfg

	srvURL := startFakeSources(t)
	cfg.Sources = config.SourcesConfig{
		UserAgent:        "toresa-test/0.1 (+https://github.com/jzechen/toresa)",
		RequestInterval:  time.Millisecond,
		PageSize:         2,
		MaxDownloadBytes: 1 << 20,
		NASABaseURL:      srvURL,
		ArchiveBaseURL:   srvURL,
		CommonsBaseURL:   srvURL,
		PolyHavenBaseURL: srvURL,
	}
	svc := services.NewHandler(cfg, mgo)
	return managergin.NewGinEngine(svc).CreateHandler(), mgo, store
}

// listSourcesByTask 读取某任务的源素材（按 _id 排序，稳定断言）。
func listSourcesByTask(t *testing.T, mgo mdb.Interface, taskID string) []mdb.SourceMaterial {
	t.Helper()
	coll, err := mgo.GetCollection("toresa_test", mdb.SourceMaterialCollection)
	require.NoError(t, err)
	cur, err := coll.Find(context.Background(), bson.D{{Key: "task_id", Value: taskID}})
	require.NoError(t, err)
	var sources []mdb.SourceMaterial
	require.NoError(t, cur.All(context.Background(), &sources))
	return sources
}

// startFakeSources 四源合一的假源站（路径区分；响应形状按
// docs/integrations/cc-video-3d-sources.md 实测记录构造）。
// 文件直链一律指向本假服务 /file/<name>，内容为 "bytes-of-<name>"。
func startFakeSources(t *testing.T) string {
	t.Helper()
	var srv *httptest.Server
	mux := http.NewServeMux()

	// NASA /search（media_type=video）
	mux.HandleFunc("/search", func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "video", r.URL.Query().Get("media_type"))
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"collection": map[string]any{"items": []any{
				map[string]any{
					"data": []any{map[string]any{
						"nasa_id":      "nasa-clip-1",
						"title":        "Moon Flyby",
						"photographer": "Bill Ingalls",
						"center":       "GSFC",
					}},
					"links": []any{map[string]any{"href": srv.URL + "/file/moon-thumb.jpg", "rel": "preview"}},
				},
				map[string]any{
					"data": []any{map[string]any{
						"nasa_id":           "nasa-clip-2",
						"title":             "Jupiter View",
						"photographer":      "",
						"secondary_creator": "NASA/JPL",
					}},
					"links": []any{},
				},
			}},
		})
	})
	// NASA /asset/{nasa_id}：文件清单（medium 优先被选中）
	mux.HandleFunc("/asset/nasa-clip-1", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"items": []string{
			srv.URL + "/file/nasa-clip-1~orig.mov",
			srv.URL + "/file/nasa-clip-1~medium.mp4",
			srv.URL + "/file/nasa-clip-1.srt",
		}})
	})
	mux.HandleFunc("/asset/nasa-clip-2", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"items": []string{
			srv.URL + "/file/nasa-clip-2~medium.mp4",
		}})
	})

	// IA advancedsearch：一条 CC BY 4.0 + 一条 CC BY-NC（后者应被过滤）
	mux.HandleFunc("/advancedsearch.php", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"response": map[string]any{
				"numFound": 2,
				"docs": []any{
					map[string]any{
						"identifier": "ia-film-1",
						"title":      "Public Film",
						"creator":    "Studio A",
						"licenseurl": "https://creativecommons.org/licenses/by/4.0/",
					},
					map[string]any{
						"identifier": "ia-film-nc",
						"title":      "NC Film",
						"licenseurl": "https://creativecommons.org/licenses/by-nc/4.0/",
					},
				},
			},
		})
	})
	// IA /metadata/{id}：多值 creator（取首值）+ h.264 mp4 优先
	mux.HandleFunc("/metadata/ia-film-1", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"metadata": map[string]any{"identifier": "ia-film-1", "title": "Public Film", "creator": []string{"Studio A", "Studio B"}},
			"files": []any{
				map[string]any{"name": "ia-film-1.ogv", "format": "Ogg Video", "size": 1},
				map[string]any{"name": "ia-film-1.mp4", "format": "h.264", "size": 2},
			},
		})
	})

	// Commons Action API：一条 CC BY-SA 4.0（HTML 元数据）+ 一条 GFDL 不明（拒收）
	mux.HandleFunc("/w/api.php", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"query": map[string]any{"pages": []any{
				map[string]any{
					"pageid": 42,
					"title":  "File:Ocean Wave.webm",
					"imageinfo": []any{map[string]any{
						"url":            srv.URL + "/file/commons-ocean.webm",
						"descriptionurl": "https://commons.wikimedia.org/wiki/File:Ocean_Wave.webm",
						"user":           "SomeBot",
						"mime":           "video/webm",
						"extmetadata": map[string]any{
							"LicenseShortName": map[string]any{"value": "<a href='l'>CC BY-SA 4.0</a>"},
							"Artist":           map[string]any{"value": "<a href='u'>Jane Doe</a>"},
							"LicenseUrl":       map[string]any{"value": "https://creativecommons.org/licenses/by-sa/4.0/"},
						},
					}},
				},
				map[string]any{
					"pageid": 43,
					"title":  "File:Mystery Clip.webm",
					"imageinfo": []any{map[string]any{
						"url":            srv.URL + "/file/commons-mystery.webm",
						"descriptionurl": "https://commons.wikimedia.org/wiki/File:Mystery_Clip.webm",
						"mime":           "video/webm",
						"extmetadata":    map[string]any{"LicenseShortName": map[string]any{"value": "GFDL"}},
					}},
				},
			}},
		})
	})

	// Poly Haven /assets 全量索引（2 个模型，关键词 chair 只命中 ArmChair_01）
	mux.HandleFunc("/assets", func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "models", r.URL.Query().Get("type"))
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ArmChair_01": map[string]any{
				"authors":       map[string]any{"John": "All"},
				"categories":    []string{"Furniture"},
				"tags":          []string{"chair"},
				"thumbnail_url": srv.URL + "/file/armchair-thumb.jpg",
			},
			"Bed_01": map[string]any{"authors": map[string]any{"Jane": "All"}},
		})
	})
	// Poly Haven /files/{id}：2k glTF 段 + 相对路径依赖
	mux.HandleFunc("/files/ArmChair_01", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"gltf": map[string]any{
				"2k": map[string]any{
					"gltf": map[string]any{"url": srv.URL + "/file/ArmChair_01.gltf", "size": 9},
					"include": map[string]any{
						"ArmChair_01.bin":   map[string]any{"url": srv.URL + "/file/ArmChair_01.bin", "size": 9},
						"textures/diff.jpg": map[string]any{"url": srv.URL + "/file/diff.jpg", "size": 9},
					},
				},
			},
		})
	})

	// 通用文件替身：内容 = "bytes-of-<name>"（/file/ 为通用直链、/download/ 为 IA 端点）
	mux.HandleFunc("/file/", func(w http.ResponseWriter, r *http.Request) {
		name := bytes.TrimPrefix([]byte(r.URL.Path), []byte("/file/"))
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(append([]byte("bytes-of-"), name...))
	})
	mux.HandleFunc("/download/", func(w http.ResponseWriter, r *http.Request) {
		parts := bytes.Split(bytes.TrimPrefix([]byte(r.URL.Path), []byte("/download/")), []byte("/"))
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(append([]byte("bytes-of-"), parts[len(parts)-1]...))
	})

	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL
}

// TestCollectNASATaskFlow 端到端：video 任务（source 缺省 nasa）→ 搜索/asset
// 两级取数 → mp4 下载入 MinIO → 落库（全库 PD，署名 photographer 回退
// secondary_creator）→ file 端点从 MinIO 返回本体。
func TestCollectNASATaskFlow(t *testing.T) {
	h, mgo, store := newSourcesTestEngine(t)
	ctx := context.Background()

	data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/collections", map[string]interface{}{
		"keyword":   "moon",
		"pages":     1,
		"mediaType": "video",
	})
	taskID, _ := data["taskID"].(string)
	require.NotEmpty(t, taskID)

	done := waitTaskDone(t, h, taskID)
	require.Equal(t, "video", done["mediaType"])
	require.Equal(t, "nasa", done["source"])
	require.Equal(t, float64(2), done["savedCount"], "page_size=2，两条均有 mp4 资产")

	sources := listSourcesByTask(t, mgo, taskID)
	require.Len(t, sources, 2)
	byID := map[string]mdb.SourceMaterial{}
	for _, s := range sources {
		byID[s.Id_] = s
	}
	first, ok := byID["nasa:nasa-clip-1"]
	require.True(t, ok, "nasa-clip-1 should be saved")
	require.Equal(t, mdb.MediaTypeVideo, first.MediaType)
	require.Equal(t, "pdm", first.License)
	require.Equal(t, "Bill Ingalls", first.Creator)
	require.Equal(t, "https://images.nasa.gov/details/nasa-clip-1", first.ForeignLandingURL)
	require.Equal(t, "sources/nasa/nasa-clip-1.mp4", first.StorageKey)
	require.Equal(t, "mp4", first.Filetype)
	stored, err := store.Get(ctx, first.StorageKey)
	require.NoError(t, err)
	require.Equal(t, []byte("bytes-of-nasa-clip-1~medium.mp4"), stored)

	// nasa-clip-2：photographer 缺省回退 secondary_creator
	second, ok := byID["nasa:nasa-clip-2"]
	require.True(t, ok)
	require.Equal(t, "NASA/JPL", second.Creator)

	// file 端点从 MinIO 返回视频本体（源站 Content-Type 为通用二进制，
	// 下载侧按内容探测为 text/plain——落库 file_type 如实保留）
	file := doGetFile(t, h, "/v1/collector/manager/material/sources/"+first.Id_+"/file")
	require.Equal(t, []byte("bytes-of-nasa-clip-1~medium.mp4"), file.body)
	require.Equal(t, "text/plain; charset=utf-8", file.contentType)
}

// TestCollectArchiveTaskFlow 端到端：source=archive 任务 → licenseurl deed
// 过滤（NC 拒收）→ /metadata 选 h.264 mp4 → 下载入 MinIO → 落库带许可/署名。
func TestCollectArchiveTaskFlow(t *testing.T) {
	h, mgo, store := newSourcesTestEngine(t)

	data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/collections", map[string]interface{}{
		"keyword":   "collection:nasa",
		"pages":     1,
		"mediaType": "video",
		"source":    "archive",
	})
	taskID, _ := data["taskID"].(string)
	done := waitTaskDone(t, h, taskID)
	require.Equal(t, float64(2), done["foundCount"], "命中条目计入 found，含被过滤的 NC")
	require.Equal(t, float64(1), done["savedCount"], "NC 条目不入库")

	sources := listSourcesByTask(t, mgo, taskID)
	require.Len(t, sources, 1)
	s := sources[0]
	require.Equal(t, "archive:ia-film-1", s.Id_)
	require.Equal(t, "by", s.License)
	require.Equal(t, "4.0", s.LicenseVersion)
	require.Equal(t, "https://creativecommons.org/licenses/by/4.0/", s.LicenseURL)
	require.Equal(t, "Studio A", s.Creator, "多值 creator 取首值")
	stored, err := store.Get(context.Background(), s.StorageKey)
	require.NoError(t, err)
	require.Equal(t, []byte("bytes-of-ia-film-1.mp4"), stored)
}

// TestCollectCommonsTaskFlow 端到端：source=commons 任务 → extmetadata 许可
// 解析（GFDL 许可不明拒收）→ WebM 下载入 MinIO → 落库（Artist 清洗为纯文本）。
func TestCollectCommonsTaskFlow(t *testing.T) {
	h, mgo, store := newSourcesTestEngine(t)

	data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/collections", map[string]interface{}{
		"keyword":   "ocean",
		"pages":     1,
		"mediaType": "video",
		"source":    "commons",
	})
	taskID, _ := data["taskID"].(string)
	done := waitTaskDone(t, h, taskID)
	require.Equal(t, float64(2), done["foundCount"])
	require.Equal(t, float64(1), done["savedCount"], "GFDL 许可不明不入库")

	sources := listSourcesByTask(t, mgo, taskID)
	require.Len(t, sources, 1)
	s := sources[0]
	require.Equal(t, "commons:42", s.Id_)
	require.Equal(t, "by-sa", s.License)
	require.Equal(t, "4.0", s.LicenseVersion)
	require.Equal(t, "https://creativecommons.org/licenses/by-sa/4.0/", s.LicenseURL)
	require.Equal(t, "Jane Doe", s.Creator, "作者取 Artist 清洗后的纯文本，非上传者 bot")
	require.Equal(t, "Ocean Wave.webm", s.Title)
	require.Equal(t, "sources/commons/42.webm", s.StorageKey)
	stored, err := store.Get(context.Background(), s.StorageKey)
	require.NoError(t, err)
	require.Equal(t, []byte("bytes-of-commons-ocean.webm"), stored)
}

// TestCollectPolyHavenTaskFlow 端到端：model 任务 → 全量索引关键词过滤 →
// files 取 glTF 段 → glTF+bin+贴图打包 zip 入 MinIO → 落库（全库 CC0）。
func TestCollectPolyHavenTaskFlow(t *testing.T) {
	h, mgo, store := newSourcesTestEngine(t)

	data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/collections", map[string]interface{}{
		"keyword":   "chair", // 命中 ArmChair_01（id 子串），Bed_01 被过滤
		"pages":     1,
		"mediaType": "model",
	})
	taskID, _ := data["taskID"].(string)
	done := waitTaskDone(t, h, taskID)
	require.Equal(t, float64(1), done["foundCount"])
	require.Equal(t, float64(1), done["savedCount"])

	sources := listSourcesByTask(t, mgo, taskID)
	require.Len(t, sources, 1)
	s := sources[0]
	require.Equal(t, "polyhaven:ArmChair_01", s.Id_)
	require.Equal(t, mdb.MediaTypeModel, s.MediaType)
	require.Equal(t, "cc0", s.License)
	require.Equal(t, "https://creativecommons.org/publicdomain/zero/1.0/", s.LicenseURL)
	require.Equal(t, "John", s.Creator)
	require.Equal(t, "https://polyhaven.com/a/ArmChair_01", s.SourceURL)
	require.Equal(t, "https://polyhaven.com/a/ArmChair_01", s.ForeignLandingURL)

	// 打包 zip 内容：glTF 主文件 + 相对路径依赖，成员名与 files 清单一致
	raw, err := store.Get(context.Background(), s.StorageKey)
	require.NoError(t, err)
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	require.NoError(t, err)
	entries := map[string]string{}
	for _, f := range zr.File {
		rc, err := f.Open()
		require.NoError(t, err)
		var buf bytes.Buffer
		_, err = buf.ReadFrom(rc)
		require.NoError(t, err)
		_ = rc.Close()
		entries[f.Name] = buf.String()
	}
	require.Equal(t, map[string]string{
		"ArmChair_01.gltf":  "bytes-of-ArmChair_01.gltf",
		"ArmChair_01.bin":   "bytes-of-ArmChair_01.bin",
		"textures/diff.jpg": "bytes-of-diff.jpg",
	}, entries)
}

// TestCollectVideoDedup 重复触发同一 NASA 采集任务不产生重复源素材，
// 也不重复下载（_id 预查在下载前跳过，唯一索引兜底并发竞争）。
func TestCollectVideoDedup(t *testing.T) {
	h, mgo, _ := newSourcesTestEngine(t)

	countVideoSources := func() int {
		t.Helper()
		coll, err := mgo.GetCollection("toresa_test", mdb.SourceMaterialCollection)
		require.NoError(t, err)
		n, err := coll.CountDocuments(context.Background(), bson.D{{Key: "media_type", Value: mdb.MediaTypeVideo}})
		require.NoError(t, err)
		return int(n)
	}
	create := func() string {
		data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/collections", map[string]interface{}{
			"keyword":   "moon",
			"pages":     1,
			"mediaType": "video",
		})
		taskID, _ := data["taskID"].(string)
		require.NotEmpty(t, taskID)
		return taskID
	}

	waitTaskDone(t, h, create())
	require.Equal(t, 2, countVideoSources())

	// 第二次触发：全部命中 _id，不新增
	second := waitTaskDone(t, h, create())
	require.Equal(t, float64(2), second["foundCount"])
	require.Equal(t, float64(0), second["savedCount"])
	require.Equal(t, 2, countVideoSources())
}

// TestCollectVideoModelValidation 创建期校验：video/model 缺存储配置 400、
// 非法 source 400（model 仅 polyhaven、video 仅 nasa/archive/commons）。
func TestCollectVideoModelValidation(t *testing.T) {
	mgo := startMongo(t)
	cfg := newTestConfig("http://unused-openverse.invalid") // 无 storage 配置
	svc := services.NewHandler(cfg, mgo)
	h := managergin.NewGinEngine(svc).CreateHandler()

	cases := []map[string]interface{}{
		{"keyword": "x", "pages": 1, "mediaType": "video"},
		{"keyword": "x", "pages": 1, "mediaType": "model"},
		{"keyword": "x", "pages": 1, "mediaType": "video", "source": "polyhaven"},
		{"keyword": "x", "pages": 1, "mediaType": "model", "source": "archive"},
	}
	for _, body := range cases {
		code := doJSONStatus(t, h, http.MethodPost, "/v1/collector/manager/material/collections", body)
		require.Equal(t, http.StatusBadRequest, code, "body: %v", body)
	}
}
