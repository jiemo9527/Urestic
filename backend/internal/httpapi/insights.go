package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/urestic/urestic/backend/internal/repositories"
)

const (
	staleSettingsKey      = "insights.stale_hours"
	defaultStaleHours     = 48.0
	insightCacheTTL       = 5 * time.Minute
	insightConcurrency    = 4
	insightRepoTimeout    = 2 * time.Minute
	maxStaleHours         = 24 * 366
	minStaleHours         = 1
	repositoryStatsMaxAge = 30 * time.Minute
)

// staleSettings is the per-repository freshness policy. Overrides are keyed by
// repository ID so renames keep their threshold.
type staleSettings struct {
	DefaultHours float64            `json:"defaultHours"`
	Repositories map[string]float64 `json:"repositories"`
}

type repositoryStats struct {
	TotalSize        int64     `json:"totalSize"`
	UncompressedSize int64     `json:"uncompressedSize"`
	CompressionRatio float64   `json:"compressionRatio"`
	SnapshotCount    int       `json:"snapshotCount"`
	CheckedAt        time.Time `json:"checkedAt"`
}

type repositoryInsight struct {
	ID            string           `json:"id"`
	Name          string           `json:"name"`
	Backend       string           `json:"backend"`
	SnapshotCount int              `json:"snapshotCount"`
	LastBackup    *time.Time       `json:"lastBackup"`
	AgeHours      float64          `json:"ageHours"`
	StaleHours    float64          `json:"staleHours"`
	Stale         bool             `json:"stale"`
	Error         string           `json:"error,omitempty"`
	Stats         *repositoryStats `json:"stats,omitempty"`
	StatsError    string           `json:"statsError,omitempty"`
}

type insightItem struct {
	Name       string    `json:"name"`
	LastBackup time.Time `json:"lastBackup"`
	AgeHours   float64   `json:"ageHours"`
	Stale      bool      `json:"stale"`
	StaleHours float64   `json:"staleHours"`
}

type insightSummary struct {
	RepositoryCount int                 `json:"repositoryCount"`
	SnapshotCount   int                 `json:"snapshotCount"`
	StaleHours      float64             `json:"staleHours"`
	Repositories    []repositoryInsight `json:"repositories"`
	Hosts           []insightItem       `json:"hosts"`
	Tags            []insightItem       `json:"tags"`
	Paths           []insightItem       `json:"paths"`
	Failures        []gin.H             `json:"failures"`
	TotalSize       int64               `json:"totalSize"`
	GeneratedAt     time.Time           `json:"generatedAt"`
	Cached          bool                `json:"cached"`
	Refreshing      bool                `json:"refreshing"`
}

// insightCache serves the last overview immediately (stale-while-revalidate)
// and refreshes it in the background, so a page reload never waits for restic.
// Only the very first build (empty cache) or an explicit refresh=1 waits.
type insightCache struct {
	mu       sync.Mutex
	summary  *insightSummary
	at       time.Time
	dirty    bool
	lastErr  error
	inflight chan struct{}
	stats    map[string]repositoryStats
}

func newInsightCache() *insightCache {
	return &insightCache{stats: map[string]repositoryStats{}}
}

// invalidate keeps serving the old overview but forces the next read to
// trigger a background rebuild.
func (cache *insightCache) invalidate() {
	if cache == nil {
		return
	}
	cache.mu.Lock()
	cache.dirty = true
	cache.mu.Unlock()
}

// forget marks the overview stale and drops one repository's size after it changed.
func (cache *insightCache) forget(repositoryID string) {
	if cache == nil {
		return
	}
	cache.mu.Lock()
	cache.dirty = true
	delete(cache.stats, repositoryID)
	cache.mu.Unlock()
}

func (cache *insightCache) cachedStats(id string) (repositoryStats, bool) {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	stats, ok := cache.stats[id]
	return stats, ok && time.Since(stats.CheckedAt) < repositoryStatsMaxAge
}

func (cache *insightCache) storeStats(id string, stats repositoryStats) {
	cache.mu.Lock()
	cache.stats[id] = stats
	cache.mu.Unlock()
}

