// SPDX-License-Identifier: AGPL-3.0-only
// Bangumi parsing adapted from wikrin/CureTMDbAnime internal/references.
package series

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

var errKeepOriginal = errors.New("Bangumi confirms original seasonal continuity")
var seasonPatterns = []*regexp.Regexp{
	regexp.MustCompile(`[第\s]*([一二三四五六七八九十壹贰叁肆伍陆柒捌玖拾0-9]+)\s*(?:季|期)`),
	regexp.MustCompile(`(?i)(?:Season|S)\s*([IVXLCDM]+)`),
	regexp.MustCompile(`(?i)(?:Season|S)\s*([0-9]+)`),
	regexp.MustCompile(`(?i)([0-9]{1,2})(?:st|nd|rd|th)\s+season`),
}
var chineseDigits = regexp.MustCompile(`^[零一二三四五六七八九十壹贰叁肆伍陆柒捌玖拾]+$`)
var romanDigits = regexp.MustCompile(`^[IVXLCDM]+$`)
var punctuation = regexp.MustCompile(`[\p{P}\p{S}\s]`)
var hintSeason = regexp.MustCompile(`(?:[第\s]*([一二三四五六七八九十壹贰叁肆伍陆柒捌玖拾0-9]+)\s*(?:季|期)|(?:season|s)([0-9]+|[ivx]+)|([0-9]+)(?:st|nd|rd|th)season)$`)
var hintContinuation = regexp.MustCompile(`(?:part(?:0*2|ii)|第?[2二]クール|[后後]半(?:部|段)?|[后後]篇)$`)
var hintExcluded = regexp.MustCompile(`剧场版|劇場版|电影|電影|外传|外傳|外伝|番外|特别篇|特別篇|重制|重製|重置版|重启|重啟|ova|oad|movie|spinoff|reboot|remake`)

