package meilisync

import "fmt"

// Mid constants for the seven content types indexable into Meili, mirroring
// v11 MeiliMid (authoritative, do not change):
// 1=vod 2=art 3=topic 8=actor 9=role 11=website 12=manga.
const (
	MidVod     = 1
	MidArt     = 2
	MidTopic   = 3
	MidActor   = 8
	MidRole    = 9
	MidWebsite = 11
	MidManga   = 12
)

// tableByMid maps mid to the master table name (v11 MeiliMid::TABLE_BY_MID).
var tableByMid = map[int]string{
	MidVod:     "vod",
	MidArt:     "art",
	MidTopic:   "topic",
	MidActor:   "actor",
	MidRole:    "role",
	MidWebsite: "website",
	MidManga:   "manga",
}

// midByTable is the inverse of tableByMid (v11 MeiliMid::MID_BY_TABLE).
var midByTable = map[string]int{
	"vod": MidVod, "art": MidArt, "topic": MidTopic, "actor": MidActor,
	"role": MidRole, "website": MidWebsite, "manga": MidManga,
}

// allMids lists the seven modules in a stable order for full-reindex iteration
// (v11 MeiliMid::all traversal order).
var allMids = []int{MidVod, MidArt, MidTopic, MidActor, MidRole, MidWebsite, MidManga}

// IsKnownMid reports whether mid is one of the seven indexable content modules.
func IsKnownMid(mid int) bool {
	_, ok := tableByMid[mid]
	return ok
}

// TableForMid returns the master table name for mid and whether mid is known.
func TableForMid(mid int) (string, bool) {
	t, ok := tableByMid[mid]
	return t, ok
}

// MidForTable returns the mid for a master table name, or 0 when unknown.
func MidForTable(table string) int {
	return midByTable[table]
}

// AllMids returns the seven content mids in a stable order. Treat it as
// read-only.
func AllMids() []int {
	return append([]int(nil), allMids...)
}

// DocumentID is the Meili document primary key `"{mid}_{rid}"`, mirroring v11
// MeiliMid::documentId — the key must distinguish "the same numeric id under
// different modules" because all seven types share one index.
func DocumentID(mid, rid int) string {
	return fmt.Sprintf("%d_%d", mid, rid)
}