// startRefreshLocked launches one background rebuild (or joins the running
// one). The caller must hold cache.mu. The rebuild is detached from any
// request so a browser reload never cancels it.
func (cache *insightCache) startRefreshLocked(build func(context.Context) (insightSummary, error)) chan struct{} {
	if cache.inflight != nil {
		return cache.inflight
	}
	done := make(chan struct{})
	cache.inflight = done
	cache.dirty = false
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		summary, err := build(ctx)
		cancel()
		cache.mu.Lock()
		if err == nil {
			cache.summary = &summary
			cache.at = time.Now()
		}
		cache.lastErr = err
		cache.inflight = nil
		close(done)
		cache.mu.Unlock()
	}()
	return done
}

// warm builds the first overview at startup so the first page load is instant.
func (s server) warmInsights() {
	s.insight.mu.Lock()
	s.insight.startRefreshLocked(func(ctx context.Context) (insightSummary, error) { return s.buildInsights(ctx, "") })
	s.insight.mu.Unlock()
}

func (s server) insightBuilder(ip string) func(context.Context) (insightSummary, error) {
	if s.insightBuild != nil {
		return s.insightBuild
	}
	return func(ctx context.Context) (insightSummary, error) { return s.buildInsights(ctx, ip) }
}

// cachedInsights never waits for restic: it returns the last overview (and
// starts a background rebuild when it is stale), or nil when nothing has been
// built yet; the caller then decides whether to build and wait.
func (s server) cachedInsights(build func(context.Context) (insightSummary, error)) *insightSummary {
	cache := s.insight
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if cache.summary == nil {
		return nil
	}
	if cache.dirty || time.Since(cache.at) >= insightCacheTTL {
		cache.startRefreshLocked(build)
	}
	summary := *cache.summary
	summary.Cached = true
	summary.Refreshing = cache.inflight != nil
	return &summary
}

func (s server) insights(c *gin.Context) {
	refresh := c.Query("refresh") == "1"
	build := s.insightBuilder(clientIP(c))
	cache := s.insight
	if !refresh {
		if summary := s.cachedInsights(build); summary != nil {
			ok(c, *summary)
			return
		}
	}
	cache.mu.Lock()
	if refresh && cache.inflight == nil {
		cache.dirty = true
	}
	done := cache.startRefreshLocked(build)
	cache.mu.Unlock()
	select {
	case <-done:
	case <-c.Request.Context().Done():
		return
	}
	cache.mu.Lock()
	if cache.summary == nil {
		cache.mu.Unlock()
		fail(c, http.StatusInternalServerError, "INSIGHTS_FAILED", "分析数据读取失败。")
		return
	}
	summary := *cache.summary
	summary.Refreshing = cache.inflight != nil
	cache.mu.Unlock()
	ok(c, summary)
}

func (s server) buildInsights(ctx context.Context, ip string) (insightSummary, error) {
	items, err := s.repos.List(ctx)
	if err != nil {
		return insightSummary{}, err
	}
	policy := s.staleSettings(ctx)
	now := time.Now().UTC()
	type result struct {
		repository repositories.Repository
		snapshots  []snapshot
		err        error
		stats      *repositoryStats
		statsErr   string
	}
	results := make([]result, len(items))
	semaphore := make(chan struct{}, insightConcurrency)
	var wg sync.WaitGroup
	for index, item := range items {
		wg.Add(1)
		go func(index int, item repositories.Repository) {
			defer wg.Done()
			semaphore <- struct{}{}
			defer func() { <-semaphore }()
			repoCtx, cancel := context.WithTimeout(ctx, insightRepoTimeout)
			defer cancel()
			out := result{repository: item}
			repository, err := s.repos.GetPrivate(repoCtx, item.ID)
			if err != nil {
				out.err = errors.New("仓库配置读取失败")
				results[index] = out
				return
			}
			out.snapshots, out.err = s.querySnapshots(repoCtx, repository)
			if out.err == nil {
				if stats, cached := s.insight.cachedStats(item.ID); cached {
					out.stats = &stats
				} else if stats, err := s.queryRepositoryStats(repoCtx, repository); err == nil {
					s.insight.storeStats(item.ID, stats)
					out.stats = &stats
				} else {
					out.statsErr = err.Error()
				}
			}
			results[index] = out
		}(index, item)
	}
	wg.Wait()

	summary := insightSummary{RepositoryCount: len(items), StaleHours: policy.DefaultHours, GeneratedAt: now,
		Repositories: []repositoryInsight{}, Failures: []gin.H{}}
	hosts := map[string]insightItem{}
	tags := map[string]insightItem{}
	paths := map[string]insightItem{}
	for _, out := range results {
		threshold := policy.hoursFor(out.repository.ID)
		entry := repositoryInsight{ID: out.repository.ID, Name: out.repository.Name, Backend: out.repository.Backend, StaleHours: threshold,
			Stats: out.stats, StatsError: out.statsErr}
		if out.err != nil {
			s.audit.RecordFrom(ip, "repository", "query_insights", "failed", "repository_id", out.repository.ID, "repository", out.repository.Name, "code", "SNAPSHOT_QUERY_FAILED")
			entry.Error = out.err.Error()
			summary.Failures = append(summary.Failures, gin.H{"repository": out.repository.Name, "error": out.err.Error()})
			summary.Repositories = append(summary.Repositories, entry)
			continue
		}
		if out.stats != nil {
			summary.TotalSize += out.stats.TotalSize
		}
		entry.SnapshotCount = len(out.snapshots)
		summary.SnapshotCount += len(out.snapshots)
		for _, item := range out.snapshots {
			parsed, err := time.Parse(time.RFC3339Nano, item.Time)
			if err != nil {
				continue
			}
			if entry.LastBackup == nil || parsed.After(*entry.LastBackup) {
				latest := parsed
				entry.LastBackup = &latest
			}
			remember(hosts, item.Hostname, parsed, threshold)
			for _, tag := range item.Tags {
				remember(tags, tag, parsed, threshold)
			}
			for _, path := range item.Paths {
				remember(paths, path, parsed, threshold)
			}
		}
		if entry.LastBackup != nil {
			entry.AgeHours = now.Sub(*entry.LastBackup).Hours()
			entry.Stale = entry.AgeHours > threshold
		} else {
			entry.Stale = true
		}
		summary.Repositories = append(summary.Repositories, entry)
	}
	summary.Hosts = finalizeItems(hosts, now)
	summary.Tags = finalizeItems(tags, now)
	summary.Paths = finalizeItems(paths, now)
	return summary, nil
}

