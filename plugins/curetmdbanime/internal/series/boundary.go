// SPDX-License-Identifier: AGPL-3.0-only
// Adapted from wikrin/CureTMDbAnime internal/processor/{boundary,cadence,supplement}.go.
package series

import (
	"context"
	"crypto/sha256"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/4Nest/moviepilot-neo-go-plugins/plugins/curetmdbanime/internal/correction"
)

const boundaryTTL = 7 * 24 * time.Hour

type cadence struct {
	dated, missing     int
	median, continuity float64
	gaps               []int
}

func (c cadence) longGap(days int) bool { return c.median > 0 && float64(days) > max(28, 4*c.median) }
func analyzeCadence(episodes []map[string]any) cadence {
	c := cadence{gaps: make([]int, len(episodes))}
	var last time.Time
	var sorted []int
	for i, ep := range episodes {
		d, e := time.Parse(time.DateOnly, text(ep, "air_date"))
		if e != nil {
			c.missing++
			last = time.Time{}
			continue
		}
		c.dated++
		if !last.IsZero() {
			days := int(d.Sub(last).Hours() / 24)
			if days > 0 {
				c.gaps[i] = days
				sorted = append(sorted, days)
			}
		}
		last = d
	}
	if len(sorted) == 0 {
		return c
	}
	sort.Ints(sorted)
	middle := len(sorted) / 2
	c.median = float64(sorted[middle])
	if len(sorted)%2 == 0 {
		c.median = float64(sorted[middle-1]+sorted[middle]) / 2
	}
	regular := 0
	for _, gap := range sorted {
		if !c.longGap(gap) && float64(gap) >= .5*c.median && float64(gap) <= 1.5*c.median {
			regular++
		}
	}
	c.continuity = float64(regular) / float64(len(sorted))
	return c
}

type seasonTimeline struct {
	episodes          []map[string]any
	cadence           cadence
	start, lastSeason int
	excluded          map[correction.Point]bool
	priorStarts       []int
}
type seasonCut struct {
	index                  int
	source                 string
	sourceSeason, expected int
	expires                time.Time
}
type boundaryRecord struct {
	point                  correction.Point
	id                     int
	date, source           string
	sourceSeason, expected int
	expires                time.Time
}
type boundaryHistory struct {
	signature        [32]byte
	expires, checked time.Time
	starts           []boundaryRecord
}

