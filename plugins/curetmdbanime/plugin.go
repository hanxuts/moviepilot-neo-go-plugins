package main

import (
	"bufio"
	"container/list"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/4Nest/moviepilot-neo-go-plugins/plugins/curetmdbanime/internal/correction"
	"github.com/4Nest/moviepilot-neo-go-plugins/plugins/curetmdbanime/internal/series"
	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
)

const pluginID = "CureTMDbAnime"
const pluginVersion = "1.0.6"

const historyRetentionDays = 21
const historyRetention = historyRetentionDays * 24 * time.Hour
const upstreamSlotSeconds = 1800
const upstreamSlotCount = 48

type pluginHost interface {
	ConfigSave(context.Context, map[string]any) error
	TMDBRaw(context.Context, string, int, int, int) (map[string]any, error)
	TVDBReference(context.Context, int) (map[string]any, error)
	BangumiReference(context.Context, string) (map[string]any, error)
}
type metadataProvider struct {
	host    pluginHost
	tvdbURL string
}

func (p metadataProvider) TV(ctx context.Context, id int) (map[string]any, error) {
	if p.host == nil {
		return nil, fmt.Errorf("宿主元数据桥未连接")
	}
	return p.host.TMDBRaw(ctx, "tv", id, 0, 0)
}
func (p metadataProvider) Season(ctx context.Context, id, season int) (map[string]any, error) {
	if p.host == nil {
		return nil, fmt.Errorf("宿主元数据桥未连接")
	}
	return p.host.TMDBRaw(ctx, "season", id, season, 0)
}
func (p metadataProvider) Movie(ctx context.Context, id int) (map[string]any, error) {
	if p.host == nil {
		return nil, fmt.Errorf("宿主元数据桥未连接")
	}
	return p.host.TMDBRaw(ctx, "movie", id, 0, 0)
}
func (p metadataProvider) TVDB(ctx context.Context, id int) (map[string]any, error) {
	if p.host == nil {
		return nil, fmt.Errorf("宿主元数据桥未连接")
	}
	result, err := p.host.TVDBReference(ctx, id)
	if err != nil {
		return nil, err
	}
	if p.tvdbURL != "" && p.tvdbURL != "https://api4.thetvdb.com/v4" && strings.TrimRight(text(result["source_url"]), "/") != p.tvdbURL {
		return nil, fmt.Errorf("自定义 TVDB 地址必须与宿主已配置的 TVDB 地址一致")
	}
	return result, nil
}
func (p metadataProvider) BGM(ctx context.Context, title string) (map[string]any, error) {
	if p.host == nil {
		return nil, fmt.Errorf("宿主元数据桥未连接")
	}
	return p.host.BangumiReference(ctx, title)
}

type serviceBackend interface {
	Show(context.Context, int) (*correction.Show, error)
	Metadata(context.Context, string, int, int, int, map[string]any) (map[string]any, bool, error)
	Refresh(context.Context) error
	Clear(int)
	Snapshot() map[string]any
	Close() error
}

type HistoryRecord struct {
	ID            string                   `json:"id"`
	Time          string                   `json:"time"`
	TMDBID        int                      `json:"tmdb_id"`
	Title         string                   `json:"title"`
	ResourceTitle string                   `json:"resource_title"`
	Before        string                   `json:"before"`
	After         string                   `json:"after"`
	Updated       bool                     `json:"updated"`
	Status        string                   `json:"status"`
	Reason        string                   `json:"reason"`
	Strategy      string                   `json:"strategy"`
	Stage         string                   `json:"stage"`
	Count         int64                    `json:"count"`
	Counts        map[string]int64         `json:"counts"`
	Results       map[string]HistoryResult `json:"results"`
}
type HistoryResult struct {
	Time     string `json:"time"`
	Before   string `json:"before"`
	After    string `json:"after"`
	Updated  bool   `json:"updated"`
	Reason   string `json:"reason"`
	Strategy string `json:"strategy"`
	Stage    string `json:"stage"`
}
type Stats struct {
	TotalCalls   int64  `json:"total_calls"`
	UpdatedCalls int64  `json:"updated_calls"`
	LastHitAt    string `json:"last_hit_at,omitempty"`
}
type LogEntry struct {
	Time    string `json:"time"`
	Level   string `json:"level"`
	Message string `json:"message"`
}
type ProbeItem struct {
	Name       string `json:"name"`
	State      string `json:"state"`
	Reachable  bool   `json:"reachable"`
	Available  bool   `json:"available"`
	LatencyMS  int64  `json:"latency_ms"`
	StatusCode int    `json:"status_code,omitempty"`
	Message    string `json:"message,omitempty"`
	CheckedAt  string `json:"checked_at"`
}
type ProbeRecord struct {
	Slot      int64       `json:"slot"`
	Time      string      `json:"time"`
	CheckedAt string      `json:"checked_at"`
	Items     []ProbeItem `json:"items"`
}
type persistedState struct {
	Schema          int             `json:"schema"`
	History         []HistoryRecord `json:"history"`
	Stats           Stats           `json:"stats"`
	UpstreamHistory []ProbeRecord   `json:"upstream_history"`
	Fingerprint     string          `json:"fingerprint"`
}

type CureTMDbAnimePlugin struct {
	commandMu       sync.Mutex
	mu              sync.RWMutex
	cfg             Config
	host            pluginHost
	backend         serviceBackend
	compatible      bool
	running         bool
	error           string
	generation      uint64
	history         *list.List
	historyIndex    map[string]*list.Element
	stats           Stats
	logs            []LogEntry
	subscribers     map[chan LogEntry]struct{}
	upstreams       []ProbeItem
	upstreamHistory []ProbeRecord
	fingerprint     string
	dataDir         string
	persistWake     chan struct{}
	persistCancel   context.CancelFunc
	persistDone     chan struct{}
	persistMu       sync.Mutex
	persistError    error
	persistDirty    atomic.Bool
	now             func() time.Time
}

