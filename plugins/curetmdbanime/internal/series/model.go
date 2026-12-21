// SPDX-License-Identifier: AGPL-3.0-only
// Adapted from wikrin/CureTMDbAnime internal/model and internal/processor.
// Upstream: https://github.com/wikrin/CureTMDbAnime . See LICENSE.
package series

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/4Nest/moviepilot-neo-go-plugins/plugins/curetmdbanime/internal/correction"
)

const maxSeasons = 1000
const maxEpisodes = 100000

type episodeMap struct {
	order, season, episode, id int
	kind                       string
}
type includeEntry struct {
	order, count        int
	season, episode, id *int
	kind                string
}
type seasonEntry struct {
	number, count int
	name          *string
	estimated     bool
	firstDate     string
	firstEpisode  bool
	includes      []includeEntry
	episodes      []map[string]any
}
type reference struct {
	name     *string
	seasons  []*seasonEntry
	source   string
	subjects []map[string]any
}
type logicSeason struct {
	number                       int
	name, date, poster, overview string
	vote                         any
	mapping                      map[int]episodeMap
}
type result struct {
	show       *correction.Show
	raw        map[string]any
	logic      []*logicSeason
	sources    map[source]map[string]any
	generation uint64
	warnings   []string
	boundary   *boundaryHistory
}
type source struct {
	id, season int
	kind       string
}

func integer(v any) (int, bool) {
	switch x := v.(type) {
	case int:
		return x, true
	case int64:
		return int(x), int64(int(x)) == x
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) || math.Trunc(x) != x || x >= float64(int(^uint(0)>>1)) || x < float64(-int(^uint(0)>>1)-1) {
			return 0, false
		}
		return int(x), true
	case json.Number:
		n, e := strconv.Atoi(string(x))
		return n, e == nil
	case string:
		n, e := strconv.Atoi(x)
		return n, e == nil
	case *int:
		if x != nil {
			return *x, true
		}
	}
	return 0, false
}
func nonzeroNumber(value any) bool {
	switch v := value.(type) {
	case float64:
		return v != 0
	case int:
		return v != 0
	case json.Number:
		n, e := strconv.ParseFloat(string(v), 64)
		return e == nil && n != 0
	}
	return false
}
func number(m map[string]any, k string) int {
	n, ok := integer(m[k])
	if !ok {
		return -1
	}
	return n
}
func text(m map[string]any, k string) string { s, _ := m[k].(string); return s }
func optionalInt(m map[string]any, k string) (*int, error) {
	v, ok := m[k]
	if !ok || v == nil {
		return nil, nil
	}
	n, ok := integer(v)
	if !ok {
		return nil, fmt.Errorf("%s must be an integer", k)
	}
	return &n, nil
}
func optionalText(m map[string]any, k string) (*string, error) {
	v, ok := m[k]
	if !ok || v == nil {
		return nil, nil
	}
	s, ok := v.(string)
	if !ok {
		return nil, fmt.Errorf("%s must be a string", k)
	}
	return &s, nil
}
func maps(v any) ([]map[string]any, error) {
	switch x := v.(type) {
	case []map[string]any:
		return x, nil
	case []any:
		out := make([]map[string]any, len(x))
		for i, v := range x {
			m, ok := v.(map[string]any)
			if !ok || m == nil {
				return nil, fmt.Errorf("item %d must be an object", i)
			}
			out[i] = m
		}
		return out, nil
	default:
		return nil, fmt.Errorf("expected an array of objects, got %T", v)
	}
}
func cloneMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = cloneValue(v)
	}
	return out
}
func cloneValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		return cloneMap(x)
	case []any:
		y := make([]any, len(x))
		for i, v := range x {
			y[i] = cloneValue(v)
		}
		return y
	case []map[string]any:
		y := make([]map[string]any, len(x))
		for i, v := range x {
			y[i] = cloneMap(v)
		}
		return y
	case []string:
		return append([]string(nil), x...)
	default:
		return v
	}
}
func episodeDate(ep map[string]any) string {
	s := text(ep, "air_date")
	if _, e := time.Parse(time.DateOnly, s); e != nil {
		return ""
	}
	return s
}
func point(ep map[string]any) correction.Point {
	return correction.Point{Season: number(ep, "season_number"), Episode: number(ep, "episode_number")}
}
func animation(raw map[string]any) bool {
	genres, e := maps(raw["genres"])
	if e != nil {
		return false
	}
	for _, genre := range genres {
		if number(genre, "id") == 16 {
			return true
		}
	}
	return false
}

