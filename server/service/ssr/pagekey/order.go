package pagekey

import (
	"slices"
	"strings"
)

// NormalizeList applies ContentListQuery::normalizeV10ListParams to a private
// scalar map before validation, canonical generation or cache key selection.
func NormalizeList(q map[string]string) {
	if dir := strings.ToLower(strings.TrimSpace(q["order"])); dir == "asc" || dir == "desc" {
		if _, ok := q["sort"]; !ok {
			q["sort"] = dir
		}
		delete(q, "order")
	}
	if by := strings.ToLower(strings.TrimSpace(q["by"])); by != "" {
		switch by {
		case "time", "time_add", "id", "hits", "hits_day", "hits_week", "hits_month", "score", "up", "down", "level", "duration", "episodes", "rnd":
		default:
			by = "time"
		}
		q["order"] = by
		delete(q, "by")
	}
}

// ListParams folds repeated scalars like PHP before normalizing v10 sorting.
func ListParams(raw map[string][]string) map[string]string {
	q := make(map[string]string, len(raw))
	for key, values := range raw {
		if len(values) > 0 {
			q[key] = values[len(values)-1]
		}
	}
	NormalizeList(q)
	return q
}

// orderParams also covers callers of Gate.Remember with a raw licence.
func orderParams(query map[string]any) map[string]string {
	q := make(map[string]string, 3)
	for _, key := range []string{"by", "order", "sort"} {
		if v, ok := query[key].(string); ok {
			q[key] = v
		}
	}
	NormalizeList(q)
	return q
}

func RandomOrder(query map[string]any, allowed []string) bool {
	return slices.Contains(allowed, "order") && orderParams(query)["order"] == "rnd"
}
