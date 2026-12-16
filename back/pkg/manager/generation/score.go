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
	"fmt"
	"strconv"
	"strings"

	openai "github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/shared"
)

// scorePrompt 美学评分指令：要求评分模型只输出数字，便于解析。
const scorePrompt = "请为这张图片的美学质量打分（1 到 10 分，可以是小数），" +
	"只输出一个数字，不要输出其他内容。"

// audioScorePrompt 音频质量评分指令（#84 音频初筛，云端 omni，与音频
// caption 同款模型形态）：综合清晰度/完整性/风格契合度，同样只输出数字。
const audioScorePrompt = "请为这段音频的质量打分（1 到 10 分，可以是小数），" +
	"综合清晰度、完整性与风格契合度评估，只输出一个数字，不要输出其他内容。"

// videoScorePrompt 视频质量评分指令（#74 视频初筛，云端 vl，与视频 caption
// 同款模型形态）：综合画面质量、主体连贯性与风格契合度，同样只输出数字。
const videoScorePrompt = "请为这段视频的质量打分（1 到 10 分，可以是小数），" +
	"综合画面清晰度、主体连贯性与风格契合度评估，只输出一个数字，不要输出其他内容。"

// ScoreRequest 评分请求（初筛在变体入库前调用）：图像型（ImageData/ImageURL）、
// 音频型（AudioData，#84）与视频型（VideoData，#74）三选一。
type ScoreRequest struct {
	// ImageData 待评分图片字节
	ImageData []byte
	// ImageURL 待评分图片 URL；与 ImageData 至少提供一个，同时提供时优先 URL
	ImageURL string
	// AudioData 待评分音频字节（音频初筛，云端 omni 的 input_audio 形态）
	AudioData []byte
	// AudioFormat 音频容器格式（wav/mp3…，随 input_audio 下发）
	AudioFormat string
	// VideoData 待评分视频字节（视频初筛 #74，云端 vl 的 video_url data URI
	// 形态，与视频 caption 同款；实际接受形态按模型卡核对，规则 8）
	VideoData []byte
	// VideoFormat 视频容器格式（mp4/webm…，随 data URI 的 MIME 下发）
	VideoFormat string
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

// Score 实现 Scorer：以 OpenAI 兼容 chat/completions 携带待评分媒体——
// 音频型走 input_audio 内容块（#84），图像型走 image_url（URL 优先，否则
// data URL 内嵌 base64），从回复中解析出分数。
func (c *Client) Score(ctx context.Context, req *ScoreRequest) (*ScoreResponse, error) {
	prompt, mediaPart, err := c.scoreContent(req)
	if err != nil {
		return nil, err
	}

	params := openai.ChatCompletionNewParams{
		Model: shared.ChatModel(c.profile.Model),
		Messages: []openai.ChatCompletionMessageParamUnion{{
			OfUser: &openai.ChatCompletionUserMessageParam{
				Content: openai.ChatCompletionUserMessageParamContentUnion{
					OfArrayOfContentParts: []openai.ChatCompletionContentPartUnionParam{
						openai.TextContentPart(prompt),
						mediaPart,
					},
				},
			},
		}},
	}

	rsp, err := c.client.Chat.Completions.New(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("score request failed with %w", providerError(err))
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

// scoreContent 按评分请求的媒体形态构造指令与媒体内容块：
// 音频型 text + input_audio，视频型（#74）text + video_url，图像型 text +
// image_url；三者互斥。
func (c *Client) scoreContent(req *ScoreRequest) (string, openai.ChatCompletionContentPartUnionParam, error) {
	hasVideo := len(req.VideoData) > 0
	hasAudio := len(req.AudioData) > 0
	hasImage := len(req.ImageData) > 0 || req.ImageURL != ""
	switch {
	case hasVideo && (hasAudio || hasImage), hasAudio && hasImage:
		return "", openai.ChatCompletionContentPartUnionParam{}, fmt.Errorf("score request accepts either AudioData, VideoData or image input, not both")
	case hasVideo:
		video, err := videoContentPart(req.VideoData, req.VideoFormat)
		if err != nil {
			return "", openai.ChatCompletionContentPartUnionParam{}, err
		}
		return videoScorePrompt, video, nil
	case hasAudio:
		audio, err := audioContentPart(req.AudioData, req.AudioFormat)
		if err != nil {
			return "", openai.ChatCompletionContentPartUnionParam{}, err
		}
		return audioScorePrompt, audio, nil
	default:
		imageRef, err := imageReference(req)
		if err != nil {
			return "", openai.ChatCompletionContentPartUnionParam{}, err
		}
		return scorePrompt, openai.ImageContentPart(openai.ChatCompletionContentPartImageImageURLParam{URL: imageRef}), nil
	}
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