func numberConverter(s string) int {
	if n, e := strconv.Atoi(s); e == nil {
		return n
	}
	if chineseDigits.MatchString(s) {
		digits := map[rune]int{'零': 0, '一': 1, '二': 2, '三': 3, '四': 4, '五': 5, '六': 6, '七': 7, '八': 8, '九': 9, '壹': 1, '贰': 2, '叁': 3, '肆': 4, '伍': 5, '陆': 6, '柒': 7, '捌': 8, '玖': 9}
		n, tmp := 0, 0
		for _, r := range s {
			if r == '十' || r == '拾' {
				if tmp == 0 {
					tmp = 1
				}
				n += tmp * 10
				tmp = 0
			} else {
				tmp = digits[r]
			}
		}
		return n + tmp
	}
	s = strings.ToUpper(s)
	if romanDigits.MatchString(s) {
		digits := map[byte]int{'I': 1, 'V': 5, 'X': 10, 'L': 50, 'C': 100, 'D': 500, 'M': 1000}
		n, prev := 0, 0
		for i := len(s) - 1; i >= 0; i-- {
			v := digits[s[i]]
			if v < prev {
				n -= v
			} else {
				n += v
			}
			prev = v
		}
		return n
	}
	return 0
}
func extractSeason(name, nameCN string) int {
	for _, v := range []string{nameCN, name} {
		for _, re := range seasonPatterns {
			m := re.FindStringSubmatch(v)
			if len(m) > 1 {
				n := numberConverter(m[1])
				if n > 0 {
					return n
				}
				return 1
			}
		}
	}
	return 1
}
func episodeCount(raw map[string]any) (int, bool) {
	for _, k := range []string{"eps", "total_episodes"} {
		if n := number(raw, k); n > 0 {
			return n, false
		}
	}
	return 12, true
}
func normalizedReference(raw map[string]any, kind string) (*reference, error) {
	if raw == nil {
		return nil, errors.New("reference bridge returned no data")
	}
	ref, e := parseReference(raw, kind)
	if e != nil {
		return nil, e
	}
	if len(ref.seasons) == 0 {
		return nil, nil
	}
	return ref, nil
}
func (s *Service) tvdb(ctx context.Context, id int, cachedOnly bool) (*reference, error) {
	key := fmt.Sprintf("tvdb:%d", id)
	if ref := s.cachedReference(key); ref != nil {
		return ref, nil
	}
	if cachedOnly {
		return nil, nil
	}
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	raw, e := s.provider.TVDB(ctx, id)
	if e != nil {
		return nil, providerError("TVDB", id, e)
	}
	ref, e := normalizedReference(cloneMap(raw), "tvdb")
	if e != nil {
		return nil, fmt.Errorf("TVDB bridge: %w", e)
	}
	s.saveReference(key, ref)
	return ref, nil
}
func (s *Service) bangumiBridge(ctx context.Context, title string, cachedOnly bool) (*reference, error) {
	key := "bangumi:" + title
	if ref := s.cachedReference(key); ref != nil {
		return ref, nil
	}
	if cachedOnly {
		return nil, nil
	}
	bridge, ok := s.provider.(interface {
		BGM(context.Context, string) (map[string]any, error)
	})
	if !ok {
		return nil, errors.New("bangumi_use_proxy requires the public host Bangumi bridge")
	}
	raw, e := bridge.BGM(ctx, title)
	if e != nil {
		return nil, fmt.Errorf("Bangumi bridge: %w", e)
	}
	raw = cloneMap(raw)
	ref, e := normalizedReference(raw, "bangumi")
	if e != nil {
		return nil, fmt.Errorf("Bangumi bridge: %w", e)
	}
	if ref == nil && raw["subjects"] != nil {
		ref = &reference{source: "bangumi"}
	}
	if ref != nil && raw["subjects"] != nil {
		ref.subjects, e = maps(raw["subjects"])
		if e != nil {
			return nil, e
		}
	}
	s.saveReference(key, ref)
	return ref, nil
}
func subjectAtDate(subjects []map[string]any, date string) map[string]any {
	d, e := time.Parse(time.DateOnly, date)
	if e != nil {
		return nil
	}
	var best map[string]any
	distance := 11
	for _, item := range subjects {
		day, e := time.Parse(time.DateOnly, text(item, "date"))
		if e != nil {
			continue
		}
		days := int(day.Sub(d).Hours() / 24)
		if days < 0 {
			days = -days
		}
		if days < distance {
			best, distance = item, days
		}
	}
	return best
}
func referenceFromSubjects(subjects []map[string]any, date string) (*reference, error) {
	root := subjectAtDate(subjects, date)
	if root == nil {
		return nil, nil
	}
	byID := make(map[int]map[string]any, len(subjects))
	for _, item := range subjects {
		byID[number(item, "id")] = item
	}
	seen := make(map[int]bool)
	var sequence []map[string]any
	var visit func(map[string]any) error
	visit = func(item map[string]any) error {
		id := number(item, "id")
		if id <= 0 {
			return errors.New("Bangumi bridge subject has no ID")
		}
		if seen[id] {
			return nil
		}
		seen[id] = true
		sequence = append(sequence, item)
		related, e := maps(item["relations"])
		if item["relations"] == nil {
			related = nil
			e = nil
		}
		if e != nil {
			return e
		}
		for _, r := range related {
			if text(r, "relation") == "续集" || text(r, "relation") == "sequel" {
				next := byID[number(r, "id")]
				if next == nil {
					return errors.New("Bangumi bridge returned an incomplete sequel graph")
				}
				if e := visit(next); e != nil {
					return e
				}
			}
		}
		return nil
	}
	if e := visit(root); e != nil {
		return nil, e
	}
	if len(sequence) < 2 {
		return nil, nil
	}
	byNumber := make(map[int]*seasonEntry)
	for _, item := range sequence {
		platform := text(item, "platform")
		if platform == "剧场版" || platform == "OVA" {
			continue
		}
		n := extractSeason(text(item, "name"), text(item, "name_cn"))
		count, estimated := episodeCount(item)
		name := text(item, "name_cn")
		episodes, e := maps(item["episodes"])
		if e != nil {
			return nil, e
		}
		if old := byNumber[n]; old != nil {
			equal, e := sequential(episodes)
			if e != nil {
				return nil, e
			}
			if !equal {
				old.count += count
				old.estimated = old.estimated || estimated
				continue
			}
			n = 1
			for k := range byNumber {
				n = max(n, k+1)
			}
		}
		byNumber[n] = &seasonEntry{number: n, count: count, estimated: estimated, name: &name, firstDate: text(item, "date"), episodes: episodes}
	}
	ref := &reference{source: "bangumi", subjects: subjects}
	for _, entry := range byNumber {
		ref.seasons = append(ref.seasons, entry)
	}
	sort.Slice(ref.seasons, func(i, j int) bool { return ref.seasons[i].number < ref.seasons[j].number })
	return ref, nil
}
func (s *Service) bgmJSON(ctx context.Context, method, path string, body any) (any, error) {
	return s.httpJSON(ctx, method, s.cfg.BangumiAPIURL+"/"+strings.TrimLeft(path, "/"), body, 4<<20)
}
func (s *Service) searchSubjects(ctx context.Context, title string, start, end time.Time) ([]map[string]any, bool, error) {
	body := map[string]any{"keyword": punctuation.ReplaceAllString(title, ""), "sort": "match", "filter": map[string]any{"type": []int{2}, "air_date": []string{">=" + start.Format(time.DateOnly), "<=" + end.Format(time.DateOnly)}}}
	raw, e := s.bgmJSON(ctx, http.MethodPost, "v0/search/subjects", body)
	if e != nil {
		return nil, false, e
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, false, errors.New("Bangumi search must return an object")
	}
	list, e := maps(m["data"])
	if e != nil {
		return nil, false, e
	}
	return list, number(m, "total") <= len(list), nil
}
func (s *Service) searchBangumi(ctx context.Context, title, date string) ([]map[string]any, error) {
	if title == "" || date == "" {
		return nil, nil
	}
	d, e := time.Parse(time.DateOnly, date)
	if e != nil {
		return nil, e
	}
	list, _, e := s.searchSubjects(ctx, title, d.AddDate(0, 0, -10), d.AddDate(0, 0, 10))
	return list, e
}
func (s *Service) bangumiEpisodes(ctx context.Context, id int) ([]map[string]any, error) {
	raw, e := s.bgmJSON(ctx, http.MethodGet, "v0/episodes?subject_id="+url.QueryEscape(strconv.Itoa(id)), nil)
	if e != nil {
		return nil, e
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, errors.New("Bangumi episodes must return an object")
	}
	return maps(m["data"])
}
func sequential(episodes []map[string]any) (bool, error) {
	if len(episodes) == 0 {
		return false, errors.New("Bangumi first episode is unavailable")
	}
	a, ok := integer(episodes[0]["sort"])
	b, ok2 := integer(episodes[0]["ep"])
	return ok && ok2 && a == b, nil
}
func (s *Service) bangumiSequential(ctx context.Context, id int) (bool, error) {
	eps, e := s.bangumiEpisodes(ctx, id)
	if e != nil {
		return false, e
	}
	return sequential(eps)
}
func (s *Service) bangumiSeasonInfo(ctx context.Context, item map[string]any) (*reference, error) {
	id := number(item, "id")
	if id <= 0 {
		return nil, errors.New("Bangumi subject has no valid ID")
	}
	visited := make(map[int]bool)
	var ids []int
	var visit func(int) error
	visit = func(id int) error {
		if e := ctx.Err(); e != nil {
			return e
		}
		if visited[id] {
			return nil
		}
		if len(visited) >= 100 {
			return errors.New("Bangumi sequel graph exceeds limit")
		}
		visited[id] = true
		ids = append(ids, id)
		raw, e := s.bgmJSON(ctx, http.MethodGet, fmt.Sprintf("v0/subjects/%d/subjects", id), nil)
		if e != nil {
			return e
		}
		if m, ok := raw.(map[string]any); ok {
			raw = m[""]
		}
		related, e := maps(raw)
		if e != nil {
			return e
		}
		for _, r := range related {
			if text(r, "relation") == "续集" {
				next := number(r, "id")
				if next <= 0 {
					return errors.New("invalid Bangumi sequel ID")
				}
				if e := visit(next); e != nil {
					return e
				}
			}
		}
		return nil
	}
	if e := visit(id); e != nil {
		return nil, e
	}
	if len(ids) < 2 {
		return nil, nil
	}
	byNumber := make(map[int]*seasonEntry)
	for _, id := range ids {
		raw, e := s.bgmJSON(ctx, http.MethodGet, fmt.Sprintf("v0/subjects/%d", id), nil)
		if e != nil {
			return nil, e
		}
		detail, ok := raw.(map[string]any)
		if !ok {
			return nil, errors.New("Bangumi detail must return an object")
		}
		platform := text(detail, "platform")
		if platform == "剧场版" || platform == "OVA" {
			continue
		}
		n := extractSeason(text(detail, "name"), text(detail, "name_cn"))
		count, estimated := episodeCount(detail)
		name := text(detail, "name_cn")
		if prev := byNumber[n]; prev != nil {
			equal, e := s.bangumiSequential(ctx, id)
			if e != nil {
				return nil, e
			}
			if !equal {
				prev.count += count
				prev.estimated = prev.estimated || estimated
				continue
			}
			n = 1
			for k := range byNumber {
				n = max(n, k+1)
			}
		}
		byNumber[n] = &seasonEntry{number: n, count: count, estimated: estimated, name: &name, firstDate: text(detail, "date")}
	}
	ref := &reference{source: "bangumi"}
	for _, entry := range byNumber {
		ref.seasons = append(ref.seasons, entry)
	}
	sort.Slice(ref.seasons, func(i, j int) bool { return ref.seasons[i].number < ref.seasons[j].number })
	if len(ref.seasons) == 0 {
		return nil, nil
	}
	return ref, nil
}
func (s *Service) bangumi(ctx context.Context, raw map[string]any) (*reference, error) {
	title := text(raw, "original_name")
	if title == "" {
		return nil, nil
	}
	if s.cfg.BangumiUseProxy {
		ref, e := s.bangumiBridge(ctx, title, false)
		if e != nil || ref == nil {
			return ref, e
		}
		if len(ref.subjects) > 0 {
			if valid := validSeasons(raw); len(valid) == 2 {
				if item := subjectAtDate(ref.subjects, text(valid[1], "air_date")); item != nil && extractSeason(text(item, "name"), text(item, "name_cn")) == 1 {
					episodes, e := maps(item["episodes"])
					if e != nil {
						return nil, e
					}
					equal, e := sequential(episodes)
					if e != nil {
						return nil, e
					}
					if !equal {
						return nil, errKeepOriginal
					}
				}
			}
			return referenceFromSubjects(ref.subjects, text(raw, "first_air_date"))
		}
		// Older bridges without subjects retain only normalized reference seasons.
		if len(validSeasons(raw)) == 2 && len(ref.seasons) > 0 && ref.seasons[0].number == 1 {
			eps := ref.seasons[0].episodes
			if len(eps) > 0 && eps[0]["sort"] != nil && eps[0]["ep"] != nil {
				eq, e := sequential(eps)
				if e != nil {
					return nil, e
				}
				if !eq {
					return nil, errKeepOriginal
				}
			}
		}
		if len(ref.seasons) < 2 {
			return nil, nil
		}
		return ref, nil
	}
	if valid := validSeasons(raw); len(valid) == 2 {
		date := text(valid[1], "air_date")
		if date == "" {
			date = text(raw, "first_air_date")
		}
		items, e := s.searchBangumi(ctx, title, date)
		if e != nil {
			return nil, e
		}
		if len(items) > 0 && extractSeason(text(items[0], "name"), text(items[0], "name_cn")) == 1 {
			eq, e := s.bangumiSequential(ctx, number(items[0], "id"))
			if e != nil {
				return nil, e
			}
			if !eq {
				return nil, errKeepOriginal
			}
		}
	}
	items, e := s.searchBangumi(ctx, title, text(raw, "first_air_date"))
	if e != nil || len(items) == 0 {
		return nil, e
	}
	return s.bangumiSeasonInfo(ctx, items[0])
}

