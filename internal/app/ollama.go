// Ollama 模型清單偵測。
package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// listOllamaModels 偵測 Ollama 端點的可用模型。
func listOllamaModels(ctx context.Context, baseURL string) ([]string, error) {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		base = "http://localhost:11434"
	}
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Get(base + "/api/tags")
	if err != nil {
		return nil, fmt.Errorf("Ollama 連線失敗: %v（請確認 Ollama 已啟動）", err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Ollama 回傳 %d", resp.StatusCode)
	}
	var result struct {
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, fmt.Errorf("解析 Ollama 模型清單失敗: %w", err)
	}
	ids := make([]string, 0, len(result.Models))
	for _, m := range result.Models {
		ids = append(ids, m.Name)
	}
	return ids, nil
}
