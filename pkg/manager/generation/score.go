/**
 * @Time: 2026/12/11 20:30
 * @Author: jzechen
 * @File: score.go
 * @Software: GoLand toresa
 */

package generation

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// scorePrompt 美学评分指令：要求评分模型只输出数字，便于解析。
const scorePrompt = "请为这张图片的美学质量打分（1 到 10 分，可以是小数），" +
	"只输出一个数字，不要输出其他内容。"

// ScoreRequest 美学评分请求：待评分变体图片（初筛在变体入库前调用）。
type ScoreRequest struct {
	// ImageData 待评分图片字节
	ImageData []byte
	// ImageURL 待评分图片 URL；与 ImageData 至少提供一个，同时提供时优先 URL
	ImageURL string
}

// ScoreResponse 美学评分结果。
type ScoreResponse struct {
	// Score 美学分（1~10），低于配置阈值即淘汰
	Score float64
}

// Scorer 美学评分接缝（缝隙 B 的 score 类扩展，ADR-0002）。
// OpenAI 兼容服务由 Client 实现；非标协议（本地 LAION aesthetic predictor 等）
// 由 ScoreAdapter 接入，两者都从同一套 Provider Profile 读参数。
type Scorer interface {
	Score(ctx context.Context, req *ScoreRequest) (*ScoreResponse, error)
}

// Score 实现 Scorer：以 OpenAI 兼容 chat/completions 携带图片（URL 优先，
// 否则 data URL 内嵌 base64），从回复中解析出分数。
func (c *Client) Score(ctx context.Context, req *ScoreRequest) (*ScoreResponse, error) {
	imageRef, err := imageReference(req)
	if err != nil {
		return nil, err
	}

	body := chatRequest{
		Model: c.profile.Model,
		Messages: []chatMessage{{
			Role: "user",
			Content: []map[string]interface{}{
				{"type": "text", "text": scorePrompt},
				{"type": "image_url", "image_url": map[string]string{"url": imageRef}},
			},
		}},
	}

	raw, err := c.post(ctx, "/chat/completions", body)
	if err != nil {
		return nil, fmt.Errorf("score request failed with %w", err)
	}

	var rsp chatResponse
	if err := json.Unmarshal(raw, &rsp); err != nil {
		return nil, fmt.Errorf("decode score response failed with %w", err)
	}
	if len(rsp.Choices) == 0 {
		return nil, fmt.Errorf("score response has no choices")
	}
	score, err := parseScore(rsp.Choices[0].Message.Content)
	if err != nil {
		return nil, fmt.Errorf("parse score from %q failed with %w", rsp.Choices[0].Message.Content, err)
	}
	return &ScoreResponse{Score: score}, nil
}

// imageReference 解析评分输入：URL 优先，否则图片字节编码为 data URL。
func imageReference(req *ScoreRequest) (string, error) {
	switch {
	case req.ImageURL != "":
		return req.ImageURL, nil
	case len(req.ImageData) > 0:
		return "data:image/png;base64," + base64.StdEncoding.EncodeToString(req.ImageData), nil
	default:
		return "", fmt.Errorf("score request requires ImageURL or ImageData")
	}
}

// parseScore 从评分模型回复中提取第一个数字（对"6.5""评分：6.5 分"等回复保持宽容）。
func parseScore(content string) (float64, error) {
	for _, field := range strings.FieldsFunc(content, func(r rune) bool {
		return !(r >= '0' && r <= '9' || r == '.' || r == '-')
	}) {
		if score, err := strconv.ParseFloat(field, 64); err == nil {
			return score, nil
		}
	}
	return 0, fmt.Errorf("no numeric score found")
}