// remember keeps the newest backup per key. When the same host/tag/path lives
// in several repositories, the most lenient threshold wins.
func remember(items map[string]insightItem, key string, at time.Time, threshold float64) {
	key = strings.TrimSpace(key)
	if key == "" {
		return
	}
	existing, ok := items[key]
	if !ok {
		items[key] = insightItem{Name: key, LastBackup: at, StaleHours: threshold}
		return
	}
	if at.After(existing.LastBackup) {
		existing.LastBackup = at
	}
	if threshold > existing.StaleHours {
		existing.StaleHours = threshold
	}
	items[key] = existing
}

func finalizeItems(items map[string]insightItem, now time.Time) []insightItem {
	result := make([]insightItem, 0, len(items))
	for _, item := range items {
		item.AgeHours = now.Sub(item.LastBackup).Hours()
		item.Stale = item.AgeHours > item.StaleHours
		result = append(result, item)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].AgeHours > result[j].AgeHours })
	return result
}

// queryRepositoryStats reads pack sizes from the index only (no data download).
func (s server) queryRepositoryStats(ctx context.Context, repository repositories.Repository) (repositoryStats, error) {
	repoURL, env, err := s.resticAccess(ctx, repository)
	if err != nil {
		return repositoryStats{}, err
	}
	cmd := exec.CommandContext(ctx, "restic", "-r", repoURL, "--no-lock", "stats", "--mode", "raw-data", "--json")
	cmd.Env = env
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return repositoryStats{}, errors.New("restic stats 执行失败")
	}
	var raw struct {
		TotalSize             int64   `json:"total_size"`
		TotalUncompressedSize int64   `json:"total_uncompressed_size"`
		CompressionRatio      float64 `json:"compression_ratio"`
		SnapshotsCount        int     `json:"snapshots_count"`
	}
	output := stdout.Bytes()
	if index := bytes.LastIndexByte(bytes.TrimSpace(output), '\n'); index >= 0 {
		output = output[index+1:]
	}
	if err := json.Unmarshal(bytes.TrimSpace(output), &raw); err != nil {
		return repositoryStats{}, errors.New("restic stats JSON 解析失败")
	}
	return repositoryStats{TotalSize: raw.TotalSize, UncompressedSize: raw.TotalUncompressedSize, CompressionRatio: raw.CompressionRatio,
		SnapshotCount: raw.SnapshotsCount, CheckedAt: time.Now().UTC()}, nil
}

