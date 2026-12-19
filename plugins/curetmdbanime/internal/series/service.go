// SPDX-License-Identifier: AGPL-3.0-only
// Adapted from wikrin/CureTMDbAnime; upstream https://github.com/wikrin/CureTMDbAnime .
package series

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/4Nest/moviepilot-neo-go-plugins/plugins/curetmdbanime/internal/correction"
)

const buildTimeout = 30 * time.Second
const cacheTTL = 5 * time.Hour
const lastGoodTTL = 2 * cacheTTL
const sourceTTL = 2 * time.Hour
const defaultBangumiURL = "https://api.bgm.tv"
const defaultTVDBURL = "https://api4.thetvdb.com/v4"

var ErrClosed = errors.New("series service is closed")

type Provider interface {
	TV(context.Context, int) (map[string]any, error)
	Season(context.Context, int, int) (map[string]any, error)
	TVDB(context.Context, int) (map[string]any, error)
}
type Config struct {
	Source, BangumiAPIURL, TVDBAPIURL, ReferencePriority string
	BangumiUseProxy                                      bool
	NeedEpisodeDates                                     bool
}
type cacheEntry struct {
	result             *result
	expires, goodUntil time.Time
	error              string
	stale              bool
}
type build struct {
	done   chan struct{}
	result *result
	err    error
	cancel context.CancelFunc
}
type refresh struct {
	done   chan struct{}
	err    error
	cancel context.CancelFunc
}
type referenceCache struct {
	entry   *reference
	expires time.Time
}
type Service struct {
	provider                     Provider
	cfg                          Config
	priority                     []string
	configErr                    error
	http                         *http.Client
	mu                           sync.Mutex
	closed                       bool
	cache                        map[int]cacheEntry
	lastGood                     map[int]cacheEntry
	builds                       map[int]*build
	references                   map[string]referenceCache
	boundaries                   map[int]boundaryHistory
	failures                     map[int]string
	source                       map[int]*reference
	sourceLoaded                 bool
	sourceAttempt, sourceSuccess time.Time
	sourceError                  string
	generation                   uint64
	refreshing                   *refresh
	workers                      chan struct{}
	wg                           sync.WaitGroup
}

