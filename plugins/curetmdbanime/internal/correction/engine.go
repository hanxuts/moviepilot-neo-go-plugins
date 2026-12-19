// SPDX-License-Identifier: GPL-3.0-only
// Derived from wikrin/MoviePilot-Plugins, CTMDbA 3.1.4 engine.py.
package correction

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const maxRangePoints = 100000
const (
	keepOriginal            = "keep_original"
	normalizeRange          = "normalize_episode_range"
	explicitMapping         = "explicit_mapping"
	absoluteEpisode         = "absolute_episode"
	productionCycleStrategy = "production_cycle"
	seasonByWindow          = "season_by_window"
)

var strategyOrder = [...]string{explicitMapping, normalizeRange, seasonByWindow, absoluteEpisode, productionCycleStrategy, keepOriginal}
var titleYearPattern = regexp.MustCompile(`(?:^|[^0-9])((?:19|20)[0-9]{2})(?:[^0-9]|$)`)

func intString(n int) string { return strconv.Itoa(n) }

type releaseInfo struct {
	title          string
	parsedRange    Range
	year           int
	publishDate    *time.Time
	explicitSeason bool
}
type evidenceItem struct{ summary, detail string }
type candidate struct {
	original, target                 Range
	strategy, name                   string
	allowLengthChange, requiresCycle bool
	reasons                          []string
	evidence                         []evidenceItem
}

func (c candidate) changed() bool { return c.original != c.target }
func newCandidate(original, target Range, strategy, name, summary, detail string) candidate {
	return candidate{original: original, target: target, strategy: strategy, name: name, reasons: []string{summary}, evidence: []evidenceItem{{summary, detail}}}
}

type engine struct {
	opts    Options
	context *showContext
	release releaseInfo
}

// Correct is pure and does not mutate the show, provenance, or current input.
// Before is the current range. OriginalRange, when supplied, is the retained
// source coordinate used to re-evaluate a correction without applying it twice.
func Correct(show *Show, input Input, opts Options) Decision {
	d := Decision{Before: input.Range, After: input.Range, Strategy: keepOriginal, Status: "skipped"}
	if !input.Range.Valid() {
		d.Reason = "资源未解析出合法季集范围，跳过季集修正"
		return d
	}
	if input.Range.Begin.Season == 0 || input.Range.End.Season == 0 {
		d.Reason = "特别篇 S00 保持原始范围，不参与正篇累计集数修正"
		return d
	}
	if show == nil {
		d.Reason = "缺少媒体信息，跳过季集修正"
		return d
	}
	if !show.Anime {
		d.Reason = "非动画媒体，跳过季集修正"
		return d
	}
	if history := input.DownloadHistory; history != nil {
		if target, reason, ok := historyTarget(input.Range, input.ExplicitSeason, *history); ok {
			d.After, d.Updated, d.Strategy, d.Reason = target, target != input.Range, "download_history_mapping", reason
			d.Status = "unchanged"
			if d.Updated {
				d.Status = "changed"
			}
			d.Evidence = []string{reason}
			return d
		}
	}
	original := input.Range
	if input.OriginalRange != nil {
		if !input.OriginalRange.Valid() || !input.OriginalRange.Begin.regular() || !input.OriginalRange.End.regular() {
			d.Reason = "首次解析的季集范围非法，跳过重复调整"
			return d
		}
		original = *input.OriginalRange
	}
	if length, ok := original.plainLength(); ok && length > maxRangePoints {
		d.Reason = "原始范围过大，无法可靠展开季集映射"
		return d
	}
	if opts.GraceEpisodes < 0 {
		opts.GraceEpisodes = 0
	}
	if opts.ProductionCycleGapDays <= 0 {
		opts.ProductionCycleGapDays = 90
	}
	r := releaseInfo{title: input.Title, parsedRange: original, publishDate: parseDate(input.PublishDate), explicitSeason: input.ExplicitSeason}
	if match := titleYearPattern.FindStringSubmatch(input.Title); len(match) > 1 {
		r.year, _ = strconv.Atoi(match[1])
	}
	e := engine{opts: opts, context: buildShowContext(show, opts.ProductionCycleGapDays, original.Begin.Season), release: r}
	after, reason, strategy, evidence, eligible := e.decide()
	d.Reason, d.Strategy, d.Evidence = reason, strategy, evidence
	if eligible {
		d.After, d.Updated, d.Status = after, after != input.Range, "unchanged"
		if d.Updated {
			d.Status = "changed"
		}
	}
	return d
}

