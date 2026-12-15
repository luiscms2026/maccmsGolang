// Package t49 is the D10 「采集内容匹配条件与去重优先级」 integration (联调)
// slice for the collect-ingest dedup boundary. It validates the already-built,
// read-only service/collect/dedupe package against a realistic in-memory
// persistence fixture that models the still-unbuilt GORM repository adapter:
//
//   - only non-recycled rows participate (v11 findExisting whereNull('recycled_at'));
//   - each candidate's actor/director name sets are resolved from `vod_person`
//     (role 1 = actor, role 2 = director) exactly as v11 actorMatchedIds /
//     directorMatchedIds read them;
//   - the adapter hands the dedupe package rows that are NOT pre-matched — the
//     matcher applies the inrule conditions and the lowest-id tie-break itself.
//
// No database, cache, network or external service is touched; every row and
// person record is synthetic. The GORM adapter is out of scope here (it belongs
// to the ingest pipeline wiring, still pending); Repo below is the contract
// double that will be replaced by it, and it resolves people/recycle state the
// same way the final adapter must, so the dedupe matcher's contract is exercised
// end-to-end through its public API (black-box, unlike the package's own unit
// tests which use a pre-baked double).
package t49

import (
	"context"
	"errors"
	"sort"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/dedupe"
)

// PersonRole mirrors v11 vod_person.role (1 = actor, 2 = director).
type PersonRole int

const (
	RoleActor    PersonRole = 1
	RoleDirector PersonRole = 2
)

// Person is one vod_person row.
type Person struct {
	VodID int64
	Role  PersonRole
	Name  string
}

// Content is one vod/art/manga table row as the GORM adapter reads it for the
// dedup boundary. RecycledAt non-nil means recycled_at IS NOT NULL, i.e. the
// row is excluded from candidates (v11 whereNull('recycled_at')).
type Content struct {
	ID         int64
	Name       string
	TypeID     int64
	Year       int
	Area       string
	Lang       string
	DoubanID   int64
	RecycledAt *int64
}

// Repo is the in-memory fixture implementing dedupe.Repository. It is the
// contract double for the GORM adapter: it filters recycled rows and resolves
// each candidate's Actors (role 1) / Directors (role 2) from the person table
// before handing the rows to dedupe.FindExisting.
type Repo struct {
	contents map[dedupe.Mid][]Content
	people   map[int64][]Person
}

// NewRepo returns an empty fixture.
func NewRepo() *Repo {
	return &Repo{
		contents: map[dedupe.Mid][]Content{},
		people:   map[int64][]Person{},
	}
}

// AddContent appends one vod/art/manga row to the fixture.
func (r *Repo) AddContent(mid dedupe.Mid, c Content) {
	r.contents[mid] = append(r.contents[mid], c)
}

// AddPerson appends one vod_person row to the fixture.
func (r *Repo) AddPerson(p Person) {
	r.people[p.VodID] = append(r.people[p.VodID], p)
}

