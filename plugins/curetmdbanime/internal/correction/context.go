// SPDX-License-Identifier: GPL-3.0-only
// Derived from wikrin/MoviePilot-Plugins, CTMDbA 3.1.4 models.py and engine.py.
package correction

import (
	"sort"
	"strings"
	"time"
)

type productionCycle struct {
	id, season, startAbsolute, endAbsolute int
	points                                 []Point
	reason                                 string
	startDate, endDate                     *time.Time
}

func (c *productionCycle) containsDate(d *time.Time) bool {
	return d != nil && c.startDate != nil && c.endDate != nil && !d.Before(*c.startDate) && !d.After(*c.endDate)
}

type showContext struct {
	seasonEpisodes                 map[int][]int
	seasons                        map[int]*Season
	pointToAbsolute                map[Point]int
	absoluteToPoint                []Point // one-based; index zero is not an episode
	cycles                         []productionCycle
	mapping                        map[Point]Point
	latestSeason, latestMaxEpisode int
	lastAirDate                    *time.Time
	nextAirDate                    *time.Time
	countFinalized                 bool
}

// Dates are civil dates, not instants: an offset must not move a release to another day.
func parseDate(raw string) *time.Time {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02", "2006-01-02 15:04:05", "2006-01-02 15:04:05.999999999", "2006-01-02T15:04:05", "2006-01-02T15:04:05.999999999", "2006-01-02 15:04:05Z07:00"} {
		if t, err := time.Parse(layout, raw); err == nil {
			y, m, d := t.Date()
			v := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
			return &v
		}
	}
	return nil
}

func dateString(d *time.Time) string {
	if d == nil {
		return "未知"
	}
	return d.Format("2006-01-02")
}

func buildShowContext(show *Show, gapDays, originalSeason int) *showContext {
	ctx := &showContext{
		seasonEpisodes: make(map[int][]int), seasons: make(map[int]*Season),
		pointToAbsolute: make(map[Point]int), absoluteToPoint: []Point{{}},
		mapping: show.Mapping,
	}
	seasons := show.Seasons
	if len(seasons) == 0 {
		seasons = show.OriginalSeasons
	}
	for i := range seasons {
		s := &seasons[i]
		if s.SeasonNumber < 1 {
			continue
		} // specials never enter the absolute sequence
		ctx.seasons[s.SeasonNumber] = s
		seen := make(map[int]bool, len(s.Episodes))
		for _, e := range s.Episodes {
			if e.EpisodeNumber > 0 {
				seen[e.EpisodeNumber] = true
			}
		}
		// A season count is authoritative numbering metadata, not fabricated episode content.
		// Explicit episode lists take precedence, including any holes they contain.
		if len(s.Episodes) == 0 {
			for n := 1; n <= s.EpisodeCount; n++ {
				seen[n] = true
			}
		}
		numbers := make([]int, 0, len(seen))
		for n := range seen {
			numbers = append(numbers, n)
		}
		sort.Ints(numbers)
		ctx.seasonEpisodes[s.SeasonNumber] = numbers
	}
	order := make([]int, 0, len(ctx.seasonEpisodes))
	for n := range ctx.seasonEpisodes {
		order = append(order, n)
	}
	sort.Ints(order)
	for _, n := range order {
		for _, e := range ctx.seasonEpisodes[n] {
			p := Point{n, e}
			ctx.pointToAbsolute[p] = len(ctx.absoluteToPoint)
			ctx.absoluteToPoint = append(ctx.absoluteToPoint, p)
		}
		ctx.latestSeason = n
		ctx.latestMaxEpisode = 0
		if episodes := ctx.seasonEpisodes[n]; len(episodes) > 0 {
			ctx.latestMaxEpisode = episodes[len(episodes)-1]
		}
	}
	if d := parseDate(show.LastAirDate); d != nil {
		ctx.lastAirDate = d
	}
	if show.LastEpisodeToAir != nil {
		if d := parseDate(show.LastEpisodeToAir.AirDate); d != nil {
			ctx.lastAirDate = d
		}
	}
	if show.NextEpisodeToAir != nil {
		ctx.nextAirDate = parseDate(show.NextEpisodeToAir.AirDate)
	}
	ctx.countFinalized = show.Status == "Ended" || show.Status == "Canceled"
	isFinale := func(e *Episode) bool { return e != nil && (e.EpisodeType == "finale" || e.EpisodeType == "mid_season") }
	if isFinale(show.NextEpisodeToAir) {
		ctx.countFinalized = true
	}
	if latest := ctx.seasons[ctx.latestSeason]; latest != nil {
		var last *Episode
		for i := range latest.Episodes {
			episode := &latest.Episodes[i]
			if last == nil || episode.EpisodeNumber > last.EpisodeNumber {
				last = episode
			}
		}
		if isFinale(last) {
			ctx.countFinalized = true
		}
	}
	_, originalSeasonExists := ctx.seasonEpisodes[originalSeason]
	for i, n := range order {
		s := ctx.seasons[n]
		numbers := ctx.seasonEpisodes[n]
		if len(numbers) == 0 {
			continue
		}
		points := make([]Point, len(numbers))
		for j, e := range numbers {
			points[j] = Point{n, e}
		}
		start := parseDate(s.AirDate)
		end := ctx.nextAirDate
		if end == nil {
			end = ctx.lastAirDate
		}
		if end == nil {
			end = start
		}
		if i+1 < len(order) {
			nextStart := parseDate(ctx.seasons[order[i+1]].AirDate)
			if nextStart != nil && (start == nil || nextStart.After(*start)) {
				v := nextStart.AddDate(0, 0, -1)
				end = &v
			}
		}
		// Upstream only infers intra-season production gaps when the parsed season
		// is absent. Episode dates remain available for lazy window validation.
		var cycleEpisodes []Episode
		if !originalSeasonExists {
			cycleEpisodes = s.Episodes
		}
		ctx.cycles = append(ctx.cycles, buildSeasonCycles(n, points, ctx.pointToAbsolute, cycleEpisodes, gapDays, start, end)...)
	}
	for i := range ctx.cycles {
		ctx.cycles[i].id = i + 1
	}
	return ctx
}

