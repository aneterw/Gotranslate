// Package llm 提供 OpenAI 相容的 chat client，供 AI 翻譯與在地 Ollama 翻譯使用。
// 重寫自 YTGo 的 llm 套件（小批量文字場景，簡化）。
package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

const chatTimeout = 120 * time.Second

type Config struct {
	BaseURL     string
	APIKey      string
	Model       string
	Temperature float64 // 0 = 使用預設 0.3
}

func IsConfigured(c Config) bool {
	return strings.TrimSpace(c.BaseURL) != "" &&
		strings.TrimSpace(c.Model) != ""
}

var thinkRe = regexp.MustCompile(`(?is)`)

// StripThink 移除推理型模型的 think 區塊與 markdown fence。
func StripThink(s string) string {
	s = thinkRe.ReplaceAllString(s, "")
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "```markdown")
	s = strings.TrimPrefix(s, "```")
	s = strings.TrimSuffix(s, "```")
	return strings.TrimSpace(s)
}

// Chat 送一次 chat 請求，回傳 assistant 回應。
func Chat(ctx context.Context, cfg Config, system, user string) (string, error) {
	if !IsConfigured(cfg) {
		return "", fmt.Errorf("LLM 設定不完整（缺少 Base URL 或 Model）")
	}
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	temp := cfg.Temperature
	if temp == 0 {
		temp = 0.3
	}
	payload, _ := json.Marshal(map[string]any{
		"model": cfg.Model,
		"messages": []map[string]string{
			{"role": "system", "content": system},
			{"role": "user", "content": user},
		},
		"temperature": temp,
	})

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/chat/completions", bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	if cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
	}

	client := &http.Client{Timeout: chatTimeout}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("呼叫 LLM API 失敗: %v", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return "", fmt.Errorf("讀取 LLM 回應失敗: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("LLM API 回傳 %d: %s", resp.StatusCode, clip(string(data), 400))
	}
	var result struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return "", fmt.Errorf("解析 LLM 回應失敗: %w", err)
	}
	if len(result.Choices) == 0 {
		return "", fmt.Errorf("LLM 回應沒有 choices")
	}
	out := StripThink(result.Choices[0].Message.Content)
	if out == "" {
		return "", fmt.Errorf("LLM 回應為空")
	}
	return out, nil
}

// Translate 用 LLM 把文字翻譯成 target 語言。
// from 為 "" 或 "auto" 時讓模型自己判斷。
func Translate(ctx context.Context, cfg Config, from, to, text string) (string, error) {
	if text == "" {
		return "", fmt.Errorf("沒有可翻譯的文字")
	}
	var src string
	if from == "" || from == "auto" {
		src = "（自動偵測來源語言）"
	} else {
		src = from
	}
	system := "你是一位專業翻譯。只回傳翻譯結果，不要任何說明、前綴或 markdown 格式。"
	user := fmt.Sprintf("請將以下文字從「%s」翻译成「%s」：\n\n%s", src, to, text)
	out, err := Chat(ctx, cfg, system, user)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// ListModels 回傳 OpenAI 相容端點的模型清單。
func ListModels(ctx context.Context, baseURL, apiKey string) ([]string, error) {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		return nil, fmt.Errorf("請先填寫 Base URL")
	}
	// 使用者常填 https://api.openai.com/v1，避免拼成 /v1/v1/models
	if strings.HasSuffix(base, "/v1") {
		base = strings.TrimSuffix(base, "/v1")
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, base+"/v1/models", nil)
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	resp, err := (&http.Client{Timeout: 20 * time.Second}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("回傳 %d: %s", resp.StatusCode, clip(string(data), 200))
	}
	var result struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(result.Data))
	for _, m := range result.Data {
		ids = append(ids, m.ID)
	}
	return ids, nil
}

// OllamaTranslate 專為 Ollama 端點設計。Ollama 的 /api/chat 不是 OpenAI 相容，
// 這裡直接走 Ollama 原生端點。
func OllamaTranslate(ctx context.Context, baseURL, model, from, to, text string) (string, error) {
	if text == "" {
		return "", fmt.Errorf("沒有可翻譯的文字")
	}
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		base = "http://localhost:11434"
	}
	if model == "" {
		return "", fmt.Errorf("Ollama 模型未設定")
	}

	var src string
	if from == "" || from == "auto" {
		src = "（自動偵測）"
	} else {
		src = from
	}
	prompt := fmt.Sprintf("你是一位專業翻譯。請將以下文字從「%s」翻译成「%s」，只回傳翻譯結果，不要任何說明：\n\n%s", src, to, text)

	payload, _ := json.Marshal(map[string]any{
		"model": model,
		"messages": []map[string]string{
			{"role": "system", "content": "你是一位專業翻譯。只回傳翻譯結果，不要任何說明、前綴或 markdown 格式。"},
			{"role": "user", "content": prompt},
		},
		"stream": false,
	})

	client := &http.Client{Timeout: 300 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/chat", bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("Ollama 連線失敗: %v（請確認 Ollama 已啟動且模型已拉取）", err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("Ollama 回傳 %d: %s", resp.StatusCode, clip(string(data), 400))
	}
	var result struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return "", fmt.Errorf("解析 Ollama 回應失敗: %w", err)
	}
	out := strings.TrimSpace(result.Message.Content)
	if out == "" {
		return "", fmt.Errorf("Ollama 翻譯結果為空")
	}
	return out, nil
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
