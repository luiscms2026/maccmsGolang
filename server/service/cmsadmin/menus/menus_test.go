package menus

import (
	"reflect"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/global"
	"github.com/flipped-aurora/gin-vue-admin/server/model/system"
)

// m 构造一个仅含树构建所需字段的合成菜单。
func m(id, parent uint, sort int, name string) system.SysBaseMenu {
	return system.SysBaseMenu{
		GVA_MODEL: global.GVA_MODEL{ID: id},
		ParentId:  parent,
		Path:      name,
		Name:      name,
		Sort:      sort,
		Meta:      system.Meta{Title: name},
	}
}

// idsOf 提取菜单列表的 ID 序列，便于断言树结构。
func idsOf(menus []system.SysBaseMenu) []uint {
	out := make([]uint, len(menus))
	for i, mm := range menus {
		out[i] = mm.ID
	}
	return out
}

func TestBuildTreeEmpty(t *testing.T) {
	res := BuildTree(nil)
	if len(res.Tree) != 0 {
		t.Fatalf("Tree = %v, want empty", idsOf(res.Tree))
	}
	if len(res.Orphans) != 0 {
		t.Fatalf("Orphans = %v, want empty", idsOf(res.Orphans))
	}
}

func TestBuildTreeSingleRoot(t *testing.T) {
	res := BuildTree([]system.SysBaseMenu{m(1, 0, 5, "dashboard")})
	if got := idsOf(res.Tree); !reflect.DeepEqual(got, []uint{1}) {
		t.Fatalf("Tree = %v, want [1]", got)
	}
	if len(res.Tree[0].Children) != 0 {
		t.Fatalf("root children = %v, want empty", idsOf(res.Tree[0].Children))
	}
	if len(res.Orphans) != 0 {
		t.Fatalf("Orphans = %v, want empty", idsOf(res.Orphans))
	}
}

func TestBuildTreeNestedAndSorted(t *testing.T) {
	granted := []system.SysBaseMenu{
		m(1, 0, 10, "dashboard"),
		m(3, 1, 0, "child-a"),
		m(2, 1, 1, "child-b"),
		m(4, 3, 0, "grandchild"),
	}
	res := BuildTree(granted)

	if got := idsOf(res.Tree); !reflect.DeepEqual(got, []uint{1}) {
		t.Fatalf("Tree roots = %v, want [1]", got)
	}
	root := res.Tree[0]
	// 子节点按 Sort 升序：child-a(sort 0) 先于 child-b(sort 1)。
	if got := idsOf(root.Children); !reflect.DeepEqual(got, []uint{3, 2}) {
		t.Fatalf("children = %v, want [3 2]", got)
	}
	// 孙节点挂在 child-a 下。
	if got := idsOf(root.Children[0].Children); !reflect.DeepEqual(got, []uint{4}) {
		t.Fatalf("grandchildren = %v, want [4]", got)
	}
	if len(res.Orphans) != 0 {
		t.Fatalf("Orphans = %v, want empty", idsOf(res.Orphans))
	}
}

func TestBuildTreeMultipleRootsSortedBySort(t *testing.T) {
	granted := []system.SysBaseMenu{
		m(2, 0, 30, "z-root"),
		m(1, 0, 10, "a-root"),
		m(3, 0, 20, "m-root"),
	}
	res := BuildTree(granted)
	if got := idsOf(res.Tree); !reflect.DeepEqual(got, []uint{1, 3, 2}) {
		t.Fatalf("Tree roots = %v, want [1 3 2]", got)
	}
}

func TestBuildTreeSortTiebreakByID(t *testing.T) {
	granted := []system.SysBaseMenu{
		m(1, 0, 10, "root"),
		m(9, 1, 5, "b"),
		m(4, 1, 5, "a"), // 与 9 同 Sort，按 ID 升序应排前
	}
	res := BuildTree(granted)
	if got := idsOf(res.Tree[0].Children); !reflect.DeepEqual(got, []uint{4, 9}) {
		t.Fatalf("children = %v, want [4 9]", got)
	}
}

func TestBuildTreeOrphanMissingParent(t *testing.T) {
	// 子菜单 2 的父 99 不在已授权集合中（未授权或不存在）。
	granted := []system.SysBaseMenu{
		m(1, 0, 0, "root"),
		m(2, 99, 0, "orphan"),
	}
	res := BuildTree(granted)
	if got := idsOf(res.Tree); !reflect.DeepEqual(got, []uint{1}) {
		t.Fatalf("Tree roots = %v, want [1]", got)
	}
	if got := idsOf(res.Orphans); !reflect.DeepEqual(got, []uint{2}) {
		t.Fatalf("Orphans = %v, want [2]", got)
	}
}