// Download-time targets are trusted snapshots, not candidates to revalidate
// against a newer show. The untouched file range establishes a unique offset;
// current metadata must still match either that original or the already-applied target.
func historyTarget(current Range, explicitSeason bool, history DownloadHistory) (Range, string, bool) {
	resource, target, file := history.OriginalTorrentRange, history.TargetTorrentRange, history.OriginalFileRange
	for _, r := range []Range{resource, target, file, current} {
		if !r.Valid() || !r.sameSeason() || !r.Begin.regular() || !r.End.regular() {
			return Range{}, "", false
		}
	}
	resourceLength, _ := resource.plainLength()
	targetLength, _ := target.plainLength()
	if resourceLength != targetLength || file.Begin.Season != resource.Begin.Season || file.Begin.Episode < resource.Begin.Episode || file.End.Episode > resource.End.Episode {
		return Range{}, "", false
	}
	offset := target.Begin.Episode - resource.Begin.Episode
	mapped := Range{Point{target.Begin.Season, file.Begin.Episode + offset}, Point{target.Begin.Season, file.End.Episode + offset}}
	source := current
	if !explicitSeason && current.Begin.Season == 1 {
		source.Begin.Season, source.End.Season = resource.Begin.Season, resource.Begin.Season
	}
	if source != file && current != mapped {
		return Range{}, "", false
	}
	reason := fmt.Sprintf("按下载历史范围映射：原资源 %s → 历史目标 %s，文件 %s → %s。", resource, target, file, mapped)
	if current == mapped {
		reason += "当前文件已匹配历史目标，保持不变。"
	}
	return mapped, reason, true
}

func evidenceStrings(items []evidenceItem) []string {
	out := make([]string, 0, len(items)*2)
	for _, item := range items {
		if item.summary != "" {
			out = append(out, item.summary)
		}
		if item.detail != "" && item.detail != item.summary {
			out = append(out, item.detail)
		}
	}
	return out
}
func (e *engine) decide() (Range, string, string, []string, bool) {
	original := e.release.parsedRange
	var rejected []candidate
	for _, strategy := range strategyOrder {
		candidates := e.generate(strategy)
		var accepted []candidate
		for _, c := range candidates {
			conflict := e.hardConstraint(c)
			if conflict == "" {
				conflict = e.cascadeConflict(c)
			}
			if conflict != "" {
				c.reasons = []string{conflict}
				c.evidence = append(c.evidence, evidenceItem{summary: conflict})
				rejected = append(rejected, c)
			} else {
				accepted = append(accepted, c)
			}
		}
		if len(accepted) == 0 {
			continue
		}
		ambiguous := false
		for _, c := range accepted[1:] {
			if c.target != accepted[0].target {
				ambiguous = true
				break
			}
		}
		if ambiguous {
			targets := make(map[Range]bool, len(accepted))
			for _, c := range accepted {
				targets[c.target] = true
			}
			labels := make([]string, 0, len(targets))
			for target := range targets {
				labels = append(labels, target.String())
			}
			sort.Strings(labels)
			reason := fmt.Sprintf("保持原始范围 %s：相对集号 E%02d 同时对应 %s，目标不唯一。", original, original.Begin.Episode, strings.Join(labels, "、"))
			var evidence []string
			for _, c := range accepted {
				evidence = append(evidence, evidenceStrings(c.evidence)...)
				evidence = append(evidence, c.target.String())
			}
			return original, reason, keepOriginal, append(evidence, reason), false
		}
		selected := accepted[0]
		evidence := evidenceStrings(selected.evidence)
		for _, c := range rejected {
			evidence = append(evidence, evidenceStrings(c.evidence)...)
		}
		return selected.target, e.acceptReason(selected), selected.strategy, evidence, true
	}
	reason := e.fallbackReason(rejected)
	var evidence []string
	for _, c := range rejected {
		evidence = append(evidence, evidenceStrings(c.evidence)...)
	}
	return original, reason, keepOriginal, evidence, false
}

