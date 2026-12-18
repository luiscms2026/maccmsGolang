package suggest

import "context"

// Title is one visible movie-title candidate (v11 `field('id, name')`).
type Title struct {
	ID   int32
	Name string
}

// TitleFinder is the persistence boundary for the title prefix query. The
// integrator implements it against the vod table: rows with status=1 and
// recycled_at IS NULL, whose name starts with prefix (SQL LIKE, the prefix
// escaped for % _ \), excluding rows under a disabled type (v11
// TypeVisibilityService::excludeDisabled), ordered by hits DESC, id DESC,
// limited to limit. Tests use an in-memory implementation.
type TitleFinder interface {
	Titles(ctx context.Context, prefix string, limit int) ([]Title, error)
}

// HotWordProvider supplies the two hot-word sources the service merges
// (v11 SearchService::configHotWords / hotWords):
//
//   - ConfigHotWords returns the admin manual words (legacy.search_hot) after
//     comma-splitting and XSS cleaning, order preserved, not de-duplicated.
//   - HotWords returns the log-aggregated search_query_log keywords (limit,
//     days), keywords only. It returns an error when search is disabled or the
//     query fails; the service then uses config words only (v11 catch
//     Throwable).
type HotWordProvider interface {
	ConfigHotWords(ctx context.Context) ([]string, error)
	HotWords(ctx context.Context, limit, days int) ([]string, error)
}
