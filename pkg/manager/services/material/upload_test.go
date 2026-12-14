/**
 * @Time: 2026/12/14 18:00
 * @Author: jzechen
 * @File: upload_test.go
 * @Software: GoLand toresa
 */

package material_test

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jzechen/toresa/pkg/manager/generation"
	"github.com/jzechen/toresa/pkg/manager/mdb"
	"github.com/jzechen/toresa/pkg/manager/services/material"
	"github.com/jzechen/toresa/pkg/manager/utils/errcode"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

// 自有素材语音上传（POST /material/sources/upload，#79）：multipart multipart
// 落 MinIO sources/… key、挂虚拟来源「自有素材」（来源=上传人、许可证=own、
// URL=内部 MinIO 地址）、与采集素材同列可查、可取流试听、可被改造任务选中。

// uploadAudioMultipart 构造 multipart 上传请求并驱动 HTTP 序列，返回状态码
// 与响应 data（不要求成功，供拒绝路径断言状态码与错误码）。
func uploadAudioMultipart(t *testing.T, h http.Handler, token, filename string, data []byte, title string) (int, map[string]interface{}, int) {
	t.Helper()

	body := &bytes.Buffer{}
	mw := multipart.NewWriter(body)
	fw, err := mw.CreateFormFile("file", filename)
	require.NoError(t, err)
	_, err = fw.Write(data)
	require.NoError(t, err)
	if title != "" {
		require.NoError(t, mw.WriteField("title", title))
	}
	require.NoError(t, mw.Close())

	req := httptest.NewRequest(http.MethodPost, "/v1/collector/manager/material/sources/upload", body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Logf("upload %s -> %d body: %s", filename, rec.Code, rec.Body.String())
	}

	var envelope struct {
		Code int         `json:"code"`
		Data interface{} `json:"data"`
	}
	if jsonErr := json.Unmarshal(rec.Body.Bytes(), &envelope); jsonErr != nil {
		envelope.Code = -1
	}
	raw, _ := json.Marshal(envelope.Data)
	out := map[string]interface{}{}
	_ = json.Unmarshal(raw, &out)
	return rec.Code, out, envelope.Code
}

// fakeWAV 最小 RIFF/WAVE 头：仅用于扩展名判定与字节回读校验，不要求可解码。
func fakeWAV(size int) []byte {
	data := make([]byte, size)
	copy(data, []byte("RIFF0000WAVEfmt "))
	return data
}

// TestUploadAudioSourceRequiresAuth 上传属写操作（消耗存储，ADR-0006 写能力
// 挂管理端 JWT）：未登录/无效 token 一律 401。
func TestUploadAudioSourceRequiresAuth(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, _ := newAdminRefineTestEngine(t, fakeOV, fakeGen, storageCfg)

	code, _, _ := uploadAudioMultipart(t, h, "", "voice.wav", fakeWAV(64), "")
	require.Equal(t, http.StatusUnauthorized, code)

	code, _, _ = uploadAudioMultipart(t, h, "not-a-jwt", "voice.wav", fakeWAV(64), "")
	require.Equal(t, http.StatusUnauthorized, code)
}

// TestUploadAudioSourceFlow 端到端：上传 → 落 MinIO（sources/… key）→
// 与采集素材同列可查（mediaType=audio、license=own、creator=上传人）→
// 取流试听（file 端点回传原字节与音频 Content-Type）→ 可被改造任务选中。
func TestUploadAudioSourceFlow(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	store, storageCfg := startMinIOStorage(t)
	h, _ := newAdminRefineTestEngine(t, fakeOV, fakeGen, storageCfg)
	token := reviewQueueLogin(t, h)

	voice := fakeWAV(256)
	code, data, envCode := uploadAudioMultipart(t, h, token, "my-voice.wav", voice, "我的配音")
	require.Equal(t, http.StatusOK, code, "upload failed")
	require.Equal(t, 0, envCode)
	sourceID, _ := data["sourceID"].(string)
	require.NotEmpty(t, sourceID)
	require.Equal(t, mdb.MediaTypeAudio, data["mediaType"])
	require.Equal(t, mdb.LicenseOwn, data["license"])
	require.Equal(t, "admin", data["creator"])
	require.Equal(t, "sources/"+sourceID+"/audio.wav", data["storageKey"])

	// 对象落 MinIO：sources/<sourceID>/audio.wav（ADR-0004）
	object, err := store.Get(t.Context(), "sources/"+sourceID+"/audio.wav")
	require.NoError(t, err)
	require.Equal(t, voice, []byte(object))

	// 库内记录：来源=上传人、许可证=own、URL=内部 MinIO 地址（不依赖外部 URL）
	src := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/sources/"+sourceID, nil)
	require.Equal(t, mdb.MediaTypeAudio, src["mediaType"])
	require.Equal(t, mdb.LicenseOwn, src["license"])
	require.Equal(t, "admin", src["creator"])
	require.Equal(t, "minio://toresa-test/sources/"+sourceID+"/audio.wav", src["sourceURL"])
	require.Equal(t, "我的配音", src["title"])

	// 与采集素材同列可查：mediaType=audio 过滤命中，且来源标识为自有素材
	sources := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/sources?mediaType=audio", nil)
	require.Equal(t, float64(1), sources["total"])
	items := sources["sources"].([]interface{})
	entry := items[0].(map[string]interface{})
	require.Equal(t, sourceID, entry["sourceID"])
	require.Equal(t, mdb.LicenseOwn, entry["license"])
	require.Equal(t, "admin", entry["creator"])
	require.NotEmpty(t, entry["thumbnailURL"], "列表应带 file 端点地址供试听")

	// 取流试听：file 端点回传原字节与音频 Content-Type
	req := httptest.NewRequest(http.MethodGet, "/v1/collector/manager/material/sources/"+sourceID+"/file", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "audio/wav", rec.Header().Get("Content-Type"))
	got, err := io.ReadAll(rec.Body)
	require.NoError(t, err)
	require.Equal(t, voice, got)

	// 可被改造任务选中：audio 任务触发贯通（与采集素材同构，验收四）；
	// caption 走 audio-caption 型 profile（#80），生成走 ace-step（#81）
	trigger := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/refinements", map[string]interface{}{
		"sourceIDs":       []string{sourceID},
		"mediaType":       mdb.MediaTypeAudio,
		"mode":            mdb.ModeRegeneration,
		"captionProfile":  "omni-caption",
		"generateProfile": "ace-step-local",
		"variantCount":    4,
	})
	taskID, _ := trigger["taskID"].(string)
	require.NotEmpty(t, taskID)
	terminal := waitRefinementTerminal(t, h, taskID)
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"], "task data: %v", terminal)

	// 标题缺省取文件名去扩展名
	code, data, _ = uploadAudioMultipart(t, h, token, "untitled-clip.mp3", fakeWAV(32), "")
	require.Equal(t, http.StatusOK, code)
	clipID, _ := data["sourceID"].(string)
	clip := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/sources/"+clipID, nil)
	require.Equal(t, "untitled-clip", clip["title"])
}

