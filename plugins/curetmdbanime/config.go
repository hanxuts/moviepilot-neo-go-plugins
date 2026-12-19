package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
)

// Config contains only plugin-owned settings; host credentials never enter it.
type Config struct {
	Enabled                bool   `json:"enabled"`
	ServiceMode            string `json:"service_mode"`
	ExternalURL            string `json:"external_url"`
	ManagementToken        string `json:"management_token"`
	ExternalTMDBAPIKey     string `json:"external_tmdb_api_key"`
	BangumiAPIURL          string `json:"bangumi_api_url"`
	TVDBAPIURL             string `json:"tvdb_api_url"`
	ReferencePriority      string `json:"reference_priority"`
	BangumiUseProxy        bool   `json:"bangumi_use_proxy"`
	EnableCorrection       bool   `json:"enable_correction"`
	AssumeSeasonByWindow   bool   `json:"assume_season_by_window"`
	ProductionCycleGapDays int    `json:"production_cycle_gap_days"`
	GraceEpisodes          int    `json:"grace_episodes"`
	Source                 string `json:"source"`
	Port                   int    `json:"port"`
	HistoryMaxRecords      int    `json:"history_max_records"`
}

func DefaultConfig() Config {
	return Config{ServiceMode: "local", ExternalURL: "http://127.0.0.1:8632", BangumiAPIURL: "https://api.bgm.tv", TVDBAPIURL: "https://api4.thetvdb.com/v4", ReferencePriority: "tvdb,bangumi", BangumiUseProxy: true, EnableCorrection: true, ProductionCycleGapDays: 70, GraceEpisodes: 2, Source: "https://raw.githubusercontent.com/wikrin/CureTMDb/main/tv.json", Port: 8632, HistoryMaxRecords: 10000}
}

func ConfigFromMap(values map[string]any) (Config, error) {
	cfg := DefaultConfig()
	raw, err := json.Marshal(values)
	if err != nil {
		return cfg, fmt.Errorf("配置编码失败: %w", err)
	}
	if err = json.Unmarshal(raw, &cfg); err != nil {
		return cfg, fmt.Errorf("配置字段类型错误: %w", err)
	}
	cfg.ServiceMode = strings.TrimSpace(cfg.ServiceMode)
	cfg.ExternalURL = strings.TrimRight(strings.TrimSpace(cfg.ExternalURL), "/")
	cfg.BangumiAPIURL = strings.TrimRight(strings.TrimSpace(cfg.BangumiAPIURL), "/")
	cfg.TVDBAPIURL = strings.TrimRight(strings.TrimSpace(cfg.TVDBAPIURL), "/")
	cfg.Source = strings.TrimSpace(cfg.Source)
	if cfg.ServiceMode != "local" && cfg.ServiceMode != "external" {
		return cfg, fmt.Errorf("service_mode 必须是 local 或 external")
	}
	if cfg.ServiceMode == "external" && cfg.ExternalURL == "" {
		return cfg, fmt.Errorf("外部模式需要服务地址")
	}
	for _, field := range []struct {
		name, value string
		required    bool
	}{{"external_url", cfg.ExternalURL, false}, {"bangumi_api_url", cfg.BangumiAPIURL, true}, {"tvdb_api_url", cfg.TVDBAPIURL, true}, {"source", cfg.Source, false}} {
		if field.value == "" {
			if field.required {
				return cfg, fmt.Errorf("%s 不能为空", field.name)
			}
			continue
		}
		if err := validateURL(field.value); err != nil {
			return cfg, fmt.Errorf("%s: %w", field.name, err)
		}
	}
	if strings.TrimSpace(cfg.ReferencePriority) == "" {
		cfg.ReferencePriority = "tvdb,bangumi"
	}
	seen := map[string]bool{}
	var sources []string
	for _, s := range strings.Split(cfg.ReferencePriority, ",") {
		s = strings.ToLower(strings.TrimSpace(s))
		if s == "" {
			continue
		}
		if s != "tvdb" && s != "bangumi" {
			return cfg, fmt.Errorf("参照源仅支持 tvdb、bangumi；CureTMDb 固定优先")
		}
		if !seen[s] {
			sources = append(sources, s)
			seen[s] = true
		}
	}
	if len(sources) == 0 {
		return cfg, fmt.Errorf("至少选择一个参照源")
	}
	cfg.ReferencePriority = strings.Join(sources, ",")
	if cfg.ProductionCycleGapDays < 20 || cfg.ProductionCycleGapDays > 365 {
		return cfg, fmt.Errorf("生产周期间隔必须在 20..365 天")
	}
	if cfg.GraceEpisodes < 0 || cfg.GraceEpisodes > 5 {
		return cfg, fmt.Errorf("宽限集数必须在 0..5")
	}
	if cfg.Port < 1024 || cfg.Port > 65535 {
		return cfg, fmt.Errorf("端口必须在 1024..65535")
	}
	if cfg.HistoryMaxRecords < 100 || cfg.HistoryMaxRecords > 100000 {
		return cfg, fmt.Errorf("历史保留资源数必须在 100..100000")
	}
	if strings.ContainsAny(cfg.ManagementToken, "\r\n") || strings.ContainsAny(cfg.ExternalTMDBAPIKey, "\r\n") {
		return cfg, fmt.Errorf("凭据不能包含换行")
	}
	return cfg, nil
}

func validateURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("需要不含凭据、查询参数或片段的 HTTP(S) 地址")
	}
	return nil
}

func (c Config) values() map[string]any {
	raw, _ := json.Marshal(c)
	var v map[string]any
	_ = json.Unmarshal(raw, &v)
	return v
}
func (c Config) public() map[string]any {
	v := c.values()
	v["management_token"] = ""
	v["external_tmdb_api_key"] = ""
	v["management_token_set"] = c.ManagementToken != ""
	v["external_tmdb_api_key_set"] = c.ExternalTMDBAPIKey != ""
	return v
}