// Splitting admission is intentionally narrower than resource-correction admission.
func anime(raw map[string]any) bool {
	if !animation(raw) {
		return false
	}
	switch countries := raw["origin_country"].(type) {
	case []string:
		for _, c := range countries {
			if c == "JP" {
				return true
			}
		}
	case []any:
		for _, c := range countries {
			if c == "JP" {
				return true
			}
		}
	}
	return false
}
func parseReference(raw map[string]any, kind string) (*reference, error) {
	name, e := optionalText(raw, "name")
	if e != nil {
		return nil, e
	}
	list, e := maps(raw["seasons"])
	if e != nil {
		return nil, fmt.Errorf("seasons: %w", e)
	}
	if len(list) > maxSeasons {
		return nil, fmt.Errorf("too many reference seasons")
	}
	ref := &reference{name: name, source: kind, seasons: make([]*seasonEntry, 0, len(list))}
	seen := make(map[int]bool)
	total := 0
	for _, s := range list {
		n, ok := integer(s["season_number"])
		if !ok || n < 0 || n > maxSeasons || seen[n] {
			return nil, fmt.Errorf("invalid or duplicate reference season")
		}
		if kind == "tvdb" && n == 0 {
			// Host TVDB references include official specials as season 0.
			// Upstream TVDB season splitting ignores them; virtual specials
			// must stay on the original TMDB season and never consume
			// regular episode slots from the split timeline.
			continue
		}
		seen[n] = true
		count := 0
		if v, exists := s["episode_count"]; exists {
			var ok bool
			count, ok = integer(v)
			if !ok || count < 0 || count > maxEpisodes {
				return nil, fmt.Errorf("invalid episode_count")
			}
		}
		sn, e := optionalText(s, "name")
		if e != nil {
			return nil, e
		}
		entry := &seasonEntry{number: n, count: count, name: sn, firstDate: text(s, "air_date")}
		if v, exists := s["episodes"]; exists && v != nil {
			entry.episodes, e = maps(v)
			if e != nil {
				return nil, e
			}
			if len(entry.episodes) > maxEpisodes {
				return nil, fmt.Errorf("too many reference episodes")
			}
			for _, ep := range entry.episodes {
				num := number(ep, "episode_number")
				if num > entry.count {
					entry.count = num
				}
				if num == 1 {
					entry.firstEpisode = true
					entry.firstDate = text(ep, "air_date")
				}
			}
		}
		if v, ok := s["has_first_episode"].(bool); ok {
			entry.firstEpisode = v
		}
		if d := text(s, "first_air_date"); d != "" {
			entry.firstDate = d
		}
		if v, exists := s["include"]; exists && v != nil {
			includes, e := maps(v)
			if e != nil {
				return nil, e
			}
			for _, m := range includes {
				order, ok := integer(m["order"])
				if !ok || order < 1 || order > maxEpisodes {
					return nil, fmt.Errorf("invalid include order")
				}
				count := 1
				if v, exists := m["count"]; exists {
					count, ok = integer(v)
					if !ok || count < 0 || count > maxEpisodes {
						return nil, fmt.Errorf("invalid include count")
					}
					if count == 0 {
						count = 1
					}
				}
				season, e := optionalInt(m, "season_number")
				if e != nil {
					return nil, e
				}
				ep, e := optionalInt(m, "episode_number")
				if e != nil {
					return nil, e
				}
				id, e := optionalInt(m, "tmdbid")
				if e != nil {
					return nil, e
				}
				typ := text(m, "type")
				if typ == "" {
					typ = "tv"
					if season == nil && ep == nil && id != nil {
						typ = "movie"
					}
				}
				if typ != "tv" && typ != "movie" {
					return nil, fmt.Errorf("unsupported include type %q", typ)
				}
				if typ == "tv" && (season == nil || ep == nil || *season < 0 || *ep < 1) {
					return nil, fmt.Errorf("TV include requires original season and episode")
				}
				if typ == "movie" && (id == nil || *id <= 0) {
					return nil, fmt.Errorf("movie include requires tmdbid")
				}
				if id != nil && *id <= 0 {
					return nil, fmt.Errorf("invalid include tmdbid")
				}
				if order+count > maxEpisodes {
					return nil, fmt.Errorf("include exceeds episode limit")
				}
				entry.includes = append(entry.includes, includeEntry{order: order, count: count, season: season, episode: ep, id: id, kind: typ})
			}
		}
		total += entry.count + len(entry.episodes)
		for _, inc := range entry.includes {
			total += inc.count
		}
		if total > maxEpisodes {
			return nil, fmt.Errorf("reference exceeds episode limit")
		}
		ref.seasons = append(ref.seasons, entry)
	}
	sort.Slice(ref.seasons, func(i, j int) bool { return ref.seasons[i].number < ref.seasons[j].number })
	return ref, nil
}
func (s *seasonEntry) mapping(id int) map[int]episodeMap {
	out := make(map[int]episodeMap)
	for _, inc := range s.includes {
		for i := range inc.count {
			ep := i
			if inc.episode != nil {
				ep += *inc.episode
			}
			sn := -1
			if inc.season != nil {
				sn = *inc.season
			}
			sourceID := id
			if inc.id != nil {
				sourceID = *inc.id
			}
			if inc.kind == "movie" && ep <= 0 {
				ep = sourceID
			}
			out[inc.order+i] = episodeMap{order: inc.order + i, season: sn, episode: ep, id: sourceID, kind: inc.kind}
		}
	}
	return out
}
func (s *seasonEntry) missing(mapping map[int]episodeMap) []int {
	out := make([]int, 0, s.count)
	extra := 0
	for n := range mapping {
		if n < 1 || n > s.count {
			extra++
		}
	}
	for i := 1; i <= s.count; i++ {
		if _, ok := mapping[i]; !ok {
			out = append(out, i)
		}
	}
	if extra >= len(out) {
		return nil
	}
	return out[:len(out)-extra]
}
func seasonName(s *seasonEntry) string {
	if s.name != nil {
		return *s.name
	}
	return fmt.Sprintf("第 %d 季", s.number)
}
func rawSeasons(raw map[string]any) ([]map[string]any, error) {
	if raw["seasons"] == nil {
		return nil, nil
	}
	return maps(raw["seasons"])
}
func validSeasons(raw map[string]any) []map[string]any {
	list, _ := rawSeasons(raw)
	valid := make([]map[string]any, 0, len(list))
	for _, s := range list {
		if number(s, "season_number") > 0 && number(s, "episode_count") > 0 && strings.TrimSpace(text(s, "air_date")) != "" {
			valid = append(valid, s)
		}
	}
	sort.Slice(valid, func(i, j int) bool { return number(valid[i], "season_number") < number(valid[j], "season_number") })
	prev := ""
	out := valid[:0]
	for _, s := range valid {
		d := strings.TrimSpace(text(s, "air_date"))
		if prev != "" && d <= prev {
			continue
		}
		out = append(out, s)
		prev = d
	}
	return out
}
func correctionSeason(raw map[string]any) correction.Season {
	s := correction.Season{SeasonNumber: number(raw, "season_number"), EpisodeCount: max(0, number(raw, "episode_count")), Name: text(raw, "name"), AirDate: text(raw, "air_date")}
	eps, _ := maps(raw["episodes"])
	for _, ep := range eps {
		s.Episodes = append(s.Episodes, correction.Episode{ID: max(0, number(ep, "id")), SeasonNumber: s.SeasonNumber, EpisodeNumber: number(ep, "episode_number"), AirDate: text(ep, "air_date"), Name: text(ep, "name"), EpisodeType: text(ep, "episode_type")})
	}
	return s
}