type seasonHint struct {
	number, count int
	date          string
	continuation  bool
}

func normalizeHint(title string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsPunct(r) || unicode.IsSymbol(r) || unicode.IsSpace(r) {
			return -1
		}
		if r >= '０' && r <= '９' {
			return '0' + r - '０'
		}
		return unicode.ToLower(r)
	}, title)
}
func parseHint(name string) (string, int, bool) {
	base := name
	continued := false
	if p := hintContinuation.FindStringIndex(base); p != nil {
		base = base[:p[0]]
		continued = true
	}
	n := 0
	if m := hintSeason.FindStringSubmatch(base); m != nil {
		base = strings.TrimSuffix(base, m[0])
		for _, d := range m[1:] {
			if d != "" {
				n = numberConverter(d)
				break
			}
		}
	}
	return base, n, continued
}
func bangumiHint(item map[string]any, base string) (seasonHint, bool) {
	if !strings.EqualFold(text(item, "platform"), "TV") || (item["type"] != nil && number(item, "type") != 2) {
		return seasonHint{}, false
	}
	name := normalizeHint(text(item, "name"))
	if !strings.HasPrefix(name, base) {
		return seasonHint{}, false
	}
	rest, n, part := parseHint(name[len(base):])
	if rest != "" {
		return seasonHint{}, false
	}
	cn := normalizeHint(text(item, "name_cn"))
	if hintExcluded.MatchString(cn) {
		return seasonHint{}, false
	}
	cnBase, cnN, cnPart := parseHint(cn)
	if hintSeason.MatchString(cnBase) || (n != 0 && cnN != 0 && n != cnN) {
		return seasonHint{}, false
	}
	n = max(n, cnN)
	if n == 0 && !part && !cnPart {
		return seasonHint{}, false
	}
	count, estimated := episodeCount(item)
	if estimated {
		count = 0
	}
	return seasonHint{number: n, count: count, date: text(item, "date"), continuation: part || cnPart}, true
}
func (s *Service) bangumiHints(ctx context.Context, title, from, to string, cachedOnly bool) ([]seasonHint, error) {
	if title == "" || from == "" || to == "" {
		return nil, nil
	}
	if s.cfg.BangumiUseProxy {
		ref, e := s.bangumiBridge(ctx, title, cachedOnly)
		if e != nil || ref == nil {
			return nil, e
		}
		out := make([]seasonHint, 0, len(ref.subjects))
		byDate := make(map[string]seasonHint)
		base := normalizeHint(title)
		for _, item := range ref.subjects {
			h, ok := bangumiHint(item, base)
			if !ok || h.date < from || h.date > to {
				continue
			}
			if previous, exists := byDate[h.date]; exists && previous != h {
				byDate[h.date] = seasonHint{}
				continue
			}
			byDate[h.date] = h
		}
		for _, h := range byDate {
			if h.date != "" {
				out = append(out, h)
			}
		}
		sort.Slice(out, func(i, j int) bool { return out[i].date < out[j].date })
		return out, nil
	}
	if cachedOnly {
		return nil, nil
	}
	start, e := time.Parse(time.DateOnly, from)
	if e != nil {
		return nil, e
	}
	end, e := time.Parse(time.DateOnly, to)
	if e != nil {
		return nil, e
	}
	start = start.AddDate(0, 0, -10)
	end = end.AddDate(0, 0, 10)
	items, _, e := s.searchSubjects(ctx, title, start, end)
	if e != nil {
		return nil, e
	}
	byDate := make(map[string]seasonHint)
	base := normalizeHint(title)
	for _, item := range items {
		hint, ok := bangumiHint(item, base)
		if !ok {
			continue
		}
		date, e := time.Parse(time.DateOnly, hint.date)
		if e != nil || date.Before(start) || date.After(end) {
			continue
		}
		if prev, exists := byDate[hint.date]; exists && prev != hint {
			byDate[hint.date] = seasonHint{}
			continue
		}
		byDate[hint.date] = hint
	}
	out := make([]seasonHint, 0, len(byDate))
	for _, hint := range byDate {
		if hint.date != "" {
			out = append(out, hint)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].date < out[j].date })
	return out, nil
}