func (policy staleSettings) hoursFor(repositoryID string) float64 {
	if hours, ok := policy.Repositories[repositoryID]; ok && hours > 0 {
		return hours
	}
	return policy.DefaultHours
}

func (s server) staleSettings(ctx context.Context) staleSettings {
	policy := staleSettings{DefaultHours: defaultStaleHours, Repositories: map[string]float64{}}
	items, err := s.settings.List(ctx)
	if err != nil {
		return policy
	}
	for _, item := range items {
		if item.Key == staleSettingsKey {
			var stored staleSettings
			if json.Unmarshal([]byte(item.Value), &stored) == nil {
				if validStaleHours(stored.DefaultHours) {
					policy.DefaultHours = stored.DefaultHours
				}
				for id, hours := range stored.Repositories {
					if validStaleHours(hours) {
						policy.Repositories[id] = hours
					}
				}
			}
		}
	}
	return policy
}

func validStaleHours(hours float64) bool {
	return hours >= minStaleHours && hours <= maxStaleHours
}

func (s server) exportStaleHours(ctx context.Context, items []repositories.Repository) *staleHoursExport {
	policy := s.staleSettings(ctx)
	names := map[string]string{}
	for _, item := range items {
		names[item.ID] = item.Name
	}
	export := &staleHoursExport{DefaultHours: policy.DefaultHours, Repositories: map[string]float64{}}
	for id, hours := range policy.Repositories {
		if name, ok := names[id]; ok {
			export.Repositories[name] = hours
		}
	}
	return export
}

// restoreStaleHours maps name-keyed thresholds onto current repository IDs.
// Packs without the section reset thresholds to the default, matching the
// "restore to exported state" semantics of formatVersion 2.
func (s server) restoreStaleHours(ctx context.Context, export *staleHoursExport) error {
	policy := staleSettings{DefaultHours: defaultStaleHours, Repositories: map[string]float64{}}
	if export != nil {
		if validStaleHours(export.DefaultHours) {
			policy.DefaultHours = export.DefaultHours
		}
		items, err := s.repos.List(ctx)
		if err != nil {
			return errors.New("仓库配置读取失败")
		}
		for _, item := range items {
			if hours, ok := export.Repositories[item.Name]; ok && validStaleHours(hours) {
				policy.Repositories[item.ID] = hours
			}
		}
	}
	raw, _ := json.Marshal(policy)
	if err := s.settings.Upsert(ctx, staleSettingsKey, string(raw), false); err != nil {
		return errors.New("过期阈值恢复失败")
	}
	return nil
}

func (s server) getStaleSettings(c *gin.Context) {
	ok(c, s.staleSettings(c.Request.Context()))
}

func (s server) setStaleSettings(c *gin.Context) {
	var request staleSettings
	if err := c.ShouldBindJSON(&request); err != nil {
		fail(c, http.StatusBadRequest, "INVALID_JSON", "Invalid JSON request body.")
		return
	}
	if !validStaleHours(request.DefaultHours) {
		fail(c, http.StatusBadRequest, "INVALID_STALE_HOURS", "过期阈值必须在 1 到 8784 小时之间。")
		return
	}
	existing, err := s.repos.List(c.Request.Context())
	if err != nil {
		fail(c, http.StatusInternalServerError, "REPOSITORY_LIST_FAILED", "仓库列表读取失败。")
		return
	}
	known := map[string]bool{}
	for _, item := range existing {
		known[item.ID] = true
	}
	clean := staleSettings{DefaultHours: request.DefaultHours, Repositories: map[string]float64{}}
	for id, hours := range request.Repositories {
		if !known[id] || hours == 0 {
			continue
		}
		if !validStaleHours(hours) {
			fail(c, http.StatusBadRequest, "INVALID_STALE_HOURS", "过期阈值必须在 1 到 8784 小时之间。")
			return
		}
		clean.Repositories[id] = hours
	}
	raw, _ := json.Marshal(clean)
	if err := s.settings.Upsert(c.Request.Context(), staleSettingsKey, string(raw), false); err != nil {
		fail(c, http.StatusInternalServerError, "SETTINGS_SAVE_FAILED", "过期阈值保存失败。")
		return
	}
	s.insight.invalidate()
	s.recordRequest(c, "settings", "update_stale_hours", "success", "default_hours", strconv.FormatFloat(clean.DefaultHours, 'f', -1, 64),
		"overrides", strconv.Itoa(len(clean.Repositories)))
	ok(c, clean)
}