func (e *engine) generate(strategy string) []candidate {
	original, ctx := e.release.parsedRange, e.context
	length, sameSeason := original.plainLength()
	switch strategy {
	case explicitMapping:
		if !sameSeason || len(ctx.mapping) == 0 {
			return nil
		}
		begin, ok := ctx.mapping[original.Begin]
		if !ok || !begin.regular() {
			return nil
		}
		complete := true
		for episode := original.Begin.Episode; episode <= original.End.Episode; episode++ {
			if p, exists := ctx.mapping[Point{original.Begin.Season, episode}]; !exists || !p.regular() {
				complete = false
				break
			}
		}
		end := Point{begin.Season, begin.Episode + length - 1}
		summary, detail := "命中起点映射，按范围长度推导终点", fmt.Sprintf("范围长度=%d", length)
		if complete {
			end = ctx.mapping[original.End]
			if end.before(begin) {
				return nil
			}
			summary, detail = "命中完整逐集映射", fmt.Sprintf("命中映射集数=%d", length)
		}
		return []candidate{newCandidate(original, Range{begin, end}, strategy, "显式逐集映射", summary, detail)}
	case normalizeRange:
		if original.single() || !sameSeason {
			return nil
		}
		if absolute, ok := ctx.absolute(original.Begin); ok && absolute == original.End.Episode {
			target := Range{original.Begin, original.Begin}
			c := newCandidate(original, target, strategy, "归一化集数范围", "根据剧集上下文与发布习惯收敛原始范围", fmt.Sprintf("原始=%s, 归一化=%s", original, target))
			c.allowLengthChange = true
			return []candidate{c}
		}
	case seasonByWindow:
		// Unlike a parser's default S01, a season explicitly present in the name
		// is not publication-window evidence and must not be guessed away.
		if e.release.explicitSeason || !e.opts.AssumeSeasonByWindow || !sameSeason || original.Begin.Season != 1 || e.release.publishDate == nil || looksLikeBatch(original, e.release.title) {
			return nil
		}
		cycle, exact := ctx.cycleByDate(e.release.publishDate)
		if cycle == nil || len(cycle.points) == 0 {
			return nil
		}
		season := cycle.points[0].Season
		if season == original.Begin.Season {
			return nil
		}
		target := Range{Point{season, original.Begin.Episode}, Point{season, original.End.Episode}}
		for _, point := range ctx.expand(target) {
			if !ctx.contains(point) {
				return nil
			}
		}
		s := ctx.seasons[cycle.id]
		if s == nil || len(s.Episodes) == 0 {
			return nil
		}
		summary := "发布时间接近最新可用播出窗口，按同集号推断季号"
		if exact {
			summary = "发布时间命中目标季播出窗口，按同集号推断季号"
		}
		c := newCandidate(original, target, strategy, "按播出窗口推断季号", summary, fmt.Sprintf("周期=%d, 窗口=%s~%s", cycle.id, dateString(cycle.startDate), dateString(cycle.endDate)))
		c.requiresCycle = true
		for _, point := range ctx.expand(target) {
			if point.Season != cycle.id {
				continue
			}
			for _, episode := range s.Episodes {
				if episode.EpisodeNumber != point.Episode {
					continue
				}
				if air := parseDate(episode.AirDate); air != nil && air.After(*e.release.publishDate) {
					conflict := fmt.Sprintf("推断目标 %s 的播出日期 %s 晚于资源发布时间 %s", point, dateString(air), dateString(e.release.publishDate))
					c.reasons = []string{conflict}
					c.evidence = append(c.evidence, evidenceItem{"目标集播出日期晚于资源发布时间", conflict})
					return []candidate{c}
				}
			}
		}
		return []candidate{c}
	case absoluteEpisode:
		if e.release.explicitSeason || !sameSeason {
			return nil
		}
		max, ok := ctx.maxEpisode(original.Begin.Season)
		if !ok || original.Begin.Episode <= max {
			return nil
		}
		begin, bok := ctx.point(original.Begin.Episode)
		end, eok := ctx.point(original.Begin.Episode + length - 1)
		if !bok || !eok {
			return nil
		}
		return []candidate{newCandidate(original, Range{begin, end}, strategy, "累计集数定位", "原始集号超过当前逻辑季已知范围, 按全作累计集数定位目标范围", fmt.Sprintf("逻辑季=%d, 已知最大集=%d, 累计集窗口=%d-%d", original.Begin.Season, max, original.Begin.Episode, original.Begin.Episode+length-1))}
	case productionCycleStrategy:
		if e.release.explicitSeason || !sameSeason {
			return nil
		}
		points := ctx.expand(original)
		allExist := len(points) > 0
		for _, p := range points {
			if !ctx.contains(p) {
				allExist = false
				break
			}
		}
		if allExist {
			return nil
		}
		matched, _ := ctx.cycleByDate(e.release.publishDate)
		var candidates []candidate
		for i := range ctx.cycles {
			cycle := &ctx.cycles[i]
			if matched != nil && cycle != matched {
				continue
			}
			begin, end := original.Begin.Episode, original.Begin.Episode+length-1
			if begin < 1 || end > len(cycle.points) {
				continue
			}
			target := Range{cycle.points[begin-1], cycle.points[end-1]}
			c := newCandidate(original, target, strategy, "制作周期定位", fmt.Sprintf("按制作周期 #%d 的相对集序生成范围", cycle.id), fmt.Sprintf("周期=%d, reason=%s, 窗口=%d-%d", cycle.id, cycle.reason, begin, end))
			c.requiresCycle = true
			candidates = append(candidates, c)
		}
		return candidates
	case keepOriginal:
		return []candidate{newCandidate(original, original, strategy, "保留原始范围", "保留解析得到的原始范围", "")}
	}
	return nil
}