func (t *seasonTimeline) originalStart(i int) bool {
	if i == 0 {
		return false
	}
	a, b := point(t.episodes[i-1]), point(t.episodes[i])
	return b.Season > a.Season && b.Episode == 1
}
func (t *seasonTimeline) matchDate(date string, offset int) int {
	d, e := time.Parse(time.DateOnly, date)
	if e != nil {
		return -1
	}
	if offset >= 0 && offset < len(t.episodes) && text(t.episodes[offset], "air_date") == date {
		return offset
	}
	from, to := d.AddDate(0, 0, -1).Format(time.DateOnly), d.AddDate(0, 0, 1).Format(time.DateOnly)
	first := sort.Search(len(t.episodes), func(i int) bool { d := episodeDate(t.episodes[i]); return d == "" || d >= from })
	if first == len(t.episodes) {
		return -1
	}
	if d := episodeDate(t.episodes[first]); d == "" || d > to {
		return -1
	}
	if first+1 < len(t.episodes) {
		if d := episodeDate(t.episodes[first+1]); d != "" && d <= to {
			return -1
		}
	}
	return first
}
func (t *seasonTimeline) tvdbCuts(ref *reference) []seasonCut {
	var out []seasonCut
	offset, previous := 0, 0
	aligned := true
	for _, season := range ref.seasons {
		n, count := season.number, season.count
		if n != previous+1 {
			aligned = false
		}
		previous = n
		i := -1
		if season.firstEpisode && n > 1 {
			if season.firstDate != "" {
				pos := -1
				if aligned {
					pos = offset
				}
				i = t.matchDate(season.firstDate, pos)
				if i >= t.start && (!aligned || i != offset) && n != t.lastSeason+len(out)+1 && !t.originalStart(i) && !t.cadence.longGap(t.cadence.gaps[i]) {
					i = -1
				}
			} else if aligned && offset < len(t.episodes) && (offset == t.start || len(out) > 0 || t.originalStart(offset)) {
				i = offset
			}
		}
		if i >= t.start && i > 0 && !t.excluded[point(t.episodes[i])] {
			if len(out) > 0 && i <= out[len(out)-1].index {
				break
			}
			out = append(out, seasonCut{index: i, source: "tvdb", sourceSeason: n, expected: count})
		}
		if i >= 0 {
			offset = i
			aligned = true
		} else if n > 1 && season.firstDate != "" {
			aligned = false
		}
		aligned = aligned && season.firstEpisode && count > 0 && !season.estimated
		offset += count
	}
	return out
}
func (t *seasonTimeline) bangumiCuts(hints []seasonHint) ([]seasonCut, map[int]bool) {
	var out []seasonCut
	continued := make(map[int]bool)
	positions := make(map[int]seasonHint)
	for _, h := range hints {
		i := t.matchDate(h.date, -1)
		if i < t.start || i <= 0 || t.excluded[point(t.episodes[i])] {
			continue
		}
		if h.continuation || h.number == t.lastSeason {
			continued[i] = true
			continue
		}
		positions[i] = h
	}
	for i := t.start; i < len(t.episodes); i++ {
		if h, ok := positions[i]; ok && !continued[i] {
			if h.number == t.lastSeason+len(out) {
				continued[i] = true
			}
			if h.number == t.lastSeason+len(out)+1 {
				out = append(out, seasonCut{index: i, source: "bangumi", sourceSeason: h.number, expected: h.count})
			}
		}
	}
	return out, continued
}
func extendCuts(cuts, extra []seasonCut, continued map[int]bool) []seasonCut {
	for _, cut := range extra {
		if continued[cut.index] {
			continue
		}
		if len(cuts) > 0 {
			last := cuts[len(cuts)-1]
			if cut.index < last.index+max(1, last.expected) {
				continue
			}
		}
		cuts = append(cuts, cut)
	}
	return cuts
}
func (c seasonCut) precedes(next seasonCut) bool {
	return c.index+max(1, c.expected) <= next.index && (c.source != next.source || c.sourceSeason < next.sourceSeason)
}
func mergeBoundaries(previous, fresh []seasonCut, continued map[int]bool) []seasonCut {
	if len(previous) == 0 {
		return fresh
	}
	if len(fresh) == 0 {
		out := make([]seasonCut, 0, len(previous))
		for _, old := range previous {
			if !continued[old.index] {
				out = append(out, old)
			}
		}
		return out
	}
	out := make([]seasonCut, 0, len(previous)+len(fresh))
	i := 0
	for _, old := range previous {
		if continued[old.index] {
			continue
		}
		for i < len(fresh) && fresh[i].index <= old.index {
			out = append(out, fresh[i])
			i++
		}
		if i > 0 && !fresh[i-1].precedes(old) || i < len(fresh) && !old.precedes(fresh[i]) {
			continue
		}
		out = append(out, old)
	}
	return append(out, fresh[i:]...)
}
func (t *seasonTimeline) strongHiatus(i int, ref *reference) bool {
	c := t.cadence
	if ref.source != "curetmdb" || i == 0 || c.missing > 0 || c.dated < 5 || c.continuity < .5 || !c.longGap(c.gaps[i]) || c.gaps[i] < 180 {
		return false
	}
	gap := c.gaps[i]
	a, b := point(t.episodes[i-1]), point(t.episodes[i])
	if a.Season != b.Season || a.Episode+1 != b.Episode || t.excluded[a] {
		return false
	}
	if i+1 < len(t.episodes) && c.gaps[i+1] == 0 {
		return false
	}
	if i+2 < len(t.episodes) {
		for _, days := range c.gaps[i+1 : i+3] {
			if float64(days) < .5*c.median || float64(days) > 1.5*c.median {
				return false
			}
		}
	}
	kind := text(t.episodes[i-1], "episode_type")
	if kind == "mid_season_finale" || kind == "mid-season finale" {
		return false
	}
	supported := kind == "finale" || kind == "season_finale"
	for j, days := range c.gaps[:i] {
		if !c.longGap(days) {
			continue
		}
		prior := false
		for _, start := range t.priorStarts {
			if start == j {
				prior = true
				break
			}
		}
		if prior {
			if days >= 90 && gap*2 >= days {
				supported = true
			}
		} else if days*2 >= gap {
			return false
		}
	}
	return supported
}
func (t *seasonTimeline) localCuts(ref *reference, cuts []seasonCut, continued map[int]bool) []seasonCut {
	from := t.start
	if len(cuts) > 0 {
		last := cuts[len(cuts)-1]
		from = last.index + max(1, last.expected)
	}
	for i := from; i < len(t.episodes); i++ {
		if continued[i] || t.excluded[point(t.episodes[i])] {
			continue
		}
		if t.originalStart(i) {
			cuts = append(cuts, seasonCut{index: i, source: "tmdb"})
		} else if len(cuts) == 0 && t.strongHiatus(i, ref) {
			cuts = append(cuts, seasonCut{index: i, source: "cadence"})
		}
	}
	return cuts
}
func (t *seasonTimeline) needsLookup(cuts []seasonCut) bool {
	from := t.start
	if len(cuts) > 0 {
		last := cuts[len(cuts)-1]
		from = last.index + max(1, last.expected)
	}
	remaining := 0
	for i := from; i < len(t.episodes); i++ {
		if t.excluded[point(t.episodes[i])] {
			continue
		}
		remaining++
		if remaining >= 6 || t.originalStart(i) || t.cadence.longGap(t.cadence.gaps[i]) {
			return true
		}
	}
	return false
}
func (t *seasonTimeline) dateRange() (string, string) {
	first := episodeDate(t.episodes[t.start])
	if first == "" {
		return "", ""
	}
	end := sort.Search(len(t.episodes)-t.start, func(i int) bool { return episodeDate(t.episodes[t.start+i]) == "" })
	return first, episodeDate(t.episodes[t.start+end-1])
}
func signature(ref *reference, raw map[string]any, priority []string) [32]byte {
	var b strings.Builder
	fmt.Fprintf(&b, "%s|%v|%v|%s", ref.source, priority, raw["external_ids"], text(raw, "original_name"))
	if ref.name != nil {
		b.WriteString(*ref.name)
	}
	for _, season := range ref.seasons {
		fmt.Fprintf(&b, "|%d:%d:%t:%s:%s", season.number, season.count, season.estimated, seasonName(season), season.firstDate)
		for _, inc := range season.includes {
			sn, ep, id := -1, -1, -1
			if inc.season != nil {
				sn = *inc.season
			}
			if inc.episode != nil {
				ep = *inc.episode
			}
			if inc.id != nil {
				id = *inc.id
			}
			fmt.Fprintf(&b, "|%d:%d:%d:%d:%d:%s", inc.order, inc.count, sn, ep, id, inc.kind)
		}
	}
	return sha256.Sum256([]byte(b.String()))
}
func (t *seasonTimeline) history(sig [32]byte, cuts []seasonCut) boundaryHistory {
	h := boundaryHistory{signature: sig, checked: time.Now()}
	for _, cut := range cuts {
		expires := cut.expires
		if expires.IsZero() {
			expires = time.Now().Add(boundaryTTL)
		}
		if expires.After(h.expires) {
			h.expires = expires
		}
		ep := t.episodes[cut.index]
		h.starts = append(h.starts, boundaryRecord{point: point(ep), id: number(ep, "id"), date: episodeDate(ep), source: cut.source, sourceSeason: cut.sourceSeason, expected: cut.expected, expires: expires})
	}
	return h
}
func (s *Service) loadBoundaries(id int, sig [32]byte, t *seasonTimeline) ([]seasonCut, time.Time) {
	s.mu.Lock()
	h := s.boundaries[id]
	s.mu.Unlock()
	if h.signature != sig || !time.Now().Before(h.expires) {
		return nil, time.Time{}
	}
	var out []seasonCut
	next := t.start
	for _, rec := range h.starts {
		if !time.Now().Before(rec.expires) {
			continue
		}
		found := -1
		for i := next; i < len(t.episodes); i++ {
			if point(t.episodes[i]) == rec.point {
				found = i
				break
			}
		}
		if found < 0 {
			break
		}
		ep := t.episodes[found]
		if t.excluded[rec.point] || number(ep, "id") != rec.id || episodeDate(ep) != rec.date {
			break
		}
		out = append(out, seasonCut{index: found, source: rec.source, sourceSeason: rec.sourceSeason, expected: rec.expected, expires: rec.expires})
		next = found + 1
	}
	return out, h.checked
}
func (s *Service) supplement(ctx context.Context, raw map[string]any, primary *reference, t *seasonTimeline) ([]seasonCut, []string, *boundaryHistory, error) {
	if !anime(raw) {
		return t.localCuts(primary, nil, nil), nil, nil, nil
	}
	id := number(raw, "id")
	sig := signature(primary, raw, s.priority)
	previous, checked := s.loadBoundaries(id, sig, t)
	if len(previous) > 0 && time.Since(checked) < 24*time.Hour && !t.needsLookup(previous) {
		return t.localCuts(primary, previous, nil), nil, nil, nil
	}
	from, to := t.dateRange()
	ext, _ := raw["external_ids"].(map[string]any)
	tvdbID := number(ext, "tvdb_id")
	budget, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	var cuts []seasonCut
	var warnings []string
	var continued map[int]bool
	tried := make(map[string]bool)
	for _, cachedOnly := range []bool{true, false} {
		for _, kind := range s.priority {
			if kind == primary.source || tried[kind] {
				continue
			}
			if !cachedOnly && !t.needsLookup(cuts) {
				break
			}
			var extra []seasonCut
			var e error
			switch kind {
			case "tvdb":
				if tvdbID <= 0 {
					continue
				}
				ref, err := s.tvdb(budget, tvdbID, cachedOnly)
				e = err
				if ref != nil {
					tried[kind] = true
					extra = t.tvdbCuts(ref)
				}
			case "bangumi":
				hints, err := s.bangumiHints(budget, text(raw, "original_name"), from, to, cachedOnly)
				e = err
				if hints != nil {
					tried[kind] = true
					extra, continued = t.bangumiCuts(hints)
				}
			}
			if e != nil {
				warnings = append(warnings, fmt.Sprintf("supplement %s: %v", kind, e))
				if ctx.Err() != nil {
					return nil, warnings, nil, ctx.Err()
				}
				continue
			}
			cuts = extendCuts(cuts, extra, continued)
		}
	}
	cuts = mergeBoundaries(previous, cuts, continued)
	var history *boundaryHistory
	if len(cuts) > 0 || len(previous) > 0 {
		value := t.history(sig, cuts)
		history = &value
	}
	return t.localCuts(primary, cuts, continued), warnings, history, nil
}
