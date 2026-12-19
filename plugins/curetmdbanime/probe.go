package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
)

// Direct probes follow the plugin's endpoint/proxy selection, not the host's proxy.
func probeBangumiDirect(ctx context.Context, baseURL, title string) (map[string]any, error) {
	body, _ := json.Marshal(map[string]any{"keyword": title, "filter": map[string]any{"type": []int{2}}})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/v0/search/subjects?limit=1", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("Bangumi 探测请求无效")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "MoviePilot-Neo-Go-Plugins/CureTMDbAnime")
	transport := &http.Transport{}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Bangumi 探测失败: %s", redact(err.Error()))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Bangumi 返回 HTTP %d", resp.StatusCode)
	}
	const limit = 4 << 20
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(raw) > limit {
		return nil, fmt.Errorf("Bangumi 探测响应无法读取或过大")
	}
	var value map[string]any
	if err = json.Unmarshal(raw, &value); err != nil || value == nil {
		return nil, fmt.Errorf("Bangumi 探测响应不是 JSON 对象")
	}
	return value, nil
}
