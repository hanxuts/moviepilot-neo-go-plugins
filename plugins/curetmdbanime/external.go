package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/4Nest/moviepilot-neo-go-plugins/plugins/curetmdbanime/internal/correction"
)

// externalService uses only a separately supplied plugin-owned key, never the host key.
type externalService struct {
	cfg        Config
	http       *http.Client
	provider   metadataProvider
	mu         sync.Mutex
	closed     bool
	generation uint64
	shows      map[int]externalShow
	builds     map[int]*externalBuild
	wg         sync.WaitGroup
}
type externalShow struct {
	show    *correction.Show
	expires time.Time
}
type externalBuild struct {
	done   chan struct{}
	show   *correction.Show
	err    error
	cancel context.CancelFunc
}

func newExternal(cfg Config, provider metadataProvider) *externalService {
	return &externalService{cfg: cfg, provider: provider, http: &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{MaxIdleConnsPerHost: 4, ResponseHeaderTimeout: 15 * time.Second, TLSHandshakeTimeout: 10 * time.Second, IdleConnTimeout: 90 * time.Second}, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}, shows: make(map[int]externalShow), builds: make(map[int]*externalBuild)}
}
func (s *externalService) request(ctx context.Context, path string, query url.Values) (map[string]any, error) {
	u, err := url.Parse(s.cfg.ExternalURL + path)
	if err != nil {
		return nil, fmt.Errorf("外部服务地址无效")
	}
	if query == nil {
		query = make(url.Values)
	}
	if strings.HasPrefix(path, "/3/") && s.cfg.ExternalTMDBAPIKey != "" {
		query.Set("api_key", s.cfg.ExternalTMDBAPIKey)
	}
	u.RawQuery = query.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("外部请求无效")
	}
	if strings.HasPrefix(path, "/management/") && path != "/management/health" && s.cfg.ManagementToken != "" {
		req.Header.Set("Authorization", "Bearer "+s.cfg.ManagementToken)
	}
	resp, err := s.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("外部服务请求失败: %s", redact(err.Error()))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("外部服务返回 HTTP %d", resp.StatusCode)
	}
	const limit = 16 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("读取外部响应失败")
	}
	if len(body) > limit {
		return nil, fmt.Errorf("外部响应超过 16 MiB")
	}
	var result map[string]any
	if err = json.Unmarshal(body, &result); err != nil || result == nil {
		return nil, fmt.Errorf("外部服务返回无效 JSON 对象")
	}
	return result, nil
}
func (s *externalService) Show(ctx context.Context, id int) (*correction.Show, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if id <= 0 {
		return nil, fmt.Errorf("TMDB ID 必须大于零")
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, fmt.Errorf("外部服务已关闭")
	}
	if cached, ok := s.shows[id]; ok && time.Now().Before(cached.expires) {
		show := cached.show.Clone()
		s.mu.Unlock()
		return show, nil
	}
	b := s.builds[id]
	if b == nil {
		if len(s.builds) >= 128 {
			s.mu.Unlock()
			return nil, fmt.Errorf("外部元数据请求队列已满")
		}
		buildCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		b = &externalBuild{done: make(chan struct{}), cancel: cancel}
		s.builds[id] = b
		gen := s.generation
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			defer cancel()
			show, err := s.fetchShow(buildCtx, id)
			if buildCtx.Err() != nil {
				show = nil
				err = buildCtx.Err()
			}
			s.mu.Lock()
			b.show, b.err = show, err
			if err == nil && show != nil && !s.closed && s.generation == gen {
				s.cacheShowLocked(id, show)
			}
			delete(s.builds, id)
			close(b.done)
			s.mu.Unlock()
		}()
	}
	s.mu.Unlock()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-b.done:
		if b.err != nil {
			return nil, b.err
		}
		return b.show.Clone(), nil
	}
}
func (s *externalService) fetchShow(ctx context.Context, id int) (*correction.Show, error) {
	original, err := s.provider.TV(ctx, id)
	if err != nil {
		return nil, err
	}
	if !hasAnimationGenre(original) {
		seasons := parseSeasons(original)
		return &correction.Show{TMDBID: id, Name: text(original["name"]), Anime: false, Seasons: seasons, OriginalSeasons: seasons, Mapping: map[correction.Point]correction.Point{}, Source: "tmdb"}, nil
	}
	raw, err := s.request(ctx, fmt.Sprintf("/3/tv/%d", id), nil)
	if err != nil {
		return nil, err
	}
	mapping, err := s.request(ctx, fmt.Sprintf("/cache/mapping/%d", id), nil)
	if err != nil {
		return nil, err
	}
	show := &correction.Show{TMDBID: id, Name: text(raw["name"]), Anime: true, Seasons: parseSeasons(raw), OriginalSeasons: parseSeasons(original), Mapping: make(map[correction.Point]correction.Point), Source: "external", Status: text(raw["status"]), LastAirDate: text(raw["last_air_date"]), LastEpisodeToAir: parseEpisode(raw["last_episode_to_air"]), NextEpisodeToAir: parseEpisode(raw["next_episode_to_air"])}
	for seasonKey, episodesValue := range mapping {
		season, e := strconv.Atoi(seasonKey)
		if e != nil {
			return nil, fmt.Errorf("外部映射季号无效")
		}
		episodes, ok := episodesValue.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("外部映射集列表无效")
		}
		for episodeKey, targetValue := range episodes {
			episode, e := strconv.Atoi(episodeKey)
			target, ok := targetValue.(map[string]any)
			if e != nil || !ok {
				return nil, fmt.Errorf("外部映射集号无效")
			}
			point := correction.Point{Season: integer(target["season"]), Episode: integer(target["episode"])}
			if season < 0 || episode < 1 || point.Season < 0 || point.Episode < 1 {
				return nil, fmt.Errorf("外部映射目标无效")
			}
			show.Mapping[correction.Point{Season: season, Episode: episode}] = point
		}
	}
	if len(show.Seasons) > 0 {
		seasonCtx, cancelSeasons := context.WithCancel(ctx)
		defer cancelSeasons()
		jobs := make(chan int)
		var firstErr error
		var errOnce sync.Once
		var wg sync.WaitGroup
		for range min(4, len(show.Seasons)) {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for idx := range jobs {
					seasonRaw, e := s.request(seasonCtx, fmt.Sprintf("/3/tv/%d/season/%d", id, show.Seasons[idx].SeasonNumber), nil)
					if e != nil {
						errOnce.Do(func() {
							firstErr = e
							cancelSeasons()
						})
						continue
					}
					show.Seasons[idx].Episodes = parseEpisodes(seasonRaw)
				}
			}()
		}
		for i := range show.Seasons {
			select {
			case jobs <- i:
			case <-seasonCtx.Done():
			}
		}
		close(jobs)
		wg.Wait()
		if firstErr != nil {
			return nil, firstErr
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	return show, nil
}
func (s *externalService) cacheShowLocked(id int, show *correction.Show) {
	if len(s.shows) >= 256 {
		now := time.Now()
		oldestID := 0
		oldest := now.Add(2 * time.Hour)
		for key, entry := range s.shows {
			if now.After(entry.expires) {
				delete(s.shows, key)
			} else if !entry.expires.After(oldest) {
				oldestID = key
				oldest = entry.expires
			}
		}
		if len(s.shows) >= 256 {
			delete(s.shows, oldestID)
		}
	}
	s.shows[id] = externalShow{show: show, expires: time.Now().Add(2 * time.Hour)}
}
func (s *externalService) Metadata(ctx context.Context, resource string, id, season, episode int, original map[string]any) (map[string]any, bool, error) {
	show, err := s.Show(ctx, id)
	if err != nil {
		return nil, false, err
	}
	if !show.Anime {
		return original, false, nil
	}
	path := fmt.Sprintf("/3/tv/%d", id)
	switch resource {
	case "tv":
	case "season":
		path += fmt.Sprintf("/season/%d", season)
	case "episode":
		path += fmt.Sprintf("/season/%d/episode/%d", season, episode)
	default:
		return nil, false, fmt.Errorf("不支持的元数据类型")
	}
	raw, err := s.request(ctx, path, nil)
	if err != nil {
		return nil, false, err
	}
	return raw, !reflect.DeepEqual(raw, original), nil
}
func (s *externalService) Refresh(context.Context) error {
	return fmt.Errorf("外部服务不可由插件重启或刷新；请在服务端更新数据")
}
func (s *externalService) Clear(id int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.generation++
	if id == 0 {
		clear(s.shows)
	} else {
		delete(s.shows, id)
	}
}
func (s *externalService) Snapshot() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	return map[string]any{"cached_shows": len(s.shows), "mode": "external"}
}
func (s *externalService) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	for _, b := range s.builds {
		b.cancel()
	}
	s.mu.Unlock()
	s.wg.Wait()
	s.http.CloseIdleConnections()
	return nil
}