func New(provider Provider, cfg Config) *Service {
	cfg.Source = strings.TrimSpace(cfg.Source)
	cfg.BangumiAPIURL = strings.TrimRight(strings.TrimSpace(cfg.BangumiAPIURL), "/")
	cfg.TVDBAPIURL = strings.TrimRight(strings.TrimSpace(cfg.TVDBAPIURL), "/")
	if cfg.BangumiAPIURL == "" {
		cfg.BangumiAPIURL = defaultBangumiURL
	}
	if cfg.TVDBAPIURL == "" {
		cfg.TVDBAPIURL = defaultTVDBURL
	}
	if strings.TrimSpace(cfg.ReferencePriority) == "" {
		cfg.ReferencePriority = "tvdb,bangumi"
	}
	s := &Service{provider: provider, cfg: cfg, cache: make(map[int]cacheEntry), lastGood: make(map[int]cacheEntry), builds: make(map[int]*build), references: make(map[string]referenceCache), boundaries: make(map[int]boundaryHistory), workers: make(chan struct{}, 8), failures: make(map[int]string)}
	var errs []error
	if provider == nil {
		errs = append(errs, errors.New("metadata provider is required"))
	}
	for _, u := range []string{cfg.Source, cfg.BangumiAPIURL, cfg.TVDBAPIURL} {
		if u != "" {
			if e := validateURL(u); e != nil {
				errs = append(errs, e)
			}
		}
	}
	seen := make(map[string]bool)
	for _, p := range strings.Split(cfg.ReferencePriority, ",") {
		p = strings.ToLower(strings.TrimSpace(p))
		if (p != "tvdb" && p != "bangumi") || seen[p] {
			errs = append(errs, errors.New("reference_priority must contain unique tvdb/bangumi names"))
			break
		}
		seen[p] = true
		s.priority = append(s.priority, p)
	}
	if cfg.BangumiUseProxy && cfg.BangumiAPIURL != defaultBangumiURL {
		errs = append(errs, errors.New("custom bangumi_api_url with bangumi_use_proxy requires a host bridge supporting that endpoint; disable bangumi_use_proxy for direct access"))
	}
	s.configErr = errors.Join(errs...)
	transport := &http.Transport{Proxy: nil, DialContext: (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext, TLSHandshakeTimeout: 5 * time.Second, ResponseHeaderTimeout: 10 * time.Second, MaxConnsPerHost: 8, MaxIdleConnsPerHost: 8, MaxIdleConns: 16, IdleConnTimeout: 30 * time.Second}
	s.http = &http.Client{Transport: transport, Timeout: 15 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("too many redirects")
		}
		return validateURL(req.URL.String())
	}}
	return s
}
func validateURL(value string) error {
	u, e := url.Parse(value)
	if e != nil || u == nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.Fragment != "" {
		return errors.New("reference URL must be HTTP(S) without credentials or a fragment")
	}
	if _, e := net.LookupPort("tcp", u.Port()); u.Port() != "" && e != nil {
		return errors.New("invalid reference URL port")
	}
	return nil
}
func cloneShow(show *correction.Show) *correction.Show {
	if show == nil {
		return nil
	}
	out := *show
	out.Seasons = cloneSeasons(show.Seasons)
	out.OriginalSeasons = cloneSeasons(show.OriginalSeasons)
	out.Mapping = make(map[correction.Point]correction.Point, len(show.Mapping))
	for k, v := range show.Mapping {
		out.Mapping[k] = v
	}
	if show.LastEpisodeToAir != nil {
		ep := *show.LastEpisodeToAir
		out.LastEpisodeToAir = &ep
	}
	if show.NextEpisodeToAir != nil {
		ep := *show.NextEpisodeToAir
		out.NextEpisodeToAir = &ep
	}
	return &out
}
func cloneSeasons(in []correction.Season) []correction.Season {
	out := append([]correction.Season(nil), in...)
	for i := range out {
		out[i].Episodes = append([]correction.Episode(nil), out[i].Episodes...)
	}
	return out
}