func looksLikeBatch(r Range, title string) bool {
	title = strings.ToLower(title)
	for _, marker := range []string{"complete", "batch", "合集", "全集", "bluray", "bd"} {
		if strings.Contains(title, marker) {
			return true
		}
	}
	length, _ := r.plainLength()
	return length >= 6 || !r.sameSeason()
}

func (e *engine) hardConstraint(c candidate) string {
	target, ctx := c.target, e.context
	if !target.Begin.regular() {
		return fmt.Sprintf("目标范围起点非法: 目标=%s", target)
	}
	if !target.End.regular() {
		return fmt.Sprintf("目标范围终点非法: 目标=%s", target)
	}
	if target.End.before(target.Begin) {
		return fmt.Sprintf("目标范围逆序: 目标=%s", target)
	}
	if length, ok := target.plainLength(); ok && length > maxRangePoints {
		return fmt.Sprintf("目标范围过大，无法可靠展开: 目标=%s", target)
	}
	if !c.allowLengthChange {
		originalLength, originalOK := ctx.rangeLength(c.original)
		targetLength, targetOK := ctx.rangeLength(target)
		if !originalOK || !targetOK {
			return fmt.Sprintf("无法可靠计算输入输出范围长度: 原始=%s, 目标=%s", c.original, target)
		}
		if originalLength != targetLength {
			return fmt.Sprintf("输入输出范围长度不一致: 原始=%s(%d集), 目标=%s(%d集)", c.original, originalLength, target, targetLength)
		}
	}
	points := ctx.expand(target)
	if len(points) == 0 {
		return fmt.Sprintf("目标范围无法建立连续累计集序: 目标=%s", target)
	}
	for _, point := range points {
		if ctx.contains(point) || ctx.gracePoint(point, e.opts.GraceEpisodes) {
			continue
		}
		return fmt.Sprintf("目标范围包含不存在的季集点: 目标=%s，缺失=%s，宽限集数=%d", target, point, e.opts.GraceEpisodes)
	}
	if !ctx.contiguousWithGrace(target, e.opts.GraceEpisodes) {
		return fmt.Sprintf("目标范围无法建立连续累计集序: 目标=%s", target)
	}
	cycle := ctx.cycleFor(target)
	if c.requiresCycle && cycle == nil {
		return fmt.Sprintf("制作周期候选没有完整落入已知周期: 策略=%s，目标=%s", c.name, target)
	}
	if e.release.publishDate != nil && cycle != nil && cycle.startDate != nil {
		lower := cycle.startDate.AddDate(0, 0, -e.opts.GraceEpisodes*7)
		if e.release.publishDate.Before(lower) {
			return fmt.Sprintf("目标周期开播日晚于资源发布日期: 目标=%s，发布日期=%s，周期开始=%s，宽限天数=%d", target, dateString(e.release.publishDate), dateString(cycle.startDate), e.opts.GraceEpisodes*7)
		}
	}
	return ""
}

