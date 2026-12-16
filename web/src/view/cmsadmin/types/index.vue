<template>
  <div class="cms-types-tree">
    <div class="cms-types-toolbar">
      <el-select
        v-model="mid"
        placeholder="全部模块"
        clearable
        filterable
        style="width: 220px"
        @change="reload"
      >
        <el-option
          v-for="opt in midOpts"
          :key="opt.value"
          :label="opt.label"
          :value="opt.value"
        />
      </el-select>
      <el-button :icon="Refresh" circle title="刷新" @click="reload" />
      <span v-if="loaded && !error" class="cms-types-summary">
        共 {{ totalNodes }} 个分类 · 内容 {{ totalCc }}
      </span>
    </div>

    <el-result
      v-if="error"
      :icon="errorIcon"
      :title="errorTitle"
      :sub-title="error.message"
    >
      <template #extra>
        <el-button type="primary" @click="reload">重新加载</el-button>
      </template>
    </el-result>

    <el-empty
      v-else-if="loaded && !loading && items.length === 0"
      description="暂无分类数据"
    />

    <div v-else v-loading="loading" class="gva-table-box">
      <el-table
        :data="items"
        row-key="id"
        :tree-props="{ children: 'children' }"
        default-expand-all
        style="width: 100%"
      >
        <el-table-column label="分类名" min-width="200">
          <template #default="scope">
            <span :class="{ 'is-disabled': scope.row.status !== 1 }">
              {{ scope.row.name }}
            </span>
          </template>
        </el-table-column>
        <el-table-column label="英文标识" prop="en" min-width="140" />
        <el-table-column label="模块" width="90" align="center">
          <template #default="scope">{{ midLabel(scope.row.mid) }}</template>
        </el-table-column>
        <el-table-column label="状态" width="80" align="center">
          <template #default="scope">
            <el-tag :type="statusType(scope.row.status)" size="small">
              {{ statusLabel(scope.row.status) }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column label="排序" prop="sort" width="80" align="center" />
        <el-table-column label="内容数" prop="cc" width="100" align="center" />
        <el-table-column label="子分类" width="90" align="center">
          <template #default="scope">{{ scope.row.children.length }}</template>
        </el-table-column>
      </el-table>
    </div>
  </div>
</template>

<script setup>
  import { computed, ref, onMounted } from 'vue'
  import { Refresh } from '@element-plus/icons-vue'
  import {
    ERROR_KIND,
    MID_LABELS,
    midOptions,
    statusLabel,
    statusType,
    sumCc,
    countNodes,
    initialLoadState,
    reduceLoadState
  } from './typesLogic.js'
  import { fetchTypes } from './typesApi.js'

  defineOptions({
    name: 'CmsTypesTree'
  })

  const props = defineProps({
    // 注入加载函数：返回 { ok:true, items } | { ok:false, error:{kind,code,message} }。
    // 默认走本地请求适配 typesApi.fetchTypes；测试可注入合成实现，不触网。
    load: {
      type: Function,
      default: null
    }
  })

  const mid = ref(null)
  const state = ref(initialLoadState())
  const midOpts = midOptions()

  const loading = computed(() => state.value.loading)
  const loaded = computed(() => state.value.loaded)
  const error = computed(() => state.value.error)
  const items = computed(() => state.value.items)

  const totalNodes = computed(() => countNodes(items.value))
  const totalCc = computed(() => sumCc(items.value))

  const errorIcon = computed(() => {
    switch (error.value?.kind) {
      case ERROR_KIND.FORBIDDEN:
        return 'error'
      case ERROR_KIND.UNAUTHENTICATED:
      case ERROR_KIND.VALIDATION:
      case ERROR_KIND.NOT_FOUND:
        return 'warning'
      default:
        return 'error'
    }
  })

  const errorTitle = computed(() => {
    switch (error.value?.kind) {
      case ERROR_KIND.FORBIDDEN:
        return '无权限访问'
      case ERROR_KIND.UNAUTHENTICATED:
        return '未登录或登录已失效'
      case ERROR_KIND.VALIDATION:
        return '查询参数不合法'
      case ERROR_KIND.NOT_FOUND:
        return '资源不存在'
      case ERROR_KIND.NETWORK:
        return '网络错误'
      default:
        return '加载失败'
    }
  })

  const midLabel = (m) => MID_LABELS[m] || String(m)

  const doLoad = async () => {
    state.value = reduceLoadState(state.value, { type: 'start' })
    const fn = props.load || fetchTypes
    const res = await fn({ mid: mid.value })
    if (res && res.ok) {
      state.value = reduceLoadState(state.value, { type: 'success', items: res.items })
    } else {
      state.value = reduceLoadState(state.value, {
        type: 'failure',
        error:
          (res && res.error) ||
          { kind: ERROR_KIND.SERVER, code: '', message: '加载失败' }
      })
    }
  }

  const reload = () => {
    doLoad()
  }

  onMounted(doLoad)
</script>

<style scoped>
  .cms-types-toolbar {
    display: flex;
    align-items: center;
    gap: 8px;
    margin-bottom: 12px;
  }

  .cms-types-summary {
    margin-left: 8px;
    color: #909399;
    font-size: 13px;
  }

  .is-disabled {
    color: #c0c4cc;
  }
</style>