func (s *Service) Show(ctx context.Context, id int) (*correction.Show, error) {
	r, e := s.get(ctx, id)
	if r == nil {
		return nil, e
	}
	return cloneShow(r.show), e
}
func (s *Service) get(ctx context.Context, id int) (*result, error) {
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	if id <= 0 {
		return nil, errors.New("tmdb_id must be positive")
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, ErrClosed
	}
	if s.configErr != nil {
		s.mu.Unlock()
		return nil, s.configErr
	}
	now := time.Now()
	if entry, ok := s.cache[id]; ok && now.Before(entry.expires) {
		s.mu.Unlock()
		return entry.result, nil
	}
	b := s.builds[id]
	if b == nil {
		if len(s.builds) >= 128 {
			s.mu.Unlock()
			return nil, errors.New("series build queue is full")
		}
		buildCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), buildTimeout)
		b = &build{done: make(chan struct{}), cancel: cancel}
		s.builds[id] = b
		s.wg.Add(1)
		go s.runBuild(buildCtx, id, b)
	}
	s.mu.Unlock()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-b.done:
		return b.result, b.err
	}
}
func (s *Service) runBuild(ctx context.Context, id int, b *build) {
	defer s.wg.Done()
	defer b.cancel()
	var r *result
	var e error
	select {
	case s.workers <- struct{}{}:
		r, e = s.process(ctx, id)
		<-s.workers
	case <-ctx.Done():
		e = ctx.Err()
	}
	if ctx.Err() != nil {
		r = nil
		e = ctx.Err()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	b.result, b.err = r, e
	if e != nil {
		s.failures[id] = e.Error()
		if len(s.failures) > 512 {
			for old := range s.failures {
				if old != id {
					delete(s.failures, old)
					break
				}
			}
		}
		if old, ok := s.lastGood[id]; ok && time.Now().Before(old.goodUntil) {
			b.result = old.result
			old.stale = true
			old.error = e.Error()
			s.lastGood[id] = old
		}
	} else if r != nil && !s.closed && s.generation == r.generation {
		now := time.Now()
		delete(s.failures, id)
		entry := cacheEntry{result: r, expires: now.Add(cacheTTL), goodUntil: now.Add(lastGoodTTL)}
		s.cache[id] = entry
		s.lastGood[id] = entry
		s.pruneLocked()
	}
	delete(s.builds, id)
	close(b.done)
}
func (s *Service) pruneLocked() {
	now := time.Now()
	for id, e := range s.cache {
		if !now.Before(e.expires) {
			delete(s.cache, id)
		}
	}
	for id, e := range s.lastGood {
		if !now.Before(e.goodUntil) {
			delete(s.lastGood, id)
		}
	}
	for len(s.cache) > 512 {
		var oldest int
		var date time.Time
		for id, e := range s.cache {
			if date.IsZero() || e.expires.Before(date) {
				oldest, date = id, e.expires
			}
		}
		delete(s.cache, oldest)
		delete(s.lastGood, oldest)
	}
	for len(s.lastGood) > 512 {
		var oldest int
		var date time.Time
		for id, e := range s.lastGood {
			if date.IsZero() || e.goodUntil.Before(date) {
				oldest, date = id, e.goodUntil
			}
		}
		delete(s.lastGood, oldest)
	}
}
func (s *Service) Clear(id int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.generation++
	if id > 0 {
		delete(s.cache, id)
		delete(s.lastGood, id)
		delete(s.boundaries, id)
		delete(s.failures, id)
	} else {
		s.failures = make(map[int]string)
		s.cache = make(map[int]cacheEntry)
		s.lastGood = make(map[int]cacheEntry)
		s.boundaries = make(map[int]boundaryHistory)
		s.references = make(map[string]referenceCache)
	}
}
func (s *Service) Snapshot() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked()
	entries := make([]map[string]any, 0, len(s.lastGood))
	for id, e := range s.lastGood {
		entries = append(entries, map[string]any{"tmdb_id": id, "source": e.result.show.Source, "expires_at": e.expires, "stale": e.stale, "error": e.error, "warnings": append([]string(nil), e.result.warnings...)})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i]["tmdb_id"].(int) < entries[j]["tmdb_id"].(int) })
	state := "ready"
	errText := s.sourceError
	if s.closed {
		state = "closed"
	}
	if s.configErr != nil {
		state = "error"
		errText = s.configErr.Error()
	}
	failures := make(map[int]string, len(s.failures))
	for id, e := range s.failures {
		failures[id] = e
	}
	return map[string]any{"state": state, "error": errText, "failures": failures, "cache": map[string]any{"count": len(s.cache), "building": len(s.builds), "items": entries}, "source": map[string]any{"configured": s.cfg.Source != "", "loaded": s.sourceLoaded, "entries": len(s.source), "generation": s.generation, "last_attempt": s.sourceAttempt, "last_success": s.sourceSuccess, "error": s.sourceError, "stale": s.sourceLoaded && (s.sourceError != "" || time.Since(s.sourceSuccess) > sourceTTL)}, "bangumi_use_proxy": s.cfg.BangumiUseProxy, "reference_priority": append([]string(nil), s.priority...)}
}
func (s *Service) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	for _, b := range s.builds {
		b.cancel()
	}
	if s.refreshing != nil {
		s.refreshing.cancel()
	}
	s.mu.Unlock()
	s.wg.Wait()
	s.http.CloseIdleConnections()
	return nil
}
func (s *Service) cachedReference(key string) *reference {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.references[key]
	if ok && time.Now().Before(c.expires) {
		return c.entry
	}
	return nil
}
func (s *Service) saveReference(key string, ref *reference) {
	if ref == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.references) >= 128 {
		s.references = make(map[string]referenceCache)
	}
	s.references[key] = referenceCache{entry: ref, expires: time.Now().Add(6 * time.Hour)}
}
func providerError(kind string, id int, e error) error { return fmt.Errorf("%s %d: %w", kind, id, e) }