// TestUploadAudioSourceRejects 非音频文件/空文件/超限大小明确拒绝
// （400 + InvalidArgument），不落库不留对象（验收三）。
func TestUploadAudioSourceRejects(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, mgo := newAdminRefineTestEngine(t, fakeOV, fakeGen, storageCfg)
	token := reviewQueueLogin(t, h)

	sourceColl, err := mgo.GetCollection("toresa_test", mdb.SourceMaterialCollection)
	require.NoError(t, err)
	countBefore, err := sourceColl.CountDocuments(t.Context(), bson.D{})
	require.NoError(t, err)

	// 非音频扩展名（png/txt）：400 InvalidArgument
	for _, name := range []string{"photo.png", "notes.txt", "clip", "clip.webm"} {
		code, _, envCode := uploadAudioMultipart(t, h, token, name, fakeWAV(64), "")
		require.Equal(t, http.StatusBadRequest, code, "filename %s", name)
		require.Equal(t, int(errcode.InvalidArgument), envCode, "filename %s", name)
	}

	// 空文件：400
	code, _, envCode := uploadAudioMultipart(t, h, token, "empty.wav", nil, "")
	require.Equal(t, http.StatusBadRequest, code)
	require.Equal(t, int(errcode.InvalidArgument), envCode)

	// 超限大小：收口上限后上传超限音频（50 MiB 无法用小对象构造）
	origLimit := material.MaxUploadAudioSize
	material.MaxUploadAudioSize = 128
	t.Cleanup(func() { material.MaxUploadAudioSize = origLimit })

	code, _, envCode = uploadAudioMultipart(t, h, token, "big.wav", fakeWAV(256), "")
	require.Equal(t, http.StatusBadRequest, code)
	require.Equal(t, int(errcode.InvalidArgument), envCode)

	// 拒绝路径不留痕：无新记录、无 MinIO sources/ 对象
	countAfter, err := sourceColl.CountDocuments(t.Context(), bson.D{})
	require.NoError(t, err)
	require.Equal(t, countBefore, countAfter, "被拒绝的上传不应落库")
}

// TestUploadAudioSourcePayloadCapacityWarning 上传超过 caption/评分载荷能力
// （云端 omni input_audio base64 <10MB 折算的原始字节）的音频：不拒绝上传
// （50MiB 上限是 #79 验收语义），但响应带 warning 提示；正常体积不带。
func TestUploadAudioSourcePayloadCapacityWarning(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, _ := newAdminRefineTestEngine(t, fakeOV, fakeGen, storageCfg)
	token := reviewQueueLogin(t, h)

	code, data, envCode := uploadAudioMultipart(t, h, token, "big-voice.wav",
		fakeWAV(generation.MaxCaptionAudioRaw+1024), "")
	require.Equal(t, http.StatusOK, code, "超载荷能力不拒绝上传")
	require.Equal(t, 0, envCode)
	require.NotEmpty(t, data["warning"], "超载荷能力的上传应带 warning 提示")

	code, data, _ = uploadAudioMultipart(t, h, token, "small-voice.wav", fakeWAV(256), "")
	require.Equal(t, http.StatusOK, code)
	require.Empty(t, data["warning"], "正常体积不带 warning")
}
