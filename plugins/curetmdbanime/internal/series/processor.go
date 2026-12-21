// SPDX-License-Identifier: AGPL-3.0-only
// Adapted from wikrin/CureTMDbAnime internal/processor/splitter.go.
package series

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"

	"github.com/4Nest/moviepilot-neo-go-plugins/plugins/curetmdbanime/internal/correction"
)

func (s *Service) selectReference(ctx context.Context, id int, raw map[string]any, cure *reference, sourceErr error) (*reference, error) {
	if cure != nil {
		return cure, nil
	}
	if !anime(raw) {
		return nil, nil
	}
	failures := []error{}
	if sourceErr != nil {
		failures = append(failures, sourceErr)
	}
	count := len(validSeasons(raw))
	if count <= 0 || count >= 3 {
		return nil, errors.Join(failures...)
	}
	for _, kind := range s.priority {
		var ref *reference
		var e error
		switch kind {
		case "tvdb":
			ext, _ := raw["external_ids"].(map[string]any)
			if tvdbID := number(ext, "tvdb_id"); tvdbID > 0 {
				ref, e = s.tvdb(ctx, tvdbID, false)
			}
		case "bangumi":
			ref, e = s.bangumi(ctx, raw)
		}
		if errors.Is(e, errKeepOriginal) {
			return nil, errors.Join(failures...)
		}
		if e != nil {
			if errors.Is(e, context.Canceled) || errors.Is(e, context.DeadlineExceeded) {
				return nil, e
			}
			failures = append(failures, e)
			continue
		}
		if ref != nil {
			return ref, nil
		}
	}
	return nil, errors.Join(failures...)
}
func needsCorrection(ref *reference, raw map[string]any) bool {
	originals, _ := rawSeasons(raw)
	if ref.source == "curetmdb" {
		if ref.name != nil && *ref.name != text(raw, "name") {
			return true
		}
		for _, entry := range ref.seasons {
			if len(entry.includes) > 0 {
				return true
			}
			if entry.name != nil {
				for _, original := range originals {
					if number(original, "season_number") == entry.number && text(original, "name") != *entry.name {
						return true
					}
				}
			}
		}
	}
	for _, entry := range ref.seasons {
		for _, original := range originals {
			if number(original, "season_number") == entry.number && number(original, "episode_count") > entry.count {
				return true
			}
		}
	}
	return false
}
func (s *Service) process(ctx context.Context, id int) (*result, error) {
	ctx = withRequestBudget(ctx)
	raw, e := s.provider.TV(ctx, id)
	if e != nil {
		return nil, providerError("TMDB TV", id, e)
	}
	if raw == nil {
		return nil, errors.New("TMDB TV returned no metadata")
	}
	raw = cloneMap(raw)
	summaries, e := rawSeasons(raw)
	if e != nil {
		return nil, e
	}
	if len(summaries) > maxSeasons {
		return nil, errors.New("too many upstream seasons")
	}
	show := &correction.Show{TMDBID: id, Name: text(raw, "name"), Anime: animation(raw), Mapping: make(map[correction.Point]correction.Point), Source: "tmdb", Status: text(raw, "status"), LastAirDate: text(raw, "last_air_date"), LastEpisodeToAir: rawEpisode(raw["last_episode_to_air"]), NextEpisodeToAir: rawEpisode(raw["next_episode_to_air"])}
	for _, summary := range summaries {
		show.OriginalSeasons = append(show.OriginalSeasons, correctionSeason(summary))
	}
	sort.Slice(show.OriginalSeasons, func(i, j int) bool {
		return show.OriginalSeasons[i].SeasonNumber < show.OriginalSeasons[j].SeasonNumber
	})
	s.mu.Lock()
	generation := s.generation
	s.mu.Unlock()
	r := &result{show: show, raw: raw, sources: make(map[source]map[string]any), generation: generation}
	sourceErr := s.ensureSource(ctx)
	s.mu.Lock()
	cure := s.source[id]
	r.generation = s.generation
	s.mu.Unlock()
	ref, e := s.selectReference(ctx, id, raw, cure, sourceErr)
	if e != nil {
		return nil, e
	}
	if ref == nil || !needsCorrection(ref, raw) {
		if show.Anime && s.cfg.NeedEpisodeDates {
			if e := s.hydrateOriginalEpisodes(ctx, id, r); e != nil {
				return nil, e
			}
		}
		show.Seasons = cloneSeasons(show.OriginalSeasons)
		return r, nil
	}
	if e := s.split(ctx, id, r, ref); e != nil {
		return nil, e
	}
	if r.boundary != nil {
		s.mu.Lock()
		if s.generation == r.generation {
			if len(r.boundary.starts) == 0 {
				delete(s.boundaries, id)
			} else {
				if len(s.boundaries) >= 512 {
					s.boundaries = make(map[int]boundaryHistory)
				}
				s.boundaries[id] = *r.boundary
			}
		}
		s.mu.Unlock()
	}
	return r, nil
}
func (s *Service) hydrateOriginalEpisodes(ctx context.Context, id int, r *result) error {
	keys := make([]source, 0, len(r.show.OriginalSeasons))
	for _, season := range r.show.OriginalSeasons {
		if season.SeasonNumber > 0 {
			keys = append(keys, source{id: id, season: season.SeasonNumber, kind: "tv"})
		}
	}
	sources, err := s.fetchSources(ctx, keys)
	if err != nil {
		return err
	}
	r.sources = sources
	for i, season := range r.show.OriginalSeasons {
		if data := sources[source{id: id, season: season.SeasonNumber, kind: "tv"}]; data != nil {
			actual := correctionSeason(data)
			actual.Name, actual.AirDate, actual.EpisodeCount = season.Name, season.AirDate, season.EpisodeCount
			r.show.OriginalSeasons[i] = actual
		}
	}
	return nil
}