func (e *engine) mappingConflict(c candidate) string {
	if !c.original.sameSeason() {
		return ""
	}
	points := e.context.expand(c.target)
	for offset, episode := 0, c.original.Begin.Episode; episode <= c.original.End.Episode; offset, episode = offset+1, episode+1 {
		source := Point{c.original.Begin.Season, episode}
		mapped, known := e.context.mapping[source]
		if !known || !mapped.regular() {
			continue
		}
		matches := false
		if c.target.sameSeason() {
			matches = mapped.Season == c.target.Begin.Season && mapped.Episode == c.target.Begin.Episode+offset && c.target.Begin.Episode+offset <= c.target.End.Episode
		} else {
			matches = offset < len(points) && mapped == points[offset]
		}
		if !matches {
			return fmt.Sprintf("候选目标 %s 与显式映射冲突：%s 应映射为 %s。", c.target, source, mapped)
		}
	}
	return ""
}
func (e *engine) titleYearSignal(cycle *productionCycle) int {
	if e.release.year == 0 || cycle == nil || cycle.startDate == nil {
		return 0
	}
	if e.release.year == cycle.startDate.Year() {
		return 1
	}
	return -1
}
func (e *engine) releaseDateSignal(cycle *productionCycle) int {
	if e.release.publishDate == nil || cycle == nil {
		return 0
	}
	if cycle.containsDate(e.release.publishDate) {
		return 1
	}
	latest := e.context.latestCycle(e.release.publishDate)
	if latest == nil {
		return 0
	}
	if latest.id == cycle.id {
		return 1
	}
	return -1
}
func (e *engine) cascadeConflict(c candidate) string {
	if c.strategy != keepOriginal && len(e.context.mapping) > 0 {
		if conflict := e.mappingConflict(c); conflict != "" {
			return conflict
		}
	}
	if !c.changed() {
		return ""
	}
	cycle := e.context.cycleFor(c.target)
	if c.strategy == seasonByWindow {
		for _, evidence := range c.evidence {
			if evidence.summary == "目标集播出日期晚于资源发布时间" && evidence.detail != "" {
				return evidence.detail
			}
		}
		if e.titleYearSignal(cycle) < 0 && e.releaseDateSignal(cycle) < 0 {
			return fmt.Sprintf("目标=%s 的播出窗口与标题年份(%d)和发布时间(%s)均冲突", c.target, e.release.year, dateString(e.release.publishDate))
		}
		return ""
	}
	if e.titleYearSignal(cycle) < 0 && e.releaseDateSignal(cycle) < 0 {
		return "标题年份与发布时间均强冲突, 改写候选被反证封顶"
	}
	if (c.strategy == absoluteEpisode || c.strategy == productionCycleStrategy) && !e.context.contains(c.original.Begin) && c.original.Begin.Episode <= 3 {
		return "缺失季低位集号在无显式映射时不允许强行重映射"
	}
	return e.exceedConflict(c)
}
func (e *engine) exceedConflict(c candidate) string {
	if !c.target.sameSeason() {
		return ""
	}
	max, ok := e.context.maxEpisode(c.target.Begin.Season)
	if !ok {
		return ""
	}
	exceed := c.target.End.Episode - max
	if exceed <= 0 || e.context.gracePoint(c.target.End, e.opts.GraceEpisodes) {
		return ""
	}
	if e.context.countFinalized {
		return fmt.Sprintf("作品已完结，但候选结束集号E%d超出已知最大集号E%d，超出%d集", c.target.End.Episode, max, exceed)
	}
	if exceed <= e.opts.GraceEpisodes*2 {
		return ""
	}
	reason := fmt.Sprintf("候选结束集号E%d大幅超出已知最大集号E%d，超出%d集远超宽限范围(grace=%d)", c.target.End.Episode, max, exceed, e.opts.GraceEpisodes)
	if e.release.publishDate != nil && e.context.lastAirDate != nil {
		days := int(e.release.publishDate.Sub(*e.context.lastAirDate) / (24 * time.Hour))
		if days < 0 {
			reason += fmt.Sprintf("；资源发布日期(%s)早于最后播出日期(%s)，但集号却更高，存在时间矛盾", dateString(e.release.publishDate), dateString(e.context.lastAirDate))
		} else if days < 7 && exceed > 1 {
			reason += fmt.Sprintf("；距离最后播出仅%d天，但候选超出%d集，时间上不合理", days, exceed)
		}
	}
	return reason
}