func buildSeasonCycles(season int, points []Point, absolute map[Point]int, episodes []Episode, gapDays int, fallbackStart, fallbackEnd *time.Time) []productionCycle {
	if len(points) == 0 {
		return nil
	}
	dates := make(map[int]*time.Time)
	for _, e := range episodes {
		if d := parseDate(e.AirDate); e.EpisodeNumber > 0 && d != nil {
			dates[e.EpisodeNumber] = d
		}
	}
	groups := [][]Point{points[:0]}
	start := 0
	for i := 1; i < len(points); i++ {
		previous, current := dates[points[i-1].Episode], dates[points[i].Episode]
		if previous != nil && current != nil && int(current.Sub(*previous)/(24*time.Hour)) > gapDays {
			groups[len(groups)-1] = points[start:i]
			groups = append(groups, nil)
			start = i
		}
	}
	groups[len(groups)-1] = points[start:]
	hasDates := false
	for _, p := range points {
		if dates[p.Episode] != nil {
			hasDates = true
			break
		}
	}
	reason := "按 TMDB season 分段"
	var defaultStart, defaultEnd *time.Time
	if len(groups) == 1 && !hasDates {
		defaultStart, defaultEnd = fallbackStart, fallbackEnd
	} else {
		reason = "按逐集播出间隔 " + intString(gapDays) + " 天切分"
	}
	cycles := make([]productionCycle, 0, len(groups))
	for _, group := range groups {
		first, last := defaultStart, defaultEnd
		for _, p := range group {
			d := dates[p.Episode]
			if d == nil {
				continue
			}
			if first == nil || d.Before(*first) {
				first = d
			}
			if last == nil || d.After(*last) {
				last = d
			}
		}
		cycles = append(cycles, productionCycle{season: season, startAbsolute: absolute[group[0]], endAbsolute: absolute[group[len(group)-1]], points: group, reason: reason, startDate: first, endDate: last})
	}
	return cycles
}

func (c *showContext) contains(p Point) bool        { _, ok := c.pointToAbsolute[p]; return ok }
func (c *showContext) absolute(p Point) (int, bool) { n, ok := c.pointToAbsolute[p]; return n, ok }
func (c *showContext) point(n int) (Point, bool) {
	if n < 1 || n >= len(c.absoluteToPoint) {
		return Point{}, false
	}
	return c.absoluteToPoint[n], true
}
func (c *showContext) maxEpisode(season int) (int, bool) {
	e := c.seasonEpisodes[season]
	if len(e) == 0 {
		return 0, false
	}
	return e[len(e)-1], true
}
func (c *showContext) gracePoint(p Point, grace int) bool {
	return !c.countFinalized && c.latestMaxEpisode > 0 && p.Season == c.latestSeason && c.latestMaxEpisode < p.Episode && p.Episode-c.latestMaxEpisode <= grace
}
func (c *showContext) rangeLength(r Range) (int, bool) {
	b, bok := c.absolute(r.Begin)
	e, eok := c.absolute(r.End)
	if bok && eok {
		return e - b + 1, true
	}
	return r.plainLength()
}
func (c *showContext) contiguous(r Range) bool {
	b, bok := c.absolute(r.Begin)
	e, eok := c.absolute(r.End)
	return bok && eok && b <= e
}
func (c *showContext) cycleFor(r Range) *productionCycle {
	b, bok := c.absolute(r.Begin)
	e, eok := c.absolute(r.End)
	if !bok || !eok {
		return nil
	}
	for i := range c.cycles {
		if cycle := &c.cycles[i]; cycle.startAbsolute <= b && b <= e && e <= cycle.endAbsolute {
			return cycle
		}
	}
	return nil
}
func (c *showContext) latestCycle(d *time.Time) *productionCycle {
	if d == nil {
		return nil
	}
	var latest *productionCycle
	for i := range c.cycles {
		cycle := &c.cycles[i]
		if cycle.startDate == nil {
			continue
		}
		if !cycle.startDate.After(*d) && (latest == nil || !cycle.startDate.Before(*latest.startDate)) {
			latest = cycle
		}
	}
	return latest
}
func (c *showContext) cycleByDate(d *time.Time) (*productionCycle, bool) {
	if d == nil {
		return nil, false
	}
	for i := range c.cycles {
		if c.cycles[i].containsDate(d) {
			return &c.cycles[i], true
		}
	}
	return c.latestCycle(d), false
}
func (c *showContext) expand(r Range) []Point {
	b, bok := c.absolute(r.Begin)
	e, eok := c.absolute(r.End)
	if bok && eok && b <= e {
		return c.absoluteToPoint[b : e+1]
	}
	if !r.sameSeason() {
		return []Point{r.Begin, r.End}
	}
	length, _ := r.plainLength()
	if length < 1 || length > maxRangePoints {
		return nil
	}
	points := make([]Point, length)
	for i := range points {
		points[i] = Point{r.Begin.Season, r.Begin.Episode + i}
	}
	return points
}
func (c *showContext) contiguousWithGrace(r Range, grace int) bool {
	if c.contiguous(r) {
		return true
	}
	var first, last Point
	found := false
	for _, p := range c.expand(r) {
		if c.contains(p) {
			if !found {
				first, found = p, true
			}
			last = p
		} else if !c.gracePoint(p, grace) {
			return false
		}
	}
	return found && c.contiguous(Range{first, last})
}
