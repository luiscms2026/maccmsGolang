// Package menus 在 GVA 既有菜单数据之上，构建「角色可见菜单树」，并把因父链断裂而
// 无法从根到达的已授权菜单（孤儿）显式返回，而不是像 GVA MenuService.GetMenuTree
// 那样静默丢弃。
//
// 设计要点（对齐 docs/reference/domains/01-admin.md 与
// server/service/system/sys_menu.go 的 getMenuTreeMap/getChildrenList）：
//
//   - 复用 GVA 既有菜单模型 system.SysBaseMenu，不新建第二套菜单实体、不改公共文件；
//   - 不重复建模「角色→菜单」的查询：GVA MenuService.getMenuTreeMap 已经把角色的
//     sys_authority_menus 关联展开为已授权菜单行，本包只负责「由这些已授权行构建树并
//     识别孤儿」这一纯函数切片（待联调：由接线方把 getMenuTreeMap 的已授权行喂给
//     BuildTree，替换其静默丢弃孤儿的 getChildrenList 逻辑）；
//   - 孤儿判定：已授权菜单若其父链在已授权集合内无法回溯到 ParentId==0 的根（父菜单
//     未授权、父菜单不存在或父链成环），则该菜单不可见，归入 Orphans，由调用方决定
//     修补（补挂祖先）或上报，本包不臆造自动修补规则；
//   - Hidden 菜单仍保留在树中，可见性过滤是前端的职责（与 GVA 动态路由行为一致）。
package menus

import (
	"sort"

	"github.com/flipped-aurora/gin-vue-admin/server/model/system"
)

// Result 是构建角色可见菜单树的输出。
type Result struct {
	// Tree 是角色真正可见的菜单树：从根（ParentId == 0）可达的已授权菜单，
	// Children 逐层填充，每层按 (Sort, ID) 稳定排序。
	Tree []system.SysBaseMenu
	// Orphans 是已授权但因父链断裂无法从根到达的菜单，按 ID 排序。
	Orphans []system.SysBaseMenu
}

// BuildTree 由一份已授权的 GVA 菜单行构建角色可见树并识别孤儿。
// 入参即 GVA MenuService.getMenuTreeMap 为某角色加载出的已授权菜单行
// （system.SysBaseMenu），每个元素都视为已授权。ParentId == 0 的菜单为根；
// 父链无法回溯到根的菜单归入 Orphans。重复 ID 收敛为单节点；BuildTree 不修改
// 入参切片。
func BuildTree(granted []system.SysBaseMenu) *Result {
	byID := make(map[uint]system.SysBaseMenu, len(granted))
	for _, m := range granted {
		byID[m.ID] = m
	}

	childrenOf := make(map[uint][]uint)
	var roots []uint
	for id, m := range byID {
		if m.ParentId == 0 {
			roots = append(roots, id)
		} else {
			childrenOf[m.ParentId] = append(childrenOf[m.ParentId], id)
		}
	}

	// 可达性：从根 BFS。每个节点至多一个父节点，根可达子图必为森林（无环），
	// 普通遍历即可终止；已授权但未到达的节点即孤儿。
	reached := make(map[uint]bool)
	queue := append([]uint(nil), roots...)
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		if reached[id] {
			continue
		}
		reached[id] = true
		queue = append(queue, childrenOf[id]...)
	}

	sortMenuIDs(roots, byID)
	tree := make([]system.SysBaseMenu, 0, len(roots))
	for _, r := range roots {
		tree = append(tree, buildNode(r, byID, childrenOf))
	}

	orphans := make([]system.SysBaseMenu, 0)
	for id, m := range byID {
		if !reached[id] {
			orphans = append(orphans, m)
		}
	}
	sort.Slice(orphans, func(i, j int) bool { return orphans[i].ID < orphans[j].ID })

	return &Result{Tree: tree, Orphans: orphans}
}

// buildNode 递归构建单个菜单节点，其子节点按 (Sort, ID) 稳定排序。
func buildNode(id uint, byID map[uint]system.SysBaseMenu, childrenOf map[uint][]uint) system.SysBaseMenu {
	node := byID[id]
	kids := append([]uint(nil), childrenOf[id]...)
	sortMenuIDs(kids, byID)
	for _, kid := range kids {
		node.Children = append(node.Children, buildNode(kid, byID, childrenOf))
	}
	return node
}

// sortMenuIDs 按 (Sort, ID) 稳定排序一组菜单 ID。
func sortMenuIDs(ids []uint, byID map[uint]system.SysBaseMenu) {
	sort.Slice(ids, func(i, j int) bool {
		a, b := byID[ids[i]], byID[ids[j]]
		if a.Sort != b.Sort {
			return a.Sort < b.Sort
		}
		return ids[i] < ids[j]
	})
}