func (s *Service) fetchSources(ctx context.Context, keys []source) (map[source]map[string]any, error) {
	out := make(map[source]map[string]any, len(keys))
	if len(keys) == 0 {
		return out, nil
	}
	if len(keys) > maxSeasons {
		return nil, errors.New("too many metadata sources")
	}
	jobs := make(chan source)
	var mu sync.Mutex
	var failures []error
	var wg sync.WaitGroup
	for range min(4, len(keys)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for key := range jobs {
				var raw map[string]any
				var e error
				if key.kind == "movie" {
					movie, ok := s.provider.(interface {
						Movie(context.Context, int) (map[string]any, error)
					})
					if !ok {
						e = errors.New("movie mapping requires the public host raw movie bridge")
					} else {
						raw, e = movie.Movie(ctx, key.id)
					}
				} else {
					raw, e = s.provider.Season(ctx, key.id, key.season)
				}
				if e == nil && raw == nil {
					e = errors.New("source returned no metadata")
				}
				if e == nil && key.kind == "tv" {
					eps, err := maps(raw["episodes"])
					if err != nil {
						e = fmt.Errorf("source episodes: %w", err)
					} else if len(eps) > maxEpisodes {
						e = errors.New("too many source episodes")
					}
				}
				mu.Lock()
				if e != nil {
					failures = append(failures, fmt.Errorf("%s %d season %d: %w", key.kind, key.id, key.season, e))
				} else {
					out[key] = cloneMap(raw)
				}
				mu.Unlock()
			}
		}()
	}
	for _, key := range keys {
		select {
		case jobs <- key:
		case <-ctx.Done():
			close(jobs)
			wg.Wait()
			return nil, ctx.Err()
		}
	}
	close(jobs)
	wg.Wait()
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	if e := errors.Join(failures...); e != nil {
		return nil, e
	}
	return out, nil
}
func (s *Service) split(ctx context.Context, id int, r *result, ref *reference) error {
	seasonSet := make(map[int]bool, len(r.show.OriginalSeasons))
	seasonNumbers := make([]int, 0, len(r.show.OriginalSeasons))
	for _, season := range r.show.OriginalSeasons {
		if season.SeasonNumber > 0 && !seasonSet[season.SeasonNumber] {
			seasonSet[season.SeasonNumber] = true
			seasonNumbers = append(seasonNumbers, season.SeasonNumber)
		}
	}
	if len(seasonNumbers) == 0 {
		maxSeason := number(r.raw, "number_of_seasons")
		if maxSeason > maxSeasons {
			return errors.New("too many upstream seasons")
		}
		for n := 1; n <= maxSeason; n++ {
			seasonNumbers = append(seasonNumbers, n)
		}
	}
	sort.Ints(seasonNumbers)
	if len(seasonNumbers) > maxSeasons {
		return errors.New("too many upstream seasons")
	}
	keys := make([]source, 0, len(seasonNumbers)+1)
	for _, n := range seasonNumbers {
		keys = append(keys, source{id: id, season: n, kind: "tv"})
	}
	special := false
	for _, entry := range ref.seasons {
		for _, inc := range entry.includes {
			if inc.kind == "tv" && inc.season != nil && *inc.season == 0 && (inc.id == nil || *inc.id == id) {
				special = true
			}
		}
	}
	if special {
		keys = append(keys, source{id: id, season: 0, kind: "tv"})
	}
	sources, e := s.fetchSources(ctx, keys)
	if e != nil {
		return e
	}
	r.sources = sources
	rawSeasons := make([]map[string]any, 0, len(seasonNumbers))
	for _, n := range seasonNumbers {
		season := sources[source{id: id, season: n, kind: "tv"}]
		season["season_number"] = n
		eps, _ := maps(season["episodes"])
		for _, ep := range eps {
			ep["season_number"] = n
		}
		rawSeasons = append(rawSeasons, season)
	}
	if special {
		eps, _ := maps(sources[source{id: id, season: 0, kind: "tv"}]["episodes"])
		for _, ep := range eps {
			ep["season_number"] = 0
		}
	}
	for i, summary := range r.show.OriginalSeasons {
		if data := sources[source{id: id, season: summary.SeasonNumber, kind: "tv"}]; data != nil {
			actual := correctionSeason(data)
			actual.Name, actual.AirDate, actual.EpisodeCount = summary.Name, summary.AirDate, summary.EpisodeCount
			r.show.OriginalSeasons[i] = actual
		}
	}
	if len(seasonNumbers) > 1 {
		rawSeasons = removeDuplicates(rawSeasons)
	}
	episodes := flatten(rawSeasons)
	if len(episodes) > maxEpisodes {
		return errors.New("too many upstream episodes")
	}
	mappings := make(map[int]map[int]episodeMap)
	missing := make(map[int][]int)
	names := make(map[int]string)
	numbers := make([]int, 0, len(ref.seasons))
	included := make(map[correction.Point]bool)
	lastCount := 0
	for _, entry := range ref.seasons {
		mappings[entry.number] = entry.mapping(id)
		missing[entry.number] = entry.missing(mappings[entry.number])
		names[entry.number] = seasonName(entry)
		numbers = append(numbers, entry.number)
		lastCount = entry.count
		for _, m := range mappings[entry.number] {
			if m.kind == "tv" && m.id == id {
				included[correction.Point{Season: m.season, Episode: m.episode}] = true
			}
		}
	}
	if len(numbers) == 0 {
		return errors.New("reference has no seasons")
	}
	last := numbers[len(numbers)-1]
	timeline := seasonTimeline{episodes: episodes, excluded: included, lastSeason: last}
	index, overflow, tail := 0, 0, 0
	var cuts []seasonCut
	for i, ep := range episodes {
		key := point(ep)
		if included[key] {
			continue
		}
		for index < len(numbers)-1 && len(missing[numbers[index]]) == 0 {
			index++
			if len(missing[numbers[index]]) > 0 {
				timeline.priorStarts = append(timeline.priorStarts, i)
			}
		}
		number := numbers[index]
		order := 0
		if slots := missing[number]; len(slots) > 0 {
			order = slots[0]
			missing[number] = slots[1:]
		} else {
			if overflow == 0 {
				timeline.start = i
				timeline.cadence = analyzeCadence(episodes)
				cuts, r.warnings, r.boundary, e = s.supplement(ctx, r.raw, ref, &timeline)
				if e != nil {
					return e
				}
				tail = lastCount
				for order := range mappings[last] {
					tail = max(tail, order)
				}
			}
			overflow++
			if len(cuts) > 0 && cuts[0].index == i {
				number++
				index++
				numbers = append(numbers, number)
				mappings[number] = make(map[int]episodeMap)
				names[number] = fmt.Sprintf("第 %d 季", number)
				tail = 0
				cuts = cuts[1:]
			}
			tail++
			order = tail
		}
		mappings[number][order] = episodeMap{order: order, season: key.Season, episode: key.Episode, id: id, kind: "tv"}
	}
	missingSources := make(map[source]bool)
	for _, mapping := range mappings {
		for _, m := range mapping {
			key := source{id: m.id, season: m.season, kind: m.kind}
			if m.kind == "movie" {
				key.season = -1
			}
			if sources[key] == nil {
				missingSources[key] = true
			}
		}
	}
	extraKeys := make([]source, 0, len(missingSources))
	for key := range missingSources {
		extraKeys = append(extraKeys, key)
	}
	extra, e := s.fetchSources(ctx, extraKeys)
	if e != nil {
		return e
	}
	for key, data := range extra {
		sources[key] = data
	}
	sourceEpisodes := make(map[source]map[int]map[string]any, len(sources))
	for key, data := range sources {
		index := make(map[int]map[string]any)
		if key.kind == "movie" {
			index[key.id] = data
		} else {
			eps, _ := maps(data["episodes"])
			for _, ep := range eps {
				index[number(ep, "episode_number")] = ep
			}
		}
		sourceEpisodes[key] = index
	}
	// TVDB/Bangumi references only supply season structure; their names may be
	// untranslated and must not replace the host-localized TMDB title.
	if ref.source == "curetmdb" && ref.name != nil {
		r.show.Name = *ref.name
	}
	r.show.Source = ref.source
	for _, original := range r.show.OriginalSeasons {
		if original.SeasonNumber == 0 {
			r.show.Seasons = append(r.show.Seasons, original)
			break
		}
	}
	for _, number := range numbers {
		mapping := mappings[number]
		if len(mapping) == 0 {
			continue
		}
		logic := &logicSeason{number: number, name: names[number], poster: text(r.raw, "poster_path"), overview: text(r.raw, "overview"), vote: r.raw["vote_average"], mapping: mapping}
		orders := make([]int, 0, len(mapping))
		for order := range mapping {
			orders = append(orders, order)
		}
		sort.Ints(orders)
		first := mapping[orders[0]]
		if first.kind == "movie" {
			data := sources[source{id: first.id, season: -1, kind: "movie"}]
			logic.date = text(data, "release_date")
			if poster := text(data, "poster_path"); poster != "" {
				logic.poster = poster
			}
		} else {
			ep := sourceEpisodes[source{id: first.id, season: first.season, kind: "tv"}][first.episode]
			logic.date = text(ep, "air_date")
			if poster := text(ep, "still_path"); poster != "" {
				logic.poster = poster
			}
		}
		season := correction.Season{SeasonNumber: number, Name: logic.name, AirDate: logic.date, EpisodeCount: len(mapping)}
		for _, order := range orders {
			m := mapping[order]
			key := source{id: m.id, season: m.season, kind: m.kind}
			if m.kind == "movie" {
				key.season = -1
			}
			ep := sourceEpisodes[key][m.episode]
			if ep == nil {
				return fmt.Errorf("missing mapped episode: %s %d S%dE%d", m.kind, m.id, m.season, m.episode)
			}
			if m.kind == "tv" && m.id == id {
				r.show.Mapping[correction.Point{Season: m.season, Episode: m.episode}] = correction.Point{Season: number, Episode: order}
			}
			season.Episodes = append(season.Episodes, correction.Episode{ID: max(0, numberField(ep, "id")), SeasonNumber: number, EpisodeNumber: order, AirDate: text(ep, "air_date"), Name: text(ep, "name"), EpisodeType: text(ep, "episode_type")})
		}
		r.logic = append(r.logic, logic)
		if number == 0 {
			for i, existing := range r.show.Seasons {
				if existing.SeasonNumber == 0 {
					r.show.Seasons = append(r.show.Seasons[:i], r.show.Seasons[i+1:]...)
					break
				}
			}
		}
		r.show.Seasons = append(r.show.Seasons, season)
	}
	for _, episode := range []*correction.Episode{r.show.LastEpisodeToAir, r.show.NextEpisodeToAir} {
		if episode != nil {
			if target, ok := r.show.Mapping[correction.Point{Season: episode.SeasonNumber, Episode: episode.EpisodeNumber}]; ok {
				episode.SeasonNumber, episode.EpisodeNumber = target.Season, target.Episode
			}
		}
	}
	return ctx.Err()
}
func rawEpisode(value any) *correction.Episode {
	m, ok := value.(map[string]any)
	if !ok {
		return nil
	}
	return &correction.Episode{ID: max(0, number(m, "id")), SeasonNumber: number(m, "season_number"), EpisodeNumber: number(m, "episode_number"), AirDate: text(m, "air_date"), Name: text(m, "name"), EpisodeType: text(m, "episode_type")}
}
func numberField(m map[string]any, key string) int { return number(m, key) }
func completeness(ep map[string]any) int {
	score := 0
	for key, weight := range map[string]int{"name": 10, "overview": 8, "still_path": 5} {
		if text(ep, key) != "" {
			score += weight
		}
	}
	if nonzeroNumber(ep["vote_average"]) {
		score += 3
	}
	for key, v := range ep {
		switch key {
		case "name", "overview", "still_path", "vote_average", "air_date", "season_number", "episode_number", "id":
			continue
		}
		if v == nil {
			continue
		}
		if str, ok := v.(string); ok && str == "" {
			continue
		}
		if _, ok := v.(bool); ok {
			continue
		}
		score++
	}
	return score
}
func removeDuplicates(seasons []map[string]any) []map[string]any {
	type slot struct{ season, episode int }
	type airSlot struct {
		date  string
		order int
	}
	groups := make(map[airSlot][]slot)
	for i, season := range seasons {
		orders := make(map[string]int)
		eps, _ := maps(season["episodes"])
		for j, ep := range eps {
			date := episodeDate(ep)
			if date == "" {
				continue
			}
			key := airSlot{date: date, order: orders[date]}
			orders[date]++
			groups[key] = append(groups[key], slot{i, j})
		}
	}
	removed := make(map[slot]bool)
	for _, group := range groups {
		if len(group) < 2 {
			continue
		}
		keeper, best := group[0], group[0]
		cross := false
		eps, _ := maps(seasons[best.season]["episodes"])
		bestScore := completeness(eps[best.episode])
		for _, candidate := range group[1:] {
			if number(seasons[candidate.season], "season_number") != number(seasons[keeper.season], "season_number") {
				cross = true
			}
			eps, _ := maps(seasons[candidate.season]["episodes"])
			score := completeness(eps[candidate.episode])
			if score > bestScore {
				best, bestScore = candidate, score
			}
		}
		if !cross {
			continue
		}
		if best != keeper {
			from, _ := maps(seasons[best.season]["episodes"])
			to, _ := maps(seasons[keeper.season]["episodes"])
			for key, value := range from[best.episode] {
				if key != "id" && key != "season_number" && key != "episode_number" {
					to[keeper.episode][key] = value
				}
			}
		}
		for _, candidate := range group[1:] {
			removed[candidate] = true
		}
	}
	out := seasons[:0]
	for i, season := range seasons {
		eps, _ := maps(season["episodes"])
		kept := make([]map[string]any, 0, len(eps))
		for j, ep := range eps {
			if !removed[slot{i, j}] {
				kept = append(kept, ep)
			}
		}
		if len(kept) > 0 {
			season["episodes"] = kept
			out = append(out, season)
		}
	}
	return out
}
func flatten(seasons []map[string]any) []map[string]any {
	var out []map[string]any
	for _, season := range seasons {
		eps, _ := maps(season["episodes"])
		out = append(out, eps...)
	}
	sort.SliceStable(out, func(i, j int) bool {
		left, right := out[i], out[j]
		a, b := episodeDate(left), episodeDate(right)
		if a != b {
			if a == "" {
				return false
			}
			if b == "" {
				return true
			}
			return a < b
		}
		for _, key := range []string{"season_number", "episode_number", "id"} {
			a, b := number(left, key), number(right, key)
			if a != b {
				return a < b
			}
		}
		return false
	})
	return out
}