func (e *engine) acceptReason(c candidate) string {
	if !c.changed() {
		if e.context.contiguous(c.original) {
			return fmt.Sprintf("保持原始范围 %s：原始范围已在当前上下文中连续存在，未发现更强的改写依据。", c.original)
		}
		return fmt.Sprintf("保持原始范围 %s：原始范围通过当前上下文校验，未发现更强的改写依据。", c.original)
	}
	switch c.strategy {
	case explicitMapping:
		complete := false
		for _, evidence := range c.evidence {
			if evidence.summary == "命中完整逐集映射" {
				complete = true
			}
		}
		if complete {
			return fmt.Sprintf("按完整外部映射改写：%s 映射为 %s，映射覆盖完整且目标范围连续。", c.original, c.target)
		}
		return fmt.Sprintf("按起点外部映射改写：%s 映射为 %s，命中起点映射并按原范围长度推导终点，目标范围连续。", c.original, c.target)
	case seasonByWindow:
		cycle := e.context.cycleFor(c.target)
		match := fmt.Sprintf("接近 S%02d 最新可用播出窗口", c.target.Begin.Season)
		if len(c.reasons) > 0 && strings.HasPrefix(c.reasons[0], "发布时间命中") {
			match = fmt.Sprintf("命中 S%02d 播出窗口", c.target.Begin.Season)
		}
		if cycle != nil && cycle.startDate != nil {
			match = fmt.Sprintf("发布时间 %s %s（始于 %s）", dateString(e.release.publishDate), match, dateString(cycle.startDate))
		} else if e.release.publishDate != nil {
			match = fmt.Sprintf("发布时间 %s %s", dateString(e.release.publishDate), match)
		}
		return fmt.Sprintf("按播出窗口改写：%s，%s 调整为 %s。", match, c.original, c.target)
	case absoluteEpisode:
		if max, ok := e.context.maxEpisode(c.original.Begin.Season); ok {
			return fmt.Sprintf("按累计集数改写：原始 E%02d 超过 S%02d 已知最大集数 E%02d，累计集序唯一定位为 %s。", c.original.Begin.Episode, c.original.Begin.Season, max, c.target)
		}
	case productionCycleStrategy:
		return fmt.Sprintf("按制作周期改写：相对集号 E%02d 唯一定位为 %s。", c.original.Begin.Episode, c.target)
	case normalizeRange:
		return fmt.Sprintf("按范围归一化改写：根据剧集上下文将 %s 收敛为 %s。", c.original, c.target)
	}
	basis := c.name
	if len(c.reasons) > 0 {
		basis = c.reasons[0]
	}
	return fmt.Sprintf("按%s改写：%s，%s 调整为 %s。", c.name, basis, c.original, c.target)
}
func (e *engine) fallbackReason(rejected []candidate) string {
	original := e.release.parsedRange
	for _, c := range rejected {
		for _, evidence := range c.evidence {
			if evidence.summary == "目标集播出日期晚于资源发布时间" && evidence.detail != "" {
				return fmt.Sprintf("保持原始范围 %s：%s。", original, evidence.detail)
			}
		}
	}
	if e.context.contiguous(original) {
		return fmt.Sprintf("保持原始范围 %s：原始范围已在当前上下文中连续存在，未发现更强的改写依据。", original)
	}
	if len(rejected) > 0 {
		return fmt.Sprintf("保持原始范围 %s：候选目标 %s 被拒绝，%s。", original, rejected[0].target, rejected[0].reasons[0])
	}
	facts := []string{"外部映射为空"}
	if len(e.context.mapping) > 0 {
		facts[0] = "外部映射未覆盖完整范围"
	}
	if max, ok := e.context.maxEpisode(original.Begin.Season); ok {
		if original.Begin.Episode <= max {
			facts = append(facts, fmt.Sprintf("原始集号 E%02d 未超过 S%02d 已知上限 E%02d", original.Begin.Episode, original.Begin.Season, max))
		} else {
			facts = append(facts, fmt.Sprintf("原始集号超过 S%02d 已知上限，但累计集序无法唯一定位", original.Begin.Season))
		}
	} else if e.opts.AssumeSeasonByWindow && e.release.publishDate == nil {
		facts = append(facts, "缺少发布时间")
	}
	return fmt.Sprintf("保持原始范围 %s：%s，无法形成唯一改写目标。", original, strings.Join(facts, "，且"))
}