// Candidates implements dedupe.Repository.
func (r *Repo) Candidates(_ context.Context, mid dedupe.Mid) ([]dedupe.Row, error) {
	out := make([]dedupe.Row, 0, len(r.contents[mid]))
	for _, c := range r.contents[mid] {
		if c.RecycledAt != nil {
			continue
		}
		actors, directors := r.personNames(c.ID)
		out = append(out, dedupe.Row{
			ID:        c.ID,
			Name:      c.Name,
			TypeID:    c.TypeID,
			Year:      c.Year,
			Area:      c.Area,
			Lang:      c.Lang,
			DoubanID:  c.DoubanID,
			Actors:    actors,
			Directors: directors,
		})
	}
	// v11 order('id','asc'): the adapter returns candidates in id order.
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// personNames resolves the distinct actor (role 1) and director (role 2) name
// sets for one vod_id, mirroring the v11 person-table lookups.
func (r *Repo) personNames(vodID int64) (actors, directors []string) {
	var a, d []string
	for _, p := range r.people[vodID] {
		switch p.Role {
		case RoleActor:
			a = append(a, p.Name)
		case RoleDirector:
			d = append(d, p.Name)
		}
	}
	return distinctSorted(a), distinctSorted(d)
}

func distinctSorted(names []string) []string {
	seen := make(map[string]struct{}, len(names))
	out := make([]string, 0, len(names))
	for _, n := range names {
		if _, ok := seen[n]; ok {
			continue
		}
		seen[n] = struct{}{}
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// errRepo is a Repository double that always fails, to assert error propagation
// across the boundary.
type errRepo struct{ err error }

func (e errRepo) Candidates(context.Context, dedupe.Mid) ([]dedupe.Row, error) {
	return nil, e.err
}

// ts returns a non-nil pointer for the RecycledAt marker.
func ts(v int64) *int64 { return &v }

// TestD10 is the domain-10 integration entry for the dedup/matching slice
// (v11 CollectIngestService::findExisting). It drives the read-only dedupe
// package through its public FindExisting API with a fixture that resolves the
// persistence facts (recycle state + vod_person roles) the way the final GORM
// adapter will.
func TestD10(t *testing.T) {
	t.Run("G03", func(t *testing.T) {
		t.Run("vod_name_fallback_lowest_id", testVodNameFallback)
		t.Run("vod_conditions_and", testVodConditionsAnd)
		t.Run("vod_actor_any_role1", testVodActorAny)
		t.Run("vod_director_exact_role2", testVodDirectorExact)
		t.Run("vod_fg_or", testVodFGOr)
		t.Run("recycled_rows_excluded", testRecycledExcluded)
		t.Run("art_name_plus_type", testArtNameType)
		t.Run("manga_name_only", testMangaNameOnly)
		t.Run("no_match", testNoMatch)
		t.Run("repo_error_propagates", testRepoError)
	})
}

// find is a small helper: call dedupe.FindExisting and return the matched id or
// -1 when not found (tests assert found separately).
func find(t *testing.T, repo dedupe.Repository, mid dedupe.Mid, inrule []string, typeID int64, name string, year int, item dedupe.Item) (int64, bool, error) {
	t.Helper()
	row, found, err := dedupe.FindExisting(context.Background(), repo, mid, inrule, typeID, name, year, item)
	if err != nil || !found {
		return -1, found, err
	}
	return row.ID, true, nil
}

func testVodNameFallback(t *testing.T) {
	r := NewRepo()
	for _, id := range []int64{5, 2, 9} {
		r.AddContent(dedupe.MidVod, Content{ID: id, Name: "片名", TypeID: 7})
	}
	// Empty inrule: no condition forms, v11 falls back to name, lowest id wins.
	got, found, err := find(t, r, dedupe.MidVod, nil, 7, "片名", 0, dedupe.Item{})
	if err != nil || !found {
		t.Fatalf("find = (%d,%v,%v), want (2,true,nil)", got, found, err)
	}
	if got != 2 {
		t.Fatalf("lowest id = %d, want 2", got)
	}
}

func testVodConditionsAnd(t *testing.T) {
	r := NewRepo()
	// Two full matches (id 2 and 5), one year-mismatch, one douban-mismatch.
	r.AddContent(dedupe.MidVod, Content{ID: 1, Name: "片名", TypeID: 7, Year: 2025, Area: "大陆", Lang: "国语", DoubanID: 123})
	r.AddContent(dedupe.MidVod, Content{ID: 2, Name: "片名", TypeID: 7, Year: 2024, Area: "大陆", Lang: "国语", DoubanID: 123})
	r.AddContent(dedupe.MidVod, Content{ID: 3, Name: "片名", TypeID: 7, Year: 2024, Area: "大陆", Lang: "国语", DoubanID: 456})
	r.AddContent(dedupe.MidVod, Content{ID: 5, Name: "片名", TypeID: 7, Year: 2024, Area: "大陆", Lang: "国语", DoubanID: 123})

	item := dedupe.Item{Area: "大陆", Lang: "国语", DoubanID: "123"}
	got, found, err := find(t, r, dedupe.MidVod, []string{"a", "b", "c", "d", "e", "h"}, 7, "片名", 2024, item)
	if err != nil || !found {
		t.Fatalf("find = (%d,%v,%v), want (2,true,nil)", got, found, err)
	}
	if got != 2 {
		t.Fatalf("matched id = %d, want 2 (lowest of the two full matches)", got)
	}
}

func testVodActorAny(t *testing.T) {
	r := NewRepo()
	// role 1 = actor. id 10 has actor 张三, id 20 has actor 王五.
	r.AddContent(dedupe.MidVod, Content{ID: 10, Name: "片名"})
	r.AddContent(dedupe.MidVod, Content{ID: 20, Name: "片名"})
	r.AddPerson(Person{VodID: 10, Role: RoleActor, Name: "张三"})
	r.AddPerson(Person{VodID: 10, Role: RoleActor, Name: "李四"})
	r.AddPerson(Person{VodID: 20, Role: RoleActor, Name: "王五"})

	got, found, err := find(t, r, dedupe.MidVod, []string{"f"}, 0, "", 0, dedupe.Item{Actor: "张三"})
	if err != nil || !found {
		t.Fatalf("find = (%d,%v,%v), want (10,true,nil)", got, found, err)
	}
	if got != 10 {
		t.Fatalf("matched id = %d, want 10 (actor-any via role 1)", got)
	}
}

func testVodDirectorExact(t *testing.T) {
	r := NewRepo()
	// role 2 = director. id 5 matches with reversed order; id 10 matches;
	// id 20 is a subset, id 30 a superset — neither may match.
	r.AddContent(dedupe.MidVod, Content{ID: 5, Name: "片名"})
	r.AddContent(dedupe.MidVod, Content{ID: 10, Name: "片名"})
	r.AddContent(dedupe.MidVod, Content{ID: 20, Name: "片名"})
	r.AddContent(dedupe.MidVod, Content{ID: 30, Name: "片名"})
	r.AddPerson(Person{VodID: 5, Role: RoleDirector, Name: "赵六"})
	r.AddPerson(Person{VodID: 5, Role: RoleDirector, Name: "王五"})
	r.AddPerson(Person{VodID: 10, Role: RoleDirector, Name: "王五"})
	r.AddPerson(Person{VodID: 10, Role: RoleDirector, Name: "赵六"})
	r.AddPerson(Person{VodID: 20, Role: RoleDirector, Name: "王五"})
	r.AddPerson(Person{VodID: 30, Role: RoleDirector, Name: "王五"})
	r.AddPerson(Person{VodID: 30, Role: RoleDirector, Name: "赵六"})
	r.AddPerson(Person{VodID: 30, Role: RoleDirector, Name: "钱七"})

	got, found, err := find(t, r, dedupe.MidVod, []string{"g"}, 0, "", 0, dedupe.Item{Director: "王五,赵六"})
	if err != nil || !found {
		t.Fatalf("find = (%d,%v,%v), want (5,true,nil)", got, found, err)
	}
	if got != 5 {
		t.Fatalf("matched id = %d, want 5 (order-insensitive exact director set)", got)
	}
}

func testVodFGOr(t *testing.T) {
	r := NewRepo()
	// f+g together: director-set-equal OR any-actor-hit. id 10 matches via
	// actor, id 20 via director, id 30 matches neither.
	r.AddContent(dedupe.MidVod, Content{ID: 10, Name: "片名"})
	r.AddContent(dedupe.MidVod, Content{ID: 20, Name: "片名"})
	r.AddContent(dedupe.MidVod, Content{ID: 30, Name: "片名"})
	r.AddPerson(Person{VodID: 10, Role: RoleActor, Name: "张三"})
	r.AddPerson(Person{VodID: 10, Role: RoleDirector, Name: "其他"})
	r.AddPerson(Person{VodID: 20, Role: RoleDirector, Name: "钱七"})
	r.AddPerson(Person{VodID: 30, Role: RoleActor, Name: "李四"})
	r.AddPerson(Person{VodID: 30, Role: RoleDirector, Name: "其他"})

	got, found, err := find(t, r, dedupe.MidVod, []string{"f", "g"}, 0, "", 0, dedupe.Item{Actor: "张三", Director: "钱七"})
	if err != nil || !found {
		t.Fatalf("find = (%d,%v,%v), want (10,true,nil)", got, found, err)
	}
	if got != 10 {
		t.Fatalf("matched id = %d, want 10 (lowest of actor-hit and director-hit)", got)
	}
}

func testRecycledExcluded(t *testing.T) {
	r := NewRepo()
	// id 1 has the matching name but is recycled; id 2 is live. Recycled rows
	// must not participate even though they carry a lower id.
	r.AddContent(dedupe.MidVod, Content{ID: 1, Name: "片名", RecycledAt: ts(1700000000)})
	r.AddContent(dedupe.MidVod, Content{ID: 2, Name: "片名"})

	got, found, err := find(t, r, dedupe.MidVod, []string{"a"}, 0, "片名", 0, dedupe.Item{})
	if err != nil || !found {
		t.Fatalf("find = (%d,%v,%v), want (2,true,nil)", got, found, err)
	}
	if got != 2 {
		t.Fatalf("matched id = %d, want 2 (recycled id 1 excluded)", got)
	}

	// Every matching row recycled: no match at all.
	all := NewRepo()
	all.AddContent(dedupe.MidVod, Content{ID: 1, Name: "片名", RecycledAt: ts(1700000000)})
	_, found, err = find(t, all, dedupe.MidVod, []string{"a"}, 0, "片名", 0, dedupe.Item{})
	if err != nil || found {
		t.Fatalf("all-recycled find = (%v,%v), want (false,nil)", found, err)
	}
}

func testArtNameType(t *testing.T) {
	r := NewRepo()
	r.AddContent(dedupe.MidArt, Content{ID: 1, Name: "文章A", TypeID: 3})
	r.AddContent(dedupe.MidArt, Content{ID: 2, Name: "文章A", TypeID: 4})
	r.AddContent(dedupe.MidArt, Content{ID: 3, Name: "文章B", TypeID: 4})

	// art always matches by name; `b` additionally constrains type_id.
	got, found, err := find(t, r, dedupe.MidArt, []string{"a", "b"}, 4, "文章A", 0, dedupe.Item{})
	if err != nil || !found {
		t.Fatalf("find = (%d,%v,%v), want (2,true,nil)", got, found, err)
	}
	if got != 2 {
		t.Fatalf("matched id = %d, want 2 (name+type)", got)
	}
}

func testMangaNameOnly(t *testing.T) {
	r := NewRepo()
	r.AddContent(dedupe.MidManga, Content{ID: 1, Name: "漫画M"})
	r.AddContent(dedupe.MidManga, Content{ID: 2, Name: "漫画M"})

	// Empty inrule for manga: name only, lowest id wins.
	got, found, err := find(t, r, dedupe.MidManga, nil, 0, "漫画M", 0, dedupe.Item{})
	if err != nil || !found {
		t.Fatalf("find = (%d,%v,%v), want (1,true,nil)", got, found, err)
	}
	if got != 1 {
		t.Fatalf("matched id = %d, want 1", got)
	}
}

func testNoMatch(t *testing.T) {
	r := NewRepo()
	r.AddContent(dedupe.MidVod, Content{ID: 1, Name: "片名", TypeID: 7})
	_, found, err := find(t, r, dedupe.MidVod, []string{"a"}, 7, "不存在", 0, dedupe.Item{})
	if err != nil || found {
		t.Fatalf("find = (%v,%v), want (false,nil)", found, err)
	}
}

func testRepoError(t *testing.T) {
	want := errors.New("boom")
	_, found, err := find(t, errRepo{err: want}, dedupe.MidVod, []string{"a"}, 0, "片名", 0, dedupe.Item{})
	if !errors.Is(err, want) {
		t.Fatalf("err = %v, want %v", err, want)
	}
	if found {
		t.Fatalf("found = true, want false on repository error")
	}
}
