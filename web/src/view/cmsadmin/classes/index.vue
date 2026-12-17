<template>
  <div class="cms-classes-page">
    <div class="cms-classes-toolbar">
      <el-select
        v-model="mid"
        placeholder="全部模块"
        clearable
        filterable
        style="width: 220px"
        @change="onSearch"
      >
        <el-option
          v-for="opt in midOpts"
          :key="opt.value"
          :label="opt.label"
          :value="opt.value"
        />
      </el-select>
      <el-button :icon="Refresh" circle title="刷新" @click="reload" />
      <span v-if="loaded && !error" class="cms-classes-summary">
        共 {{ total }} 条
      </span>
    </div>

    <el-result
      v-if="view === 'forbidden'"
      icon="warning"
      title="无权限"
      :sub-title="error.message || '没有 class.read 权限，无法查看扩展分类列表'"
    >
      <template #extra>
        <el-button type="primary" @click="reload">重试</el-button>
      </template>
    </el-result>

    <el-result
      v-else-if="view === 'unauthenticated'"
      icon="error"
      title="未登录"
      :sub-title="error.message || '登录已过期，请重新登录'"
    />

    <el-result
      v-else-if="view === 'error'"
      icon="error"
      title="加载失败"
      :sub-title="error.message || '请求失败，请稍后重试'"
    >
      <template #extra>
        <el-button type="primary" @click="reload">重试</el-button>
      </template>
    </el-result>

    <el-empty
      v-else-if="view === 'empty'"
      description="暂无扩展分类数据"
    />

    <div v-else v-loading="view === 'loading'" class="gva-table-box">
      <el-table :data="items" row-key="id" style="width: 100%">
        <el-table-column align="left" label="ID" prop="id" width="90" />
        <el-table-column
          align="left"
          label="分类名"
          prop="name"
          min-width="180"
          show-overflow-tooltip
        />
        <el-table-column label="模块" width="120" align="center">
          <template #default="scope">{{ midLabel(scope.row.mid) }}</template>
        </el-table-column>
        <el-table-column
          align="left"
          label="引用次数"
          prop="use_count"
          width="110"
        />
      </el-table>

      <div v-if="total > 0" class="gva-pagination">
        <el-pagination
          :current-page="page"
          :page-size="pageSize"
          :page-sizes="PAGE_SIZES"
          :total="total"
          layout="total, sizes, prev, pager, next, jumper"
          @current-change="onPageChange"
          @size-change="onSizeChange"
        />
      </div>
    </div>
  </div>
</template>

<script setup>
  import { computed, onMounted, ref } from 'vue'
  import { Refresh } from '@element-plus/icons-vue'
  import {
    ERROR_KIND,
    PAGE_SIZES,
    midLabel,
    midOptions,
    initialLoadState,
    reduceLoadState,
    viewState
  } from './listLogic.js'
  import { fetchClasses } from './api.js'

  defineOptions({
    name: 'CmsClassesList'
  })

  const props = defineProps({
    // 注入加载函数：接收 { page, perPage, mid }，返回
    // { ok:true, items, pagination } | { ok:false, error:{kind,code,message} }。
    // 默认走本地请求适配 api.fetchClasses；测试可注入合成实现，不触网。
    load: {
      type: Function,
      default: null
    }
  })

  const mid = ref(null)
  const page = ref(1)
  const pageSize = ref(20)
  const state = ref(initialLoadState())
  const midOpts = midOptions()

  const items = computed(() => state.value.items)
  const total = computed(() => state.value.pagination.total)
  const view = computed(() => viewState(state.value))
  const error = computed(() => state.value.error)
  const loaded = computed(() => state.value.loaded)

  const doLoad = async () => {
    state.value = reduceLoadState(state.value, { type: 'start' })
    const fn = props.load || fetchClasses
    const res = await fn({ page: page.value, perPage: pageSize.value, mid: mid.value })
    if (res && res.ok) {
      state.value = reduceLoadState(state.value, {
        type: 'success',
        items: res.items,
        pagination: res.pagination
      })
    } else {
      state.value = reduceLoadState(state.value, {
        type: 'failure',
        error:
          (res && res.error) ||
          { kind: ERROR_KIND.SERVER, code: '', message: '加载失败' }
      })
    }
  }

  const reload = () => doLoad()

  // 筛选变化回到第一页，避免越界页码（例如在第 5 页时改 mid）。
  const onSearch = () => {
    page.value = 1
    doLoad()
  }

  const onPageChange = (val) => {
    page.value = val
    doLoad()
  }

  const onSizeChange = (val) => {
    pageSize.value = val
    page.value = 1
    doLoad()
  }

  onMounted(doLoad)
</script>

<style scoped>
  .cms-classes-toolbar {
    display: flex;
    align-items: center;
    gap: 8px;
    margin-bottom: 12px;
  }

  .cms-classes-summary {
    margin-left: 8px;
    color: #909399;
    font-size: 13px;
  }

  .gva-table-box :deep(.el-alert) {
    margin-bottom: 12px;
  }

  .gva-pagination {
    display: flex;
    justify-content: flex-end;
    margin-top: 16px;
  }
</style>