func NewPlugin() *CureTMDbAnimePlugin {
	return &CureTMDbAnimePlugin{cfg: DefaultConfig(), history: list.New(), historyIndex: make(map[string]*list.Element), subscribers: make(map[chan LogEntry]struct{}), now: time.Now}
}
func (p *CureTMDbAnimePlugin) Manifest() pluginsdk.Manifest {
	return pluginsdk.Manifest{APIVersion: 1, Runtime: "binary", ID: pluginID, StorageNamespace: pluginID, Name: "CTMDbA 番剧分季修正", Version: pluginVersion, MinCoreVersion: "1.0.3", Description: "将 TMDb 合并季番剧拆分为多季，同步修正搜索、订阅与整理的季集编号。", Author: "Attente (Go port)", AuthorURL: "https://github.com/wikrin", Icon: "icon.png", Label: "番剧,元数据,分季", Order: 99, AuthLevel: 1, Binary: "curetmdbanime", Permissions: []string{pluginsdk.PermConfigRead, pluginsdk.PermConfigWrite, pluginsdk.PermMetadataRead, pluginsdk.PermUIESM}, Hooks: []string{pluginsdk.HookTMDBMetadata, pluginsdk.HookMediaCorrection}, SidebarNav: []pluginsdk.SidebarNavItem{{NavKey: "main", Title: "番剧分季修正", Icon: "clapperboard", Section: "automation", Permission: "manage", Order: 35}}, CronJobs: []pluginsdk.CronJobSpec{{ID: "upstream-monitor", Name: "上游连通性监测", Expr: "*/30 * * * *", Description: "每半小时记录一次上游状态，保留最近 24 小时"}, {ID: "history-cleanup", Name: "修正历史清理", Expr: "0 */6 * * *", Description: "每 6 小时清理超过 21 天的修正历史"}}, UI: pluginsdk.UISpec{Mode: pluginsdk.RenderModeHybrid, ESMEntry: "ui/dist/index.mjs", IframeEntry: "ui/panel.html", MountProtocol: "legacy_react"}, HTTPProxy: pluginsdk.HTTPProxySpec{Enabled: true, MaxBodyMB: 1, MaxConcurrency: 8}}
}
func (p *CureTMDbAnimePlugin) UISchema(context.Context) (*pluginsdk.UISchema, error) {
	manifest := p.Manifest()
	return &pluginsdk.UISchema{SchemaVersion: pluginsdk.UISchemaVersion, PluginID: manifest.ID, Title: manifest.Name, Subtitle: manifest.Description, RenderMode: manifest.UI.Mode, ESMEntry: manifest.UI.ESMEntry}, nil
}
func newBackend(cfg Config, host pluginHost) serviceBackend {
	provider := metadataProvider{host: host, tvdbURL: cfg.TVDBAPIURL}
	if cfg.ServiceMode == "external" {
		return newExternal(cfg, provider)
	}
	return series.New(provider, series.Config{Source: cfg.Source, BangumiAPIURL: cfg.BangumiAPIURL, TVDBAPIURL: cfg.TVDBAPIURL, ReferencePriority: cfg.ReferencePriority, BangumiUseProxy: cfg.BangumiUseProxy, NeedEpisodeDates: cfg.AssumeSeasonByWindow})
}
func supportsHooks(hooks []string) bool {
	metadata, media := false, false
	for _, hook := range hooks {
		metadata = metadata || hook == pluginsdk.HookTMDBMetadata
		media = media || hook == pluginsdk.HookMediaCorrection
	}
	return metadata && media
}
func configFingerprint(cfg Config) string {
	raw, _ := json.Marshal([]any{cfg.ServiceMode, cfg.ExternalURL, cfg.ManagementToken, cfg.ExternalTMDBAPIKey, cfg.Source, cfg.BangumiAPIURL, cfg.TVDBAPIURL, cfg.BangumiUseProxy, cfg.ReferencePriority})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
func (p *CureTMDbAnimePlugin) Init(ctx context.Context, host *pluginsdk.HostClient, req pluginsdk.InitRequest) (*pluginsdk.InitResponse, error) {
	p.commandMu.Lock()
	defer p.commandMu.Unlock()
	if err := p.stopWorker(); err != nil {
		return nil, err
	}
	cfg, err := ConfigFromMap(req.Config)
	message := ""
	if err != nil {
		cfg = DefaultConfig()
		message = "配置无效，已暂缓自动纠正: " + err.Error()
	}
	compatible := supportsHooks(req.HostHooks)
	if !compatible {
		message = "宿主缺少 metadata.tmdb / media.correct 能力；请升级包含纠正协议的主程序"
	}
	var h pluginHost
	if host != nil {
		h = host
	}
	if compatible && h != nil && req.DataDir == "" {
		return nil, fmt.Errorf("宿主未分配插件私有数据目录")
	}
	p.mu.Lock()
	old := p.backend
	p.cfg = cfg
	p.host = h
	p.dataDir = req.DataDir
	p.backend = newBackend(cfg, h)
	p.compatible = compatible
	p.running = cfg.Enabled && compatible && err == nil
	p.error = message
	p.upstreams = nil
	p.upstreamHistory = nil
	p.generation++
	p.fingerprint = configFingerprint(cfg)
	p.mu.Unlock()
	if old != nil {
		if err := old.Close(); err != nil {
			return nil, err
		}
	}
	saved, found, e := loadState(req.DataDir)
	prunedHistory := false
	if e != nil {
		p.log("warn", "读取修正历史失败: "+e.Error())
	} else if found && saved.Schema == 1 {
		p.mu.Lock()
		p.history.Init()
		clear(p.historyIndex)
		for i := len(saved.History) - 1; i >= 0; i-- {
			record := saved.History[i]
			if record.ID == "" {
				continue
			}
			if _, exists := p.historyIndex[record.ID]; exists {
				continue
			}
			p.historyIndex[record.ID] = p.history.PushFront(record)
		}
		before := p.history.Len()
		p.pruneExpiredHistoryLocked(p.now().UTC())
		p.trimHistoryLocked()
		prunedHistory = p.history.Len() != before
		p.stats = saved.Stats
		if saved.Fingerprint == p.fingerprint {
			p.upstreamHistory = saved.UpstreamHistory
			p.pruneUpstreamsLocked(p.now())
		}
		p.mu.Unlock()
	}
	p.startWorker()
	if prunedHistory {
		p.markDirty()
	}
	return &pluginsdk.InitResponse{OK: true, Enabled: p.isActive(), Message: message, SidebarNav: p.Manifest().SidebarNav, CronJobs: p.Manifest().CronJobs}, nil
}
func (p *CureTMDbAnimePlugin) Stop(context.Context) error {
	p.commandMu.Lock()
	defer p.commandMu.Unlock()
	p.mu.Lock()
	p.running = false
	backend := p.backend
	p.mu.Unlock()
	err := p.stopWorker()
	if backend != nil {
		if e := backend.Close(); err == nil {
			err = e
		}
	}
	return err
}
func (p *CureTMDbAnimePlugin) isActive() bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.cfg.Enabled && p.compatible && p.running
}
func (p *CureTMDbAnimePlugin) RuntimeStatus(context.Context) (bool, []pluginsdk.SidebarNavItem, []pluginsdk.CronJobSpec) {
	manifest := p.Manifest()
	return p.isActive(), manifest.SidebarNav, manifest.CronJobs
}
func (p *CureTMDbAnimePlugin) snapshotBackend() (Config, serviceBackend, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.cfg, p.backend, p.cfg.Enabled && p.compatible && p.running
}
func (p *CureTMDbAnimePlugin) OnTMDBMetadata(ctx context.Context, req pluginsdk.TMDBMetadataHookRequest) (pluginsdk.TMDBMetadataHookResponse, error) {
	_, backend, active := p.snapshotBackend()
	if !active || backend == nil {
		return pluginsdk.TMDBMetadataHookResponse{}, nil
	}
	metadata, updated, err := backend.Metadata(ctx, req.Resource, req.TMDBID, req.Season, req.Episode, req.Metadata)
	if err != nil {
		p.log("warn", "TMDb 分季修正失败: "+err.Error())
		return pluginsdk.TMDBMetadataHookResponse{}, err
	}
	return pluginsdk.TMDBMetadataHookResponse{Updated: updated, Metadata: metadata}, nil
}
func rangeOf(season, seasonEnd, episode, episodeEnd int) correction.Range {
	if seasonEnd == 0 {
		seasonEnd = season
	}
	if episodeEnd == 0 {
		episodeEnd = episode
	}
	return correction.Range{Begin: correction.Point{Season: season, Episode: episode}, End: correction.Point{Season: seasonEnd, Episode: episodeEnd}}
}
func (p *CureTMDbAnimePlugin) OnMediaCorrection(ctx context.Context, req pluginsdk.MediaCorrectionRequest) (pluginsdk.MediaCorrectionResponse, error) {
	cfg, backend, active := p.snapshotBackend()
	if !active || !cfg.EnableCorrection || backend == nil || req.TMDBID <= 0 || req.MediaType == "movie" || req.MediaType == "电影" {
		return pluginsdk.MediaCorrectionResponse{}, nil
	}
	input := correction.Input{Range: rangeOf(req.Season, req.SeasonEnd, req.Episode, req.EpisodeEnd), Title: req.Title, Subtitle: req.Subtitle, PublishDate: req.PublishDate, ExplicitSeason: req.ExplicitSeason}
	if !input.Range.Valid() {
		return pluginsdk.MediaCorrectionResponse{}, nil
	}
	if req.OriginalEpisode > 0 {
		original := rangeOf(req.OriginalSeason, req.OriginalSeasonEnd, req.OriginalEpisode, req.OriginalEpisodeEnd)
		input.OriginalRange = &original
	}
	if req.DownloadHistory != nil {
		convert := func(r pluginsdk.CorrectionEpisodeRange) correction.Range {
			return correction.Range{Begin: correction.Point{Season: r.Begin.Season, Episode: r.Begin.Episode}, End: correction.Point{Season: r.End.Season, Episode: r.End.Episode}}
		}
		input.DownloadHistory = &correction.DownloadHistory{OriginalTorrentRange: convert(req.DownloadHistory.OriginalTorrentRange), TargetTorrentRange: convert(req.DownloadHistory.TargetTorrentRange), OriginalFileRange: convert(req.DownloadHistory.OriginalFileRange)}
	}
	show, err := backend.Show(ctx, req.TMDBID)
	if err != nil {
		p.log("warn", "季集映射加载失败: "+err.Error())
		if req.Anime {
			p.record(&correction.Show{TMDBID: req.TMDBID, Name: req.MediaTitle, Anime: true}, req, correction.Decision{Before: input.Range, After: input.Range, Reason: redact(err.Error()), Strategy: "service_error", Status: "failed"})
		}
		return pluginsdk.MediaCorrectionResponse{}, err
	}
	if !show.Anime {
		return pluginsdk.MediaCorrectionResponse{}, nil
	}
	decision := correction.Correct(show, input, correction.Options{GraceEpisodes: cfg.GraceEpisodes, AssumeSeasonByWindow: cfg.AssumeSeasonByWindow, ProductionCycleGapDays: cfg.ProductionCycleGapDays})
	p.record(show, req, decision)
	return pluginsdk.MediaCorrectionResponse{Updated: decision.Updated, Season: decision.After.Begin.Season, SeasonEnd: decision.After.End.Season, Episode: decision.After.Begin.Episode, EpisodeEnd: decision.After.End.Episode, Reason: decision.Reason}, nil
}
func (p *CureTMDbAnimePlugin) record(show *correction.Show, req pluginsdk.MediaCorrectionRequest, decision correction.Decision) {
	sum := sha256.Sum256([]byte(strconv.Itoa(req.TMDBID) + "\x00" + req.Title + "\x00" + req.Subtitle))
	id := hex.EncodeToString(sum[:16])
	nowTime := p.now().UTC()
	now := nowTime.Format(time.RFC3339Nano)
	p.mu.Lock()
	count := int64(1)
	counts := make(map[string]int64, 4)
	results := make(map[string]HistoryResult, 4)
	existing := p.historyIndex[id]
	if existing != nil {
		old := existing.Value.(HistoryRecord)
		count = old.Count + 1
		for status, n := range old.Counts {
			counts[status] = n
		}
		for status, result := range old.Results {
			results[status] = result
		}
	}
	counts[decision.Status]++
	results[decision.Status] = HistoryResult{Time: now, Before: decision.Before.String(), After: decision.After.String(), Updated: decision.Updated, Reason: decision.Reason, Strategy: decision.Strategy, Stage: req.Stage}
	record := HistoryRecord{ID: id, Time: now, TMDBID: req.TMDBID, Title: show.Name, ResourceTitle: req.Title, Before: decision.Before.String(), After: decision.After.String(), Updated: decision.Updated, Status: decision.Status, Reason: decision.Reason, Strategy: decision.Strategy, Stage: req.Stage, Count: count, Counts: counts, Results: results}
	if existing != nil {
		existing.Value = record
		p.history.MoveToFront(existing)
	} else {
		p.historyIndex[id] = p.history.PushFront(record)
	}
	p.stats.TotalCalls++
	if decision.Updated {
		p.stats.UpdatedCalls++
		p.stats.LastHitAt = now
	}
	p.pruneExpiredHistoryLocked(nowTime)
	p.trimHistoryLocked()
	p.mu.Unlock()
	p.markDirty()
}
func (p *CureTMDbAnimePlugin) trimHistoryLocked() {
	for p.history.Len() > p.cfg.HistoryMaxRecords {
		last := p.history.Back()
		delete(p.historyIndex, last.Value.(HistoryRecord).ID)
		p.history.Remove(last)
	}
}
func parseHistoryTime(value string) (time.Time, bool) {
	if value == "" {
		return time.Time{}, false
	}
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return time.Time{}, false
	}
	return parsed, true
}
func historyExpired(record HistoryRecord, now time.Time) bool {
	parsed, ok := parseHistoryTime(record.Time)
	return ok && parsed.Before(now.Add(-historyRetention))
}
func (p *CureTMDbAnimePlugin) pruneExpiredHistoryLocked(now time.Time) int {
	// Records are kept newest-first, so an unexpired tail means nothing expired.
	if back := p.history.Back(); back != nil {
		oldest := back.Value.(HistoryRecord)
		if parsed, ok := parseHistoryTime(oldest.Time); !ok || !parsed.Before(now.Add(-historyRetention)) {
			return 0
		}
	}
	removed := 0
	for e := p.history.Front(); e != nil; {
		next := e.Next()
		record := e.Value.(HistoryRecord)
		if historyExpired(record, now) {
			delete(p.historyIndex, record.ID)
			p.history.Remove(e)
			removed++
		}
		e = next
	}
	return removed
}
func normalizeHistoryResult(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "all" {
		return ""
	}
	return value
}
func validHistoryResult(value string) bool {
	switch value {
	case "", "changed", "unchanged", "skipped", "failed":
		return true
	}
	return false
}
func historyMatches(record HistoryRecord, needle, result string) bool {
	if needle != "" && !strings.Contains(strings.ToLower(record.Title+" "+record.ResourceTitle+" "+strconv.Itoa(record.TMDBID)), needle) {
		return false
	}
	return result == "" || record.Counts[result] > 0
}
func historyResultNewer(candidate, best HistoryResult, candidateStatus, bestStatus, preferred string) bool {
	candidateTime, candidateOK := parseHistoryTime(candidate.Time)
	bestTime, bestOK := parseHistoryTime(best.Time)
	if candidateOK && bestOK {
		if !candidateTime.Equal(bestTime) {
			return candidateTime.After(bestTime)
		}
	} else if candidate.Time != best.Time {
		return candidate.Time > best.Time
	}
	if candidateStatus == preferred {
		return true
	}
	if bestStatus == preferred {
		return false
	}
	return candidateStatus < bestStatus
}
func latestHistoryResult(record HistoryRecord) (string, HistoryResult) {
	bestStatus := ""
	var best HistoryResult
	first := true
	for status, result := range record.Results {
		if first || historyResultNewer(result, best, status, bestStatus, record.Status) {
			bestStatus, best, first = status, result, false
		}
	}
	return bestStatus, best
}
func refreshHistorySummary(record *HistoryRecord) {
	status, result := latestHistoryResult(*record)
	record.Status = status
	record.Time = result.Time
	record.Before = result.Before
	record.After = result.After
	record.Updated = result.Updated
	record.Reason = result.Reason
	record.Strategy = result.Strategy
	record.Stage = result.Stage
}
func (p *CureTMDbAnimePlugin) sortHistoryLocked() {
	if p.history.Len() < 2 {
		return
	}
	records := make([]HistoryRecord, 0, p.history.Len())
	for e := p.history.Front(); e != nil; e = e.Next() {
		records = append(records, e.Value.(HistoryRecord))
	}
	sort.SliceStable(records, func(i, j int) bool {
		left, leftOK := parseHistoryTime(records[i].Time)
		right, rightOK := parseHistoryTime(records[j].Time)
		if leftOK && rightOK {
			return left.After(right)
		}
		if leftOK != rightOK {
			return leftOK
		}
		return records[i].Time > records[j].Time
	})
	p.history.Init()
	p.historyIndex = make(map[string]*list.Element, len(records))
	for _, record := range records {
		p.historyIndex[record.ID] = p.history.PushBack(record)
	}
}
func (p *CureTMDbAnimePlugin) cleanupHistoryLocked(scope, query, result string, now time.Time) (deleted, deletedResults, deletedCalls int) {
	needle := strings.ToLower(strings.TrimSpace(query))
	partial := false
	for e := p.history.Front(); e != nil; {
		next := e.Next()
		record := e.Value.(HistoryRecord)
		matched := false
		switch scope {
		case "all":
			matched = true
		case "expired":
			matched = historyExpired(record, now)
		case "filtered":
			matched = historyMatches(record, needle, result)
		}
		if !matched {
			e = next
			continue
		}
		if scope == "filtered" && result != "" {
			count := record.Counts[result]
			if count <= 0 {
				e = next
				continue
			}
			deleted++
			deletedResults++
			deletedCalls += int(count)
			delete(record.Counts, result)
			delete(record.Results, result)
			record.Count -= count
			if record.Count <= 0 || len(record.Counts) == 0 {
				delete(p.historyIndex, record.ID)
				p.history.Remove(e)
			} else {
				refreshHistorySummary(&record)
				e.Value = record
				partial = true
			}
		} else {
			deleted++
			for _, count := range record.Counts {
				deletedResults++
				deletedCalls += int(count)
			}
			if len(record.Counts) == 0 {
				deletedCalls += int(record.Count)
				for range record.Results {
					deletedResults++
				}
			}
			delete(p.historyIndex, record.ID)
			p.history.Remove(e)
		}
		e = next
	}
	if partial {
		p.sortHistoryLocked()
	}
	return deleted, deletedResults, deletedCalls
}
func (p *CureTMDbAnimePlugin) startWorker() {
	ctx, cancel := context.WithCancel(context.Background())
	p.mu.Lock()
	p.persistWake = make(chan struct{}, 1)
	p.persistDone = make(chan struct{})
	p.persistCancel = cancel
	wake, done := p.persistWake, p.persistDone
	p.mu.Unlock()
	go func() {
		defer close(done)
		for {
			select {
			case <-ctx.Done():
				p.flush()
				return
			case <-wake:
				timer := time.NewTimer(200 * time.Millisecond)
				select {
				case <-ctx.Done():
					timer.Stop()
					p.flush()
					return
				case <-timer.C:
					p.flush()
				}
			}
		}
	}()
}
func (p *CureTMDbAnimePlugin) stopWorker() error {
	p.mu.Lock()
	cancel, done := p.persistCancel, p.persistDone
	p.persistCancel = nil
	p.mu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
	p.persistMu.Lock()
	defer p.persistMu.Unlock()
	return p.persistError
}
func (p *CureTMDbAnimePlugin) markDirty() {
	p.persistDirty.Store(true)
	p.mu.RLock()
	wake := p.persistWake
	p.mu.RUnlock()
	if wake != nil {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
}
func (p *CureTMDbAnimePlugin) flush() {
	p.persistMu.Lock()
	defer p.persistMu.Unlock()
	if !p.persistDirty.Swap(false) {
		return
	}
	p.mu.RLock()
	dataDir := p.dataDir
	state := persistedState{Schema: 1, Stats: p.stats, Fingerprint: p.fingerprint, History: make([]HistoryRecord, 0, p.history.Len()), UpstreamHistory: append([]ProbeRecord(nil), p.upstreamHistory...)}
	for e := p.history.Front(); e != nil; e = e.Next() {
		state.History = append(state.History, e.Value.(HistoryRecord))
	}
	p.mu.RUnlock()
	if dataDir == "" {
		return
	}
	p.persistError = storeState(dataDir, state)
	if p.persistError != nil {
		p.persistDirty.Store(true)
		p.log("warn", "保存修正历史失败: "+p.persistError.Error())
	}
}

var secretPattern = regexp.MustCompile(`(?i)(api_key|apikey|token|authorization|password|proxy)=([^\s&]+)`)
var bearerPattern = regexp.MustCompile(`(?i)(authorization\s*[:=]\s*bearer\s+)[^\s,;]+`)
var userInfoPattern = regexp.MustCompile(`(https?://)[^\s/@]+:[^\s/@]+@`)

func redact(message string) string {
	message = bearerPattern.ReplaceAllString(message, "${1}[REDACTED]")
	message = secretPattern.ReplaceAllString(message, "${1}=[REDACTED]")
	message = userInfoPattern.ReplaceAllString(message, "${1}[REDACTED]@")
	if len(message) > 4096 {
		message = message[:4096]
	}
	return message
}
func redactLine(line string) string {
	suffix := ""
	if strings.HasSuffix(line, "\r\n") {
		line = strings.TrimSuffix(line, "\r\n")
		suffix = "\r\n"
	} else if strings.HasSuffix(line, "\n") {
		line = strings.TrimSuffix(line, "\n")
		suffix = "\n"
	}
	return redact(line) + suffix
}
func (p *CureTMDbAnimePlugin) log(level, message string) {
	entry := LogEntry{Time: p.now().UTC().Format(time.RFC3339Nano), Level: level, Message: redact(message)}
	p.mu.Lock()
	p.logs = append(p.logs, entry)
	if p.compatible && (level == "warn" || level == "error") {
		p.error = entry.Message
	}
	if len(p.logs) > 200 {
		p.logs = p.logs[len(p.logs)-200:]
	}
	for ch := range p.subscribers {
		select {
		case ch <- entry:
		default:
		}
	}
	p.mu.Unlock()
	if level == "warn" || level == "error" {
		pluginsdk.LogWarn(entry.Message)
	} else {
		pluginsdk.LogInfo(entry.Message)
	}
}

func (p *CureTMDbAnimePlugin) overview() map[string]any {
	p.mu.RLock()
	cfg, backend := p.cfg, p.backend
	active := cfg.Enabled && p.compatible && p.running
	state := "stopped"
	if active {
		state = "ready"
	}
	if !p.compatible {
		state = "incompatible"
	}
	if p.error != "" && active {
		state = "degraded"
	}
	history := make([]HistoryRecord, 0, 30)
	now := p.now().UTC()
	for e := p.history.Front(); e != nil && len(history) < 30; e = e.Next() {
		record := e.Value.(HistoryRecord)
		if historyExpired(record, now) {
			continue
		}
		history = append(history, record)
	}
	result := map[string]any{"config": cfg.public(), "status": map[string]any{"state": state, "mode": cfg.ServiceMode, "error": p.error, "active": active, "core_compatible": p.compatible, "controllable": cfg.ServiceMode == "local", "address": cfg.ExternalURL}, "stats": p.stats, "history": history, "upstreams": append([]ProbeItem{}, p.upstreams...)}
	p.mu.RUnlock()
	if backend != nil {
		result["status"].(map[string]any)["cache"] = backend.Snapshot()
	}
	return result
}
func (p *CureTMDbAnimePlugin) HandleAction(ctx context.Context, req *pluginsdk.ActionRequest) *pluginsdk.ActionResponse {
	if req == nil {
		return pluginsdk.Fail("缺少动作请求")
	}
	action := strings.Trim(req.Action, "/")
	method := strings.ToUpper(req.Method)
	if method == "" {
		method = http.MethodGet
	}
	mutating := action == "save_config" || action == "reset_defaults" || action == "control" || action == "clear_history" || action == "cleanup_history" || action == "probe" || action == "simulate"
	adminOnly := mutating || action == "logs"
	if mutating && method != http.MethodPost {
		return pluginsdk.JSON(http.StatusMethodNotAllowed, pluginsdk.APIResponse{Message: "此操作需要 POST"})
	}
	if adminOnly && req.Role != "admin" && !req.IsSuperuser {
		return pluginsdk.JSON(http.StatusForbidden, pluginsdk.APIResponse{Message: "需要管理员权限"})
	}
	switch action {
	case "overview", "status":
		return pluginsdk.OK(p.overview())
	case "save_config":
		return p.saveConfig(ctx, req)
	case "reset_defaults":
		return p.applyConfig(ctx, DefaultConfig())
	case "control":
		return p.control(ctx, req)
	case "simulate":
		return p.simulate(ctx, req)
	case "mappings":
		id, _ := strconv.Atoi(req.Query["tmdb_id"])
		if id <= 0 {
			return pluginsdk.Fail("TMDB ID 必须大于零")
		}
		_, backend, _ := p.snapshotBackend()
		if backend == nil {
			return pluginsdk.Fail("服务尚未初始化")
		}
		show, err := backend.Show(ctx, id)
		if err != nil {
			return pluginsdk.Fail(redact(err.Error()))
		}
		mapping := make(map[string]map[string]correction.Point)
		for from, to := range show.Mapping {
			s, e := strconv.Itoa(from.Season), strconv.Itoa(from.Episode)
			if mapping[s] == nil {
				mapping[s] = make(map[string]correction.Point)
			}
			mapping[s][e] = to
		}
		return pluginsdk.OK(map[string]any{"show": show, "mapping": mapping})
	case "history":
		return pluginsdk.OK(p.historyPage(req.Query))
	case "clear_history":
		var body struct {
			IDs []string `json:"ids"`
		}
		if err := req.DecodeJSON(&body); err != nil {
			return pluginsdk.Fail("请求格式错误")
		}
		p.mu.Lock()
		if len(body.IDs) == 0 {
			p.history.Init()
			clear(p.historyIndex)
		} else {
			for _, id := range body.IDs {
				if e := p.historyIndex[id]; e != nil {
					p.history.Remove(e)
					delete(p.historyIndex, id)
				}
			}
		}
		p.mu.Unlock()
		p.markDirty()
		return pluginsdk.OK(p.historyPage(nil))
	case "cleanup_history":
		var body struct {
			Scope     string `json:"scope"`
			Query     string `json:"query"`
			Result    string `json:"result"`
			Status    string `json:"status"`
			Confirmed bool   `json:"confirmed"`
		}
		if err := req.DecodeJSON(&body); err != nil {
			return pluginsdk.Fail("请求格式错误")
		}
		if !body.Confirmed {
			return pluginsdk.Fail("请确认历史清理范围")
		}
		scope := strings.ToLower(strings.TrimSpace(body.Scope))
		if scope == "" {
			scope = "expired"
		}
		if scope != "expired" && scope != "filtered" && scope != "all" {
			return pluginsdk.Fail("未知历史清理范围")
		}
		result := body.Result
		if strings.TrimSpace(result) == "" {
			result = body.Status
		}
		result = normalizeHistoryResult(result)
		if !validHistoryResult(result) {
			return pluginsdk.Fail("未知历史结果分类")
		}
		p.mu.Lock()
		deleted, deletedResults, deletedCalls := p.cleanupHistoryLocked(scope, body.Query, result, p.now().UTC())
		p.mu.Unlock()
		if deleted > 0 {
			p.markDirty()
		}
		message := fmt.Sprintf("已清理 %d 个资源（%d 类结果，%d 次调用）", deleted, deletedResults, deletedCalls)
		if deleted == 0 {
			message = "没有可清理的修正历史"
		}
		return pluginsdk.OK(map[string]any{"scope": scope, "deleted": deleted, "deleted_results": deletedResults, "deleted_calls": deletedCalls}, message)
	case "probe":
		items, err := p.probe(ctx)
		if err != nil {
			return pluginsdk.Fail(redact(err.Error()))
		}
		return pluginsdk.OK(map[string]any{"state": "completed", "upstreams": items, "items": items})
	case "upstreams":
		p.mu.RLock()
		items := append([]ProbeItem{}, p.upstreams...)
		p.mu.RUnlock()
		return pluginsdk.OK(map[string]any{"upstreams": items, "items": items})
	case "upstreams/history":
		p.mu.RLock()
		items := append([]ProbeRecord{}, p.upstreamHistory...)
		p.mu.RUnlock()
		now := p.now().UTC()
		end := (now.Unix()/upstreamSlotSeconds + 1) * upstreamSlotSeconds
		start := end - upstreamSlotCount*upstreamSlotSeconds
		return pluginsdk.OK(map[string]any{"items": items, "window_start": start, "window_end": end, "interval_seconds": upstreamSlotSeconds, "window_hours": upstreamSlotCount * upstreamSlotSeconds / 3600})
	case "logs":
		cfg, backend, _ := p.snapshotBackend()
		if cfg.ServiceMode == "external" {
			if external, ok := backend.(*externalService); ok {
				query := make(url.Values)
				for _, key := range []string{"limit", "level", "before", "after", "cursor"} {
					if value := req.Query[key]; value != "" {
						query.Set(key, value)
					}
				}
				keyword := req.Query["keyword"]
				if keyword == "" {
					keyword = req.Query["query"]
				}
				if keyword != "" {
					query.Set("keyword", keyword)
				}
				data, err := external.request(ctx, "/management/logs", query)
				if err != nil {
					return pluginsdk.Fail(redact(err.Error()))
				}
				// The native service returns id/timestamp log entries; expose the
				// plugin panel's common time/level/message shape.
				rawItems, _ := data["items"].([]any)
				items := make([]map[string]any, 0, len(rawItems))
				for _, raw := range rawItems {
					item, ok := raw.(map[string]any)
					if !ok {
						continue
					}
					entry := make(map[string]any, len(item)+1)
					for key, value := range item {
						entry[key] = value
					}
					if text(entry["time"]) == "" {
						if stamp := text(entry["timestamp"]); stamp != "" {
							entry["time"] = stamp
						}
					}
					entry["message"] = redact(text(entry["message"]))
					items = append(items, entry)
				}
				return pluginsdk.OK(map[string]any{"items": items, "total": len(items)})
			}
		}
		p.mu.RLock()
		items := append([]LogEntry{}, p.logs...)
		p.mu.RUnlock()
		return pluginsdk.OK(map[string]any{"items": items, "total": len(items)})
	default:
		return pluginsdk.JSON(http.StatusNotFound, pluginsdk.APIResponse{Message: "未知动作"})
	}
}
func (p *CureTMDbAnimePlugin) saveConfig(ctx context.Context, req *pluginsdk.ActionRequest) *pluginsdk.ActionResponse {
	var body struct {
		Config                  map[string]any `json:"config"`
		ClearManagementToken    bool           `json:"clear_management_token"`
		ClearExternalTMDBAPIKey bool           `json:"clear_external_tmdb_api_key"`
	}
	if err := req.DecodeJSON(&body); err != nil || body.Config == nil {
		return pluginsdk.Fail("需要 config 配置对象")
	}
	p.mu.RLock()
	old := p.cfg
	p.mu.RUnlock()
	if text(body.Config["management_token"]) == "" {
		body.Config["management_token"] = old.ManagementToken
	}
	if text(body.Config["external_tmdb_api_key"]) == "" {
		body.Config["external_tmdb_api_key"] = old.ExternalTMDBAPIKey
	}
	if body.ClearManagementToken || body.Config["clear_management_token"] == true {
		body.Config["management_token"] = ""
	}
	if body.ClearExternalTMDBAPIKey || body.Config["clear_external_tmdb_api_key"] == true {
		body.Config["external_tmdb_api_key"] = ""
	}
	cfg, err := ConfigFromMap(body.Config)
	if err != nil {
		return pluginsdk.Fail(err.Error())
	}
	return p.applyConfig(ctx, cfg)
}
func (p *CureTMDbAnimePlugin) applyConfig(ctx context.Context, cfg Config) *pluginsdk.ActionResponse {
	p.commandMu.Lock()
	defer p.commandMu.Unlock()
	p.mu.RLock()
	host := p.host
	p.mu.RUnlock()
	if host == nil {
		return pluginsdk.Fail("宿主配置桥未连接")
	}
	backend := newBackend(cfg, host)
	if err := host.ConfigSave(ctx, cfg.values()); err != nil {
		_ = backend.Close()
		return pluginsdk.Fail("保存配置失败: " + redact(err.Error()))
	}
	p.mu.Lock()
	old := p.backend
	p.cfg = cfg
	p.backend = backend
	p.running = cfg.Enabled && p.compatible
	p.generation++
	fingerprint := configFingerprint(cfg)
	if fingerprint != p.fingerprint {
		p.upstreams = nil
		p.upstreamHistory = nil
	}
	p.fingerprint = fingerprint
	if p.compatible {
		p.error = ""
	}
	p.trimHistoryLocked()
	p.mu.Unlock()
	if old != nil {
		if err := old.Close(); err != nil {
			p.log("warn", "关闭旧服务失败: "+err.Error())
		}
	}
	p.markDirty()
	return pluginsdk.OK(p.overview(), "配置已保存")
}
func (p *CureTMDbAnimePlugin) control(ctx context.Context, req *pluginsdk.ActionRequest) *pluginsdk.ActionResponse {
	var body struct {
		Action string `json:"action"`
		TMDBID int    `json:"tmdb_id"`
	}
	if err := req.DecodeJSON(&body); err != nil {
		return pluginsdk.Fail("请求格式错误")
	}
	p.commandMu.Lock()
	defer p.commandMu.Unlock()
	cfg, backend, _ := p.snapshotBackend()
	if backend == nil {
		return pluginsdk.Fail("服务尚未初始化")
	}
	switch body.Action {
	case "start", "restart":
		if cfg.ServiceMode == "external" {
			return pluginsdk.Fail("外部服务进程不可由插件启动或重启；使用探测连接")
		}
		p.mu.Lock()
		if !p.compatible {
			p.mu.Unlock()
			return pluginsdk.Fail("宿主缺少纠正协议")
		}
		if !p.cfg.Enabled {
			p.mu.Unlock()
			return pluginsdk.Fail("请先启用并保存插件配置")
		}
		if body.Action == "restart" {
			p.backend = newBackend(cfg, p.host)
		}
		p.running = true
		p.error = ""
		p.mu.Unlock()
		if body.Action == "restart" {
			if err := backend.Close(); err != nil {
				return pluginsdk.Fail(redact(err.Error()))
			}
		}
	case "stop":
		p.mu.Lock()
		p.running = false
		p.mu.Unlock()
	case "refresh":
		if err := backend.Refresh(ctx); err != nil {
			return pluginsdk.Fail(redact(err.Error()))
		}
	case "clear_cache":
		if body.TMDBID < 0 {
			return pluginsdk.Fail("TMDB ID 不能为负")
		}
		backend.Clear(body.TMDBID)
	default:
		return pluginsdk.Fail("未知服务操作")
	}
	p.log("info", "服务操作完成: "+body.Action)
	return pluginsdk.OK(p.overview())
}
func (p *CureTMDbAnimePlugin) simulate(ctx context.Context, req *pluginsdk.ActionRequest) *pluginsdk.ActionResponse {
	var body struct {
		TMDBID         int    `json:"tmdb_id"`
		Title          string `json:"title"`
		Subtitle       string `json:"subtitle"`
		PublishDate    string `json:"publish_date"`
		Season         int    `json:"season"`
		SeasonEnd      int    `json:"season_end"`
		Episode        int    `json:"episode"`
		EpisodeEnd     int    `json:"episode_end"`
		ExplicitSeason bool   `json:"explicit_season"`
	}
	if err := req.DecodeJSON(&body); err != nil || body.TMDBID <= 0 {
		return pluginsdk.Fail("需要有效的 TMDB ID 和季集参数")
	}
	cfg, backend, _ := p.snapshotBackend()
	if backend == nil {
		return pluginsdk.Fail("服务尚未初始化")
	}
	input := correction.Input{Range: rangeOf(body.Season, body.SeasonEnd, body.Episode, body.EpisodeEnd), Title: body.Title, Subtitle: body.Subtitle, PublishDate: body.PublishDate, ExplicitSeason: body.ExplicitSeason}
	if !input.Range.Valid() {
		return pluginsdk.Fail("季集范围无效")
	}
	show, err := backend.Show(ctx, body.TMDBID)
	if err != nil {
		return pluginsdk.Fail(redact(err.Error()))
	}
	decision := correction.Correct(show, input, correction.Options{GraceEpisodes: cfg.GraceEpisodes, AssumeSeasonByWindow: cfg.AssumeSeasonByWindow, ProductionCycleGapDays: cfg.ProductionCycleGapDays})
	return pluginsdk.OK(decision)
}
func (p *CureTMDbAnimePlugin) historyPage(query map[string]string) map[string]any {
	page, _ := strconv.Atoi(query["page"])
	if page < 1 {
		page = 1
	}
	size, _ := strconv.Atoi(query["page_size"])
	if size < 1 {
		size = 30
	}
	if size > 100 {
		size = 100
	}
	if page > 100000 {
		page = 100000
	}
	needle := strings.ToLower(strings.TrimSpace(query["query"]))
	status := normalizeHistoryResult(query["status"])
	offset := (page - 1) * size
	items := make([]HistoryRecord, 0, size)
	total := 0
	now := p.now().UTC()
	p.mu.RLock()
	defer p.mu.RUnlock()
	for e := p.history.Front(); e != nil; e = e.Next() {
		record := e.Value.(HistoryRecord)
		if historyExpired(record, now) || !historyMatches(record, needle, status) {
			continue
		}
		if status != "" {
			result := record.Results[status]
			record.Time = result.Time
			record.Before = result.Before
			record.After = result.After
			record.Updated = result.Updated
			record.Reason = result.Reason
			record.Strategy = result.Strategy
			record.Stage = result.Stage
			record.Status = status
		}
		if total >= offset && len(items) < size {
			items = append(items, record)
		}
		total++
	}
	return map[string]any{"items": items, "total": total, "page": page, "page_size": size, "retention_days": historyRetentionDays}
}
func (p *CureTMDbAnimePlugin) probe(ctx context.Context) ([]ProbeItem, error) {
	p.mu.RLock()
	cfg, backend, generation := p.cfg, p.backend, p.generation
	provider := metadataProvider{host: p.host, tvdbURL: cfg.TVDBAPIURL}
	p.mu.RUnlock()
	if backend == nil {
		return nil, fmt.Errorf("服务尚未初始化")
	}
	var items []ProbeItem
	if external, ok := backend.(*externalService); ok {
		probeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		health, err := external.request(probeCtx, "/management/health", nil)
		if err != nil {
			return nil, err
		}
		if text(health["service"]) != "curetmdbanime" || integer(health["api_version"]) != 1 {
			return nil, fmt.Errorf("外部服务不是兼容的 CureTMDbAnime API v1")
		}
		result, err := external.request(probeCtx, "/management/upstreams", nil)
		if err != nil {
			return nil, err
		}
		raw, _ := json.Marshal(result["items"])
		if err = json.Unmarshal(raw, &items); err != nil || len(items) == 0 {
			return nil, fmt.Errorf("上游探测响应无效")
		}
		checkedAt := text(result["checked_at"])
		for i := range items {
			items[i].Message = redact(items[i].Message)
			state := strings.ToLower(strings.TrimSpace(items[i].State))
			switch state {
			case "available", "unavailable", "degraded", "failed", "unknown":
				items[i].State = state
			default:
				if items[i].Available {
					items[i].State = "available"
				} else if items[i].Reachable {
					items[i].State = "degraded"
				} else {
					items[i].State = "unavailable"
				}
			}
			if items[i].CheckedAt == "" {
				items[i].CheckedAt = checkedAt
			}
			if items[i].CheckedAt == "" && items[i].State != "unknown" {
				items[i].CheckedAt = p.now().UTC().Format(time.RFC3339Nano)
			}
		}
	} else {
		var tv map[string]any
		probe := func(name string, fn func(context.Context) (map[string]any, error)) {
			start := time.Now()
			probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			value, err := fn(probeCtx)
			cancel()
			item := ProbeItem{Name: name, LatencyMS: time.Since(start).Milliseconds(), State: "available", Reachable: err == nil, Available: err == nil, CheckedAt: p.now().UTC().Format(time.RFC3339Nano)}
			if err != nil {
				item.State = "unavailable"
				item.Message = redact(err.Error())
			}
			if name == "tmdb" {
				tv = value
			}
			items = append(items, item)
		}
		probe("tmdb", func(c context.Context) (map[string]any, error) { return provider.TV(c, 223564) })
		probe("tvdb", func(c context.Context) (map[string]any, error) {
			ids, _ := tv["external_ids"].(map[string]any)
			id := integer(ids["tvdb_id"])
			if id <= 0 {
				return nil, fmt.Errorf("TMDb 未返回可探测的 TVDB ID")
			}
			return provider.TVDB(c, id)
		})
		probe("bangumi", func(c context.Context) (map[string]any, error) {
			if cfg.BangumiUseProxy && cfg.BangumiAPIURL != "https://api.bgm.tv" {
				return nil, fmt.Errorf("自定义 Bangumi 地址不能借用宿主代理")
			}
			name := text(tv["name"])
			if name == "" {
				return nil, fmt.Errorf("缺少可探测的番剧名称")
			}
			if !cfg.BangumiUseProxy {
				return probeBangumiDirect(c, cfg.BangumiAPIURL, name)
			}
			return provider.BGM(c, name)
		})
	}
	p.mu.Lock()
	if generation != p.generation {
		p.mu.Unlock()
		return nil, fmt.Errorf("探测期间配置已更改，请重新探测")
	}
	p.upstreams = items
	if p.compatible {
		p.error = ""
		for _, item := range items {
			if item.State != "unknown" && !item.Available {
				p.error = "部分上游不可用；查看上游监测详情"
				break
			}
		}
	}
	p.mu.Unlock()
	return items, nil
}
func unknownProbeItems(message string, checked time.Time) []ProbeItem {
	message = redact(message)
	items := make([]ProbeItem, 0, 3)
	for _, name := range []string{"tmdb", "tvdb", "bangumi"} {
		items = append(items, ProbeItem{Name: name, State: "unknown", Message: message, CheckedAt: checked.UTC().Format(time.RFC3339Nano)})
	}
	return items
}
func (p *CureTMDbAnimePlugin) OnCron(ctx context.Context, id string) error {
	if id == "history-cleanup" {
		now := p.now().UTC()
		p.mu.Lock()
		removed := p.pruneExpiredHistoryLocked(now)
		p.mu.Unlock()
		if removed > 0 {
			p.markDirty()
		}
		return nil
	}
	if id != "upstream-monitor" || !p.isActive() {
		return nil
	}
	sampledAt := p.now().UTC()
	slot := sampledAt.Unix() / upstreamSlotSeconds * upstreamSlotSeconds
	p.mu.Lock()
	generation := p.generation
	for _, record := range p.upstreamHistory {
		if record.Slot == slot {
			p.mu.Unlock()
			return nil
		}
	}
	p.mu.Unlock()
	items, probeErr := p.probe(ctx)
	checkedAt := p.now().UTC()
	if probeErr != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		p.mu.RLock()
		current := generation == p.generation
		p.mu.RUnlock()
		if !current {
			return nil
		}
		message := redact(probeErr.Error())
		p.log("warn", "上游自动监测失败: "+message)
		items = unknownProbeItems(message, checkedAt)
	}
	record := ProbeRecord{Slot: slot, Time: checkedAt.Format(time.RFC3339), CheckedAt: checkedAt.Format(time.RFC3339), Items: items}
	p.mu.Lock()
	if generation != p.generation {
		p.mu.Unlock()
		return nil
	}
	for _, existing := range p.upstreamHistory {
		if existing.Slot == slot {
			p.mu.Unlock()
			return nil
		}
	}
	p.upstreamHistory = append(p.upstreamHistory, record)
	p.pruneUpstreamsLocked(checkedAt)
	p.mu.Unlock()
	p.markDirty()
	return nil
}
func (p *CureTMDbAnimePlugin) pruneUpstreamsLocked(now time.Time) {
	end := (now.Unix()/upstreamSlotSeconds + 1) * upstreamSlotSeconds
	start := end - upstreamSlotCount*upstreamSlotSeconds
	kept := p.upstreamHistory[:0]
	for _, record := range p.upstreamHistory {
		if record.Slot >= start && record.Slot < end {
			kept = append(kept, record)
		}
	}
	p.upstreamHistory = kept
	sort.Slice(p.upstreamHistory, func(i, j int) bool { return p.upstreamHistory[i].Slot < p.upstreamHistory[j].Slot })
}
func (p *CureTMDbAnimePlugin) ServeProxyHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/logs/stream" {
		p.serveLogStream(w, r)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20+1))
	if err != nil {
		http.Error(w, "请求体读取失败", http.StatusBadRequest)
		return
	}
	if len(body) > 1<<20 {
		http.Error(w, "请求体过大", http.StatusRequestEntityTooLarge)
		return
	}
	query := make(map[string]string, len(r.URL.Query()))
	for key, values := range r.URL.Query() {
		if len(values) > 0 {
			query[key] = values[0]
		}
	}
	resp := p.HandleAction(r.Context(), &pluginsdk.ActionRequest{
		Method:      r.Method,
		Action:      r.URL.Path,
		Query:       query,
		Body:        body,
		Actor:       r.Header.Get(pluginsdk.HeaderActor),
		Role:        r.Header.Get(pluginsdk.HeaderRole),
		IsSuperuser: strings.EqualFold(r.Header.Get(pluginsdk.HeaderIsSuperuser), "true"),
		TraceID:     r.Header.Get(pluginsdk.HeaderTraceID),
	})
	if resp == nil {
		http.NotFound(w, r)
		return
	}
	contentType := resp.ContentType
	if contentType == "" {
		contentType = "application/json; charset=utf-8"
	}
	statusCode := resp.StatusCode
	if statusCode == 0 {
		statusCode = http.StatusOK
	}
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(statusCode)
	_, _ = w.Write(resp.Body)
}

