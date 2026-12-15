/**
 * @Time: 2026/12/11 20:40
 * @Author: jzechen
 * @File: adapter.go
 * @Software: GoLand toresa
 */

package generation

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"k8s.io/klog/v2"
)

// ScoreAdapter 非标协议评分服务适配器（ADR-0002：不走 OpenAI 兼容协议的服务
// 各写一个 Adapter，从同一套 Provider Profile 读配置，对初筛调度层透明）。
//
// 接入约定：POST {baseURL}/score，请求头 Authorization: Bearer <apiKey>，
// 请求体 {"model": <model>, "image": <base64>}，响应体 {"score": <number>}。
// 本地部署的评分模型（LAION aesthetic predictor 一类）以此协议包一层即可接入。
type ScoreAdapter struct {
	profile ProviderProfile
	http    *http.Client
}

var _ Scorer = (*ScoreAdapter)(nil)

// NewScoreAdapter 按 profile 构造非标协议评分适配器。
func NewScoreAdapter(profile ProviderProfile) *ScoreAdapter {
	return &ScoreAdapter{
		profile: profile,
		http:    &http.Client{Timeout: DefaultTimeout},
	}
}

// adapterScoreRequest / adapterScoreResponse 非标评分协议的请求与响应。
type adapterScoreRequest struct {
	Model string `json:"model"`
	Image string `json:"image"` // base64 编码的图片字节
}

type adapterScoreResponse struct {
	Score float64 `json:"score"`
}

// Score 实现 Scorer。
func (a *ScoreAdapter) Score(ctx context.Context, req *ScoreRequest) (*ScoreResponse, error) {
	if req.ImageURL != "" {
		return nil, fmt.Errorf("score adapter requires ImageData (non-standard providers have no access to URLs)")
	}
	if len(req.ImageData) == 0 {
		return nil, fmt.Errorf("score request requires ImageData")
	}

	body := adapterScoreRequest{
		Model: a.profile.Model,
		Image: base64.StdEncoding.EncodeToString(req.ImageData),
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("marshal score request failed with %w", err)
	}

	url := a.profile.BaseURL + "/score"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if a.profile.APIKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+a.profile.APIKey)
	}

	klog.V(4).InfoS("score adapter request", "url", url, "model", a.profile.Model)
	rsp, err := a.http.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("score adapter request failed with %w", err)
	}
	defer rsp.Body.Close()

	data, err := io.ReadAll(rsp.Body)
	if err != nil {
		return nil, err
	}
	if rsp.StatusCode < 200 || rsp.StatusCode >= 300 {
		return nil, fmt.Errorf("score adapter returned %d: %s", rsp.StatusCode, truncate(string(data), 512))
	}

	var result adapterScoreResponse
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, fmt.Errorf("decode score adapter response failed with %w", err)
	}
	return &ScoreResponse{Score: result.Score}, nil
}
