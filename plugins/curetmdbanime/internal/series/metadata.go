// SPDX-License-Identifier: AGPL-3.0-only
// Virtual responses adapted from wikrin/CureTMDbAnime internal/service/tv_service.go.
package series

import (
	"context"
	"errors"
	"fmt"
	"sort"
)

func (s *Service) Metadata(ctx context.Context, resource string, id, season, episode int, original map[string]any) (map[string]any, bool, error) {
	if resource != "tv" && resource != "season" && resource != "episode" {
		return original, false, errors.New("resource must be tv, season, or episode")
	}
	r, e := s.get(ctx, id)
	if e != nil {
		return original, false, e
	}
	if r == nil || len(r.logic) == 0 {
		return original, false, nil
	}
	if resource == "tv" {
		raw := original
		if raw == nil {
			raw = r.raw
		}
		return virtualTV(id, r, raw), true, nil
	}
	var logic *logicSeason
	for _, candidate := range r.logic {
		if candidate.number == season {
			logic = candidate
			break
		}
	}
	if logic == nil {
		return original, false, nil
	}
	if resource == "season" {
		metadata, e := s.virtualSeason(ctx, id, r, logic)
		if e != nil {
			return original, false, e
		}
		return metadata, true, nil
	}
	mapping, ok := logic.mapping[episode]
	if !ok {
		return original, false, nil
	}
	content, e := s.mappedEpisodes(ctx, r, map[int]episodeMap{episode: mapping})
	if e != nil {
		return original, false, e
	}
	out := content[episode]
	out["season_number"], out["episode_number"] = season, episode
	return out, true, nil
}
func seasonSummary(id int, logic *logicSeason) map[string]any {
	out := map[string]any{"id": id*1000 + logic.number, "name": logic.name, "overview": logic.overview, "poster_path": logic.poster, "season_number": logic.number, "air_date": logic.date, "episode_count": len(logic.mapping)}
	if logic.vote != nil {
		out["vote_average"] = logic.vote
	}
	return out
}
func virtualTV(id int, r *result, original map[string]any) map[string]any {
	out := cloneMap(original)
	if out == nil {
		out = make(map[string]any)
	}
	out["name"] = r.show.Name
	for _, key := range []string{"last_episode_to_air", "next_episode_to_air"} {
		if ep, ok := out[key].(map[string]any); ok {
			if target, exists := r.show.Mapping[point(ep)]; exists {
				ep["season_number"], ep["episode_number"] = target.Season, target.Episode
			}
		}
	}
	seasons := make([]map[string]any, 0, len(r.logic)+1)
	originals, _ := rawSeasons(original)
	for _, season := range originals {
		if number(season, "season_number") == 0 {
			seasons = append(seasons, cloneMap(season))
			break
		}
	}
	total, count := 0, 0
	for _, logic := range r.logic {
		if logic.number == 0 {
			filtered := seasons[:0]
			for _, season := range seasons {
				if number(season, "season_number") != 0 {
					filtered = append(filtered, season)
				}
			}
			seasons = filtered
		}
		seasons = append(seasons, seasonSummary(id, logic))
		if logic.number != 0 {
			count++
			total += len(logic.mapping)
		}
	}
	out["seasons"], out["number_of_seasons"], out["number_of_episodes"] = seasons, count, total
	return out
}
func (s *Service) virtualSeason(ctx context.Context, id int, r *result, logic *logicSeason) (map[string]any, error) {
	content, e := s.mappedEpisodes(ctx, r, logic.mapping)
	if e != nil {
		return nil, e
	}
	orders := make([]int, 0, len(content))
	for order := range content {
		orders = append(orders, order)
	}
	sort.Ints(orders)
	episodes := make([]map[string]any, 0, len(orders))
	for _, order := range orders {
		ep := content[order]
		ep["season_number"], ep["episode_number"] = logic.number, order
		episodes = append(episodes, ep)
	}
	out := seasonSummary(id, logic)
	out["episodes"] = episodes
	return out, nil
}
func (s *Service) mappedEpisodes(ctx context.Context, r *result, mapping map[int]episodeMap) (map[int]map[string]any, error) {
	needed := make(map[source]bool)
	available := make(map[source]map[string]any)
	for _, m := range mapping {
		if m.kind != "tv" && m.kind != "movie" {
			return nil, errors.New("invalid mapping source type")
		}
		key := source{id: m.id, season: m.season, kind: m.kind}
		if m.kind == "movie" {
			key.season = -1
		}
		if data := r.sources[key]; data != nil {
			available[key] = data
		} else {
			needed[key] = true
		}
	}
	keys := make([]source, 0, len(needed))
	for key := range needed {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].kind != keys[j].kind {
			return keys[i].kind < keys[j].kind
		}
		if keys[i].id != keys[j].id {
			return keys[i].id < keys[j].id
		}
		return keys[i].season < keys[j].season
	})
	fresh, e := s.fetchSources(ctx, keys)
	if e != nil {
		return nil, e
	}
	for key, data := range fresh {
		available[key] = data
	}
	indexed := make(map[source]map[int]map[string]any, len(available))
	for key, data := range available {
		entries := make(map[int]map[string]any)
		if key.kind == "movie" {
			entries[key.id] = data
		} else {
			episodes, e := maps(data["episodes"])
			if e != nil {
				return nil, e
			}
			for _, ep := range episodes {
				entries[number(ep, "episode_number")] = ep
			}
		}
		indexed[key] = entries
	}
	out := make(map[int]map[string]any, len(mapping))
	for order, m := range mapping {
		key := source{id: m.id, season: m.season, kind: m.kind}
		if m.kind == "movie" {
			key.season = -1
		}
		ep := indexed[key][m.episode]
		if ep == nil {
			return nil, fmt.Errorf("missing mapped episode: %s %d S%dE%d", m.kind, m.id, m.season, m.episode)
		}
		out[order] = cloneMap(ep)
	}
	return out, ctx.Err()
}