func parseSeasons(raw map[string]any) []correction.Season {
	items, _ := raw["seasons"].([]any)
	out := make([]correction.Season, 0, len(items))
	for _, item := range items {
		v, ok := item.(map[string]any)
		if !ok {
			continue
		}
		out = append(out, correction.Season{SeasonNumber: integer(v["season_number"]), EpisodeCount: integer(v["episode_count"]), Name: text(v["name"]), AirDate: text(v["air_date"]), Episodes: parseEpisodes(v)})
	}
	return out
}
func parseEpisodes(raw map[string]any) []correction.Episode {
	items, _ := raw["episodes"].([]any)
	out := make([]correction.Episode, 0, len(items))
	for _, item := range items {
		v, ok := item.(map[string]any)
		if !ok {
			continue
		}
		out = append(out, correction.Episode{ID: integer(v["id"]), SeasonNumber: integer(v["season_number"]), EpisodeNumber: integer(v["episode_number"]), Name: text(v["name"]), AirDate: text(v["air_date"]), EpisodeType: text(v["episode_type"])})
	}
	return out
}
func parseEpisode(value any) *correction.Episode {
	v, ok := value.(map[string]any)
	if !ok {
		return nil
	}
	return &correction.Episode{ID: integer(v["id"]), SeasonNumber: integer(v["season_number"]), EpisodeNumber: integer(v["episode_number"]), Name: text(v["name"]), AirDate: text(v["air_date"]), EpisodeType: text(v["episode_type"])}
}
func integer(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case float64:
		return int(n)
	case json.Number:
		i, _ := n.Int64()
		return int(i)
	}
	return 0
}
func text(v any) string { s, _ := v.(string); return s }
func hasAnimationGenre(raw map[string]any) bool {
	switch genres := raw["genres"].(type) {
	case []any:
		for _, genre := range genres {
			v, _ := genre.(map[string]any)
			if integer(v["id"]) == 16 {
				return true
			}
		}
	case []map[string]any:
		for _, genre := range genres {
			if integer(genre["id"]) == 16 {
				return true
			}
		}
	}
	return false
}