func TestBuildTreeOrphanChain(t *testing.T) {
	// 父 2 未授权，导致其子 3、孙 4 整条链均不可达。
	granted := []system.SysBaseMenu{
		m(1, 0, 0, "root"),
		m(2, 99, 0, "orphan-parent"),
		m(3, 2, 0, "orphan-child"),
		m(4, 3, 0, "orphan-grandchild"),
	}
	res := BuildTree(granted)
	if got := idsOf(res.Tree); !reflect.DeepEqual(got, []uint{1}) {
		t.Fatalf("Tree roots = %v, want [1]", got)
	}
	if got := idsOf(res.Orphans); !reflect.DeepEqual(got, []uint{2, 3, 4}) {
		t.Fatalf("Orphans = %v, want [2 3 4]", got)
	}
}

func TestBuildTreeOrphanCycle(t *testing.T) {
	// 2↔3 成环，无根可达，两者都应判为孤儿且不死循环。
	granted := []system.SysBaseMenu{
		m(1, 0, 0, "root"),
		m(2, 3, 0, "a"),
		m(3, 2, 0, "b"),
	}
	res := BuildTree(granted)
	if got := idsOf(res.Tree); !reflect.DeepEqual(got, []uint{1}) {
		t.Fatalf("Tree roots = %v, want [1]", got)
	}
	if got := idsOf(res.Orphans); !reflect.DeepEqual(got, []uint{2, 3}) {
		t.Fatalf("Orphans = %v, want [2 3]", got)
	}
}

func TestBuildTreeOrphanSelfParent(t *testing.T) {
	granted := []system.SysBaseMenu{
		m(1, 0, 0, "root"),
		m(5, 5, 0, "self"),
	}
	res := BuildTree(granted)
	if got := idsOf(res.Tree); !reflect.DeepEqual(got, []uint{1}) {
		t.Fatalf("Tree roots = %v, want [1]", got)
	}
	if got := idsOf(res.Orphans); !reflect.DeepEqual(got, []uint{5}) {
		t.Fatalf("Orphans = %v, want [5]", got)
	}
}

func TestBuildTreeDuplicateIDsCollapse(t *testing.T) {
	granted := []system.SysBaseMenu{
		m(1, 0, 0, "root"),
		m(1, 0, 1, "root-dup"), // 同 ID 重复，收敛为单节点
	}
	res := BuildTree(granted)
	if got := idsOf(res.Tree); !reflect.DeepEqual(got, []uint{1}) {
		t.Fatalf("Tree roots = %v, want [1]", got)
	}
	if len(res.Tree[0].Children) != 0 {
		t.Fatalf("duplicate ID must collapse, children = %v", idsOf(res.Tree[0].Children))
	}
}

func TestBuildTreeHiddenMenuKept(t *testing.T) {
	hidden := m(1, 0, 0, "hidden-root")
	hidden.Hidden = true
	granted := []system.SysBaseMenu{
		hidden,
		m(2, 1, 0, "child"),
	}
	res := BuildTree(granted)
	if got := idsOf(res.Tree); !reflect.DeepEqual(got, []uint{1}) {
		t.Fatalf("Tree roots = %v, want [1] (hidden kept)", got)
	}
	if !res.Tree[0].Hidden {
		t.Fatal("hidden flag must be preserved")
	}
	if got := idsOf(res.Tree[0].Children); !reflect.DeepEqual(got, []uint{2}) {
		t.Fatalf("children = %v, want [2]", got)
	}
}

func TestBuildTreeDoesNotMutateInput(t *testing.T) {
	granted := []system.SysBaseMenu{
		m(1, 0, 0, "root"),
		m(2, 1, 0, "child"),
	}
	_ = BuildTree(granted)
	if granted[0].Children != nil {
		t.Fatalf("input root.Children mutated: %v", granted[0].Children)
	}
	if granted[1].Children != nil {
		t.Fatalf("input child.Children mutated: %v", granted[1].Children)
	}
	if granted[0].Sort != 0 || granted[1].ParentId != 1 {
		t.Fatal("input fields must be unchanged")
	}
}

func TestBuildTreePreservesFields(t *testing.T) {
	granted := []system.SysBaseMenu{
		{
			GVA_MODEL: global.GVA_MODEL{ID: 1},
			ParentId:  0,
			Path:      "dashboard",
			Name:      "dashboard",
			Hidden:    false,
			Component: "view/dashboard/index.vue",
			Sort:      1,
			Meta:      system.Meta{Title: "仪表盘", Icon: "odometer"},
		},
	}
	res := BuildTree(granted)
	node := res.Tree[0]
	if node.Path != "dashboard" || node.Name != "dashboard" || node.Component != "view/dashboard/index.vue" {
		t.Fatalf("node fields not preserved: %+v", node)
	}
	if node.Meta.Title != "仪表盘" || node.Meta.Icon != "odometer" {
		t.Fatalf("node meta not preserved: %+v", node.Meta)
	}
}
