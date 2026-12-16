<template>
  <div class="cms-permissions">
    <div class="gva-table-box">
      <div class="cms-permissions__header">
        <div>
          <div class="cms-permissions__title">权限点目录</div>
          <div class="cms-permissions__meta">
            共 {{ total }} 个权限点 · {{ groupCount }} 个模块
          </div>
        </div>
        <div class="cms-permissions__actions">
          <el-input
            v-model="keyword"
            class="cms-permissions__search"
            :prefix-icon="Search"
            placeholder="搜索权限点名称或代码"
            clearable
            data-testid="permissions-search"
          />
          <el-button
            :disabled="!selected.size"
            data-testid="permissions-clear"
            @click="clearSelection"
          >
            清空
          </el-button>
          <el-button
            type="primary"
            :disabled="total === 0"
            data-testid="permissions-select-all"
            @click="selectAll"
          >
            全选
          </el-button>
        </div>
      </div>

      <!-- 加载中 -->
      <div
        v-if="state === STATE.LOADING"
        v-loading="true"
        class="cms-permissions__placeholder"
        data-testid="permissions-loading"
      />

      <!-- 加载失败（网络/服务端错误） -->
      <el-empty
        v-else-if="state === STATE.ERROR"
        description="权限点目录加载失败"
        data-testid="permissions-error"
      >
        <el-button type="primary" @click="load">重试</el-button>
      </el-empty>

      <!-- 无权限（403） -->
      <el-empty
        v-else-if="state === STATE.FORBIDDEN"
        description="无权访问权限点目录（需要 admin.read）"
        data-testid="permissions-forbidden"
      />

      <!-- 空目录 -->
      <el-empty
        v-else-if="state === STATE.EMPTY"
        description="暂无权限点数据"
        data-testid="permissions-empty"
      />

      <!-- 目录树（勾选树，check-strictly 自行维护选中集合） -->
      <el-tree
        v-else
        ref="treeRef"
        class="cms-permissions__tree"
        :data="filteredTree"
        node-key="key"
        show-checkbox
        check-strictly
        default-expand-all
        :expand-on-click-node="false"
        data-testid="permissions-tree"
        @check="onTreeCheck"
      >
        <template #default="{ data }">
          <span v-if="data.isGroup" class="cms-permissions__group">
            {{ data.title }}
            <span class="cms-permissions__badge">
              {{ data.children.length }} 项
            </span>
          </span>
          <span v-else class="cms-permissions__point">
            <span class="cms-permissions__point-name">{{ data.name }}</span>
            <span class="cms-permissions__point-code">{{ data.point }}</span>
          </span>
        </template>
      </el-tree>

      <div v-if="state === STATE.READY" class="cms-permissions__footer">
        已选 {{ selected.size }} / {{ total }} 个权限点
      </div>
    </div>
  </div>
</template>

<script setup>
  import { computed, nextTick, onMounted, ref, watch } from 'vue'
  import { Search } from '@element-plus/icons-vue'
  import { fetchPermissionCatalog } from './api.js'
  import {
    STATE,
    buildTree,
    classifyError,
    computeChecked,
    filterTree,
    normalizeCatalog,
    pointKeys,
    resolveState,
    toggleKey
  } from './catalog.js'

  defineOptions({
    name: 'CmsPermissionsCatalog'
  })

  const loading = ref(false)
  const error = ref(null)
  const catalog = ref(null)
  const keyword = ref('')
  const selected = ref(new Set())
  const treeRef = ref(null)

  const state = computed(() => resolveState(loading.value, error.value, catalog.value))
  const groups = computed(() => (catalog.value ? catalog.value.groups : []))
  const total = computed(() => (catalog.value ? catalog.value.total : 0))
  const groupCount = computed(() => groups.value.length)

  const treeData = computed(() => buildTree(groups.value))
  const filteredTree = computed(() => filterTree(treeData.value, keyword.value))

  // 已勾选（check-strictly 下自行维护）：全选中的组节点 + 叶子点；
  // halfChecked 为部分选中的组节点（半选态）。el-tree 没有响应式
  // `checked-keys` prop，只能用编程式 setCheckedKeys 同步，见 syncChecked。
  const treeState = computed(() =>
    computeChecked(filteredTree.value, selected.value)
  )

  // 把自维护的选中集合同步回 el-tree 的可见勾选态。
  // 半选态用 store 节点 setChecked('half') 呈现（check-strictly 下不级联）。
  const syncChecked = async () => {
    await nextTick()
    const tree = treeRef.value
    if (!tree) return
    const { checked, halfChecked } = treeState.value
    tree.setCheckedKeys(checked)
    for (const key of halfChecked) {
      const node = tree.store.getNode(key)
      if (node) node.setChecked('half', false)
    }
  }

  // 勾选回调：check-strictly 下点组 = 切换其当前可见子节点；点叶子 = 切换单个点。
  // 只改自维护集合，勾选态由 watch 触发 syncChecked 回写。
  const onTreeCheck = (data) => {
    selected.value = toggleKey(selected.value, filteredTree.value, data.key)
  }

  const selectAll = () => {
    selected.value = new Set(pointKeys(groups.value))
  }

  const clearSelection = () => {
    selected.value = new Set()
  }

  const load = async () => {
    loading.value = true
    error.value = null
    try {
      const res = await fetchPermissionCatalog()
      catalog.value = normalizeCatalog(res)
      selected.value = new Set()
    } catch (e) {
      error.value = classifyError(e)
      catalog.value = null
    } finally {
      loading.value = false
    }
  }

  // 选中集合或可见树变化（点击/全选/清空/筛选/加载）后，把勾选态同步回 el-tree。
  watch([selected, filteredTree], () => {
    syncChecked()
  })

  onMounted(load)

  // 独立页面内部维护选中集合；为后续管理员编辑页嵌入暴露最小读取/写入接口。
  defineExpose({
    getSelected: () => [...selected.value],
    setSelected: (points) => {
      selected.value = new Set(points || [])
    }
  })
</script>

<style scoped>
  .cms-permissions__header {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: 12px;
    margin-bottom: 12px;
    flex-wrap: wrap;
  }

  .cms-permissions__title {
    font-size: 16px;
    font-weight: 600;
  }

  .cms-permissions__meta {
    margin-top: 4px;
    font-size: 12px;
    color: #909399;
  }

  .cms-permissions__actions {
    display: flex;
    align-items: center;
    gap: 8px;
  }

  .cms-permissions__search {
    width: 240px;
  }

  .cms-permissions__placeholder {
    min-height: 200px;
  }

  .cms-permissions__tree {
    margin-top: 4px;
  }

  .cms-permissions__group {
    font-weight: 600;
  }

  .cms-permissions__badge {
    margin-left: 6px;
    font-size: 12px;
    font-weight: 400;
    color: #909399;
  }

  .cms-permissions__point {
    display: inline-flex;
    align-items: center;
    gap: 8px;
  }

  .cms-permissions__point-code {
    font-size: 12px;
    color: #909399;
  }

  .cms-permissions__footer {
    margin-top: 12px;
    font-size: 12px;
    color: #909399;
  }
</style>