func (p *CureTMDbAnimePlugin) serveLogStream(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.NotFound(w, r)
		return
	}
	if r.Header.Get(pluginsdk.HeaderRole) != "admin" && r.Header.Get(pluginsdk.HeaderIsSuperuser) != "true" {
		http.Error(w, "需要管理员权限", http.StatusForbidden)
		return
	}
	_, backend, _ := p.snapshotBackend()
	if external, ok := backend.(*externalService); ok {
		u := external.cfg.ExternalURL + "/management/logs/stream"
		request, err := http.NewRequestWithContext(r.Context(), http.MethodGet, u, nil)
		if err != nil {
			http.Error(w, "请求无效", http.StatusBadRequest)
			return
		}
		if external.cfg.ManagementToken != "" {
			request.Header.Set("Authorization", "Bearer "+external.cfg.ManagementToken)
		}
		client := &http.Client{Transport: external.http.Transport, CheckRedirect: external.http.CheckRedirect}
		resp, err := client.Do(request)
		if err != nil {
			http.Error(w, "外部日志流连接失败", http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			http.Error(w, "外部日志流不可用", resp.StatusCode)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		reader := bufio.NewReaderSize(resp.Body, 16384)
		for {
			chunk, e := reader.ReadSlice('\n')
			if len(chunk) > 0 {
				var sanitized string
				if errors.Is(e, bufio.ErrBufferFull) {
					sanitized = redact(string(chunk))
				} else {
					sanitized = redactLine(string(chunk))
				}
				if _, err = io.WriteString(w, sanitized); err != nil {
					return
				}
				if f, ok := w.(http.Flusher); ok {
					f.Flush()
				}
			}
			if e != nil && !errors.Is(e, bufio.ErrBufferFull) {
				return
			}
		}
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "不支持流式响应", http.StatusNotImplemented)
		return
	}
	ch := make(chan LogEntry, 64)
	p.mu.Lock()
	p.subscribers[ch] = struct{}{}
	initial := append([]LogEntry(nil), p.logs...)
	p.mu.Unlock()
	defer func() { p.mu.Lock(); delete(p.subscribers, ch); p.mu.Unlock() }()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	write := func(entry LogEntry) bool {
		raw, _ := json.Marshal(entry)
		_, err := fmt.Fprintf(w, "event: log\ndata: %s\n\n", raw)
		flusher.Flush()
		return err == nil
	}
	for _, entry := range initial {
		if !write(entry) {
			return
		}
	}
	io.WriteString(w, ": connected\n\n")
	flusher.Flush()
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case entry := <-ch:
			if !write(entry) {
				return
			}
		case <-ticker.C:
			if _, err := io.WriteString(w, ": keepalive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}
