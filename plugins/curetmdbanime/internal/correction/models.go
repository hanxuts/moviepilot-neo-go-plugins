// SPDX-License-Identifier: GPL-3.0-only
// Derived from wikrin/MoviePilot-Plugins, CTMDbA 3.1.4 models.py and engine.py.
package correction

import "fmt"

type Point struct {
	Season  int `json:"season"`
	Episode int `json:"episode"`
}

func (p Point) String() string { return fmt.Sprintf("S%02dE%02d", p.Season, p.Episode) }

// Valid includes season zero, which represents specials and is never renumbered.
func (p Point) Valid() bool   { return p.Season >= 0 && p.Episode > 0 }
func (p Point) regular() bool { return p.Season > 0 && p.Episode > 0 }
func (p Point) before(q Point) bool {
	return p.Season < q.Season || p.Season == q.Season && p.Episode < q.Episode
}

type Range struct {
	Begin Point `json:"begin"`
	End   Point `json:"end"`
}

func (r Range) String() string {
	if r.Begin == r.End {
		return r.Begin.String()
	}
	return r.Begin.String() + "-" + r.End.String()
}
func (r Range) Valid() bool      { return r.Begin.Valid() && r.End.Valid() && !r.End.before(r.Begin) }
func (r Range) sameSeason() bool { return r.Begin.Season == r.End.Season }
func (r Range) single() bool     { return r.Begin == r.End }
func (r Range) plainLength() (int, bool) {
	if !r.sameSeason() {
		return 0, false
	}
	return r.End.Episode - r.Begin.Episode + 1, true
}

type Episode struct {
	ID            int    `json:"id,omitempty"`
	SeasonNumber  int    `json:"season_number"`
	EpisodeNumber int    `json:"episode_number"`
	AirDate       string `json:"air_date,omitempty"`
	Name          string `json:"name,omitempty"`
	EpisodeType   string `json:"episode_type,omitempty"`
}

type Season struct {
	SeasonNumber int       `json:"season_number"`
	EpisodeCount int       `json:"episode_count"`
	Name         string    `json:"name,omitempty"`
	AirDate      string    `json:"air_date,omitempty"`
	Episodes     []Episode `json:"episodes,omitempty"`
}

type Show struct {
	TMDBID           int             `json:"tmdb_id"`
	Name             string          `json:"name"`
	Anime            bool            `json:"anime"`
	Seasons          []Season        `json:"seasons"`
	OriginalSeasons  []Season        `json:"original_seasons"`
	Mapping          map[Point]Point `json:"-"`
	Source           string          `json:"source"`
	Status           string          `json:"status,omitempty"`
	LastAirDate      string          `json:"last_air_date,omitempty"`
	LastEpisodeToAir *Episode        `json:"last_episode_to_air,omitempty"`
	NextEpisodeToAir *Episode        `json:"next_episode_to_air,omitempty"`
}

func (s *Show) Clone() *Show {
	if s == nil {
		return nil
	}
	out := *s
	if s.Seasons != nil {
		out.Seasons = append([]Season(nil), s.Seasons...)
		for i := range out.Seasons {
			if out.Seasons[i].Episodes != nil {
				out.Seasons[i].Episodes = append([]Episode(nil), out.Seasons[i].Episodes...)
			}
		}
	}
	if s.OriginalSeasons != nil {
		out.OriginalSeasons = append([]Season(nil), s.OriginalSeasons...)
		for i := range out.OriginalSeasons {
			if out.OriginalSeasons[i].Episodes != nil {
				out.OriginalSeasons[i].Episodes = append([]Episode(nil), out.OriginalSeasons[i].Episodes...)
			}
		}
	}
	if s.Mapping != nil {
		out.Mapping = make(map[Point]Point, len(s.Mapping))
		for k, v := range s.Mapping {
			out.Mapping[k] = v
		}
	}
	if s.LastEpisodeToAir != nil {
		ep := *s.LastEpisodeToAir
		out.LastEpisodeToAir = &ep
	}
	if s.NextEpisodeToAir != nil {
		ep := *s.NextEpisodeToAir
		out.NextEpisodeToAir = &ep
	}
	return &out
}

type Options struct {
	GraceEpisodes          int
	AssumeSeasonByWindow   bool
	ProductionCycleGapDays int
}

type Input struct {
	Range           Range            `json:"range"`
	Title           string           `json:"title"`
	Subtitle        string           `json:"subtitle,omitempty"`
	PublishDate     string           `json:"publish_date,omitempty"`
	ExplicitSeason  bool             `json:"explicit_season"`
	OriginalRange   *Range           `json:"original_range,omitempty"`
	DownloadHistory *DownloadHistory `json:"download_history,omitempty"`
}

// DownloadHistory is host-owned provenance. Original ranges must have been parsed
// from untouched torrent/file names without recognition or offset words.
// OriginalRange alone is only a same-resource stage snapshot, not this relation.
type DownloadHistory struct {
	OriginalTorrentRange Range `json:"original_torrent_range"`
	TargetTorrentRange   Range `json:"target_torrent_range"`
	OriginalFileRange    Range `json:"original_file_range"`
}

type Decision struct {
	Before   Range    `json:"before"`
	After    Range    `json:"after"`
	Updated  bool     `json:"updated"`
	Status   string   `json:"status"`
	Reason   string   `json:"reason"`
	Strategy string   `json:"strategy"`
	Evidence []string `json:"evidence,omitempty"`
}
