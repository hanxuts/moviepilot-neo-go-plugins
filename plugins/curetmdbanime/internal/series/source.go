// SPDX-License-Identifier: AGPL-3.0-only
package series

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"
)

type budgetKey struct{}

func withRequestBudget(ctx context.Context) context.Context {
	return context.WithValue(ctx, budgetKey{}, new(atomic.Int32))
}
func (s *Service) httpJSON(ctx context.Context, method, target string, body any, limit int64) (any, error) {
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	if counter, ok := ctx.Value(budgetKey{}).(*atomic.Int32); ok && counter.Add(1) > 100 {
		return nil, errors.New("reference request budget exhausted")
	}
	if e := validateURL(target); e != nil {
		return nil, e
	}
	var reader io.Reader
	if body != nil {
		data, e := json.Marshal(body)
		if e != nil {
			return nil, e
		}
		reader = bytes.NewReader(data)
	}
	req, e := http.NewRequestWithContext(ctx, method, target, reader)
	if e != nil {
		return nil, e
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "CureTMDbAnime-native/1.0 (+https://github.com/4Nest/moviepilot-neo-go-plugins)")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, e := s.http.Do(req)
	if e != nil {
		return nil, e
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("reference HTTP status %d", resp.StatusCode)
	}
	data, e := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if e != nil {
		return nil, e
	}
	if int64(len(data)) > limit {
		return nil, errors.New("reference response exceeds size limit")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var out any
	if e := decoder.Decode(&out); e != nil {
		return nil, fmt.Errorf("invalid reference JSON: %w", e)
	}
	var trailing any
	if e := decoder.Decode(&trailing); e != io.EOF {
		return nil, errors.New("reference JSON has trailing data")
	}
	return out, nil
}
func (s *Service) ensureSource(ctx context.Context) error {
	if s.cfg.Source == "" {
		return nil
	}
	s.mu.Lock()
	loaded := s.sourceLoaded
	fresh := loaded && time.Since(s.sourceSuccess) < sourceTTL
	s.mu.Unlock()
	if fresh {
		return nil
	}
	e := s.Refresh(ctx)
	if e != nil && loaded {
		return nil
	}
	return e
}
func (s *Service) Refresh(ctx context.Context) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return ErrClosed
	}
	if s.configErr != nil {
		s.mu.Unlock()
		return s.configErr
	}
	if s.cfg.Source == "" {
		s.mu.Unlock()
		return nil
	}
	current := s.refreshing
	if current == nil {
		current = &refresh{done: make(chan struct{})}
		s.refreshing = current
		s.sourceAttempt = time.Now()
		s.wg.Add(1)
		refreshCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		current.cancel = cancel
		go func() {
			defer s.wg.Done()
			defer cancel()
			entries, e := s.loadSource(refreshCtx)
			s.mu.Lock()
			defer s.mu.Unlock()
			current.err = e
			if e != nil {
				s.sourceError = e.Error()
			} else if !s.closed {
				s.source = entries
				s.sourceLoaded = true
				s.sourceSuccess = time.Now()
				s.sourceError = ""
				s.generation++
				s.cache = make(map[int]cacheEntry)
				s.references = make(map[string]referenceCache)
			}
			s.refreshing = nil
			close(current.done)
		}()
	}
	s.mu.Unlock()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-current.done:
		return current.err
	}
}
func (s *Service) loadSource(ctx context.Context) (map[int]*reference, error) {
	raw, e := s.httpJSON(ctx, http.MethodGet, s.cfg.Source, nil, 16<<20)
	if e != nil {
		return nil, fmt.Errorf("CureTMDb source: %w", e)
	}
	data, ok := raw.(map[string]any)
	if !ok || data == nil {
		return nil, errors.New("CureTMDb source must be an object keyed by TMDB ID")
	}
	out := make(map[int]*reference, len(data))
	for key, value := range data {
		id, e := strconv.Atoi(key)
		if e != nil || id <= 0 {
			return nil, errors.New("CureTMDb source contains an invalid TMDB ID")
		}
		m, ok := value.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("CureTMDb %d must be an object", id)
		}
		ref, e := parseReference(m, "curetmdb")
		if e != nil {
			return nil, fmt.Errorf("CureTMDb %d: %w", id, e)
		}
		if len(ref.seasons) == 0 {
			return nil, fmt.Errorf("CureTMDb %d has no seasons", id)
		}
		out[id] = ref
	}
	return out, nil
}
