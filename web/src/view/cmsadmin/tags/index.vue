<template>
  <div>
    <div class="gva-search-box">
      <el-button type="primary" icon="refresh" :loading="loading" @click="reload">
        刷新
      </el-button>
    </div>

    <div class="gva-table-box" v-loading="loading">
      <el-table
        v-if="state === LIST_STATE.READY"
        :data="items"
        row-key="id"
        style="width: 100%"
        tooltip-effect="dark"
      >
        <el-table-column align="left" label="ID" prop="id" width="90" />
        <el-table-column
          align="left"
          label="标签名"
          prop="name"
          min-width="180"
          show-overflow-tooltip
        />
        <el-table-column
          align="left"
          label="Slug"
          prop="slug"
          min-width="180"
          show-overflow-tooltip
        />
        <el-table-column
          align="left"
          label="引用次数"
          prop="use_count"
          width="110"
        />
      </el-table>

      <el-empty
        v-else-if="state === LIST_STATE.EMPTY"
        description="暂无标签数据"
      />

      <el-alert
        v-else-if="state === LIST_STATE.FORBIDDEN"
        title="没有访问标签列表的权限"
        type="warning"
        show-icon
        :closable="false"
      />

      <el-alert
        v-else-if="state === LIST_STATE.ERROR"
        :title="errorMessage"
        type="error"
        show-icon
        :closable="false"
      />

      <div v-if="pagination.total > 0" class="gva-pagination">
        <el-pagination
          :current-page="page"
          :page-size="pageSize"
          :page-sizes="PAGE_SIZES"
          :total="pagination.total"
          layout="total, sizes, prev, pager, next, jumper"
          @current-change="handlePageChange"
          @size-change="handleSizeChange"
        />
      </div>
    </div>
  </div>
</template>

<script setup>
  import { computed, onMounted, ref } from 'vue'
  import service from '@/utils/request'
  import {
    LIST_STATE,
    ERROR_KIND,
    PAGE_SIZES,
    buildQuery,
    parseListResponse,
    classifyError,
    deriveState
  } from './listLogic.js'

  defineOptions({
    name: 'CmsTagsList'
  })

  const props = defineProps({
    // 注入取数函数，接收 wire query { page, per_page }，返回请求层结果。
    // 缺省走既有请求层 GET /admin/tags。
    fetcher: {
      type: Function,
      default: null
    },
    // 初始每页条数，必须落在契约 per_page 1..100 内，否则回退 20。
    initialPerPage: {
      type: Number,
      default: 20
    }
  })

  const page = ref(1)
  const pageSize = ref(
    props.initialPerPage >= 1 && props.initialPerPage <= 100
      ? props.initialPerPage
      : 20
  )
  const loading = ref(false)
  const items = ref([])
  const pagination = ref({
    page: 1,
    per_page: 20,
    total: 0,
    total_pages: 0
  })
  const error = ref(null)

  const state = computed(() =>
    deriveState(loading.value, items.value, error.value)
  )
  const errorMessage = computed(() =>
    error.value && error.value.message
      ? error.value.message
      : '加载标签列表失败'
  )

  const defaultFetcher = ({ page: p, per_page: pp }) =>
    service({
      url: '/admin/tags',
      method: 'get',
      params: { page: p, per_page: pp }
    })

  const fetchList = async () => {
    const { query, errors } = buildQuery({
      page: page.value,
      per_page: pageSize.value
    })
    if (errors.length) {
      // 契约：越界分页由服务端 422 拒绝；本地先行拦截，不发出非法请求。
      items.value = []
      error.value = {
        kind: ERROR_KIND.VALIDATION,
        code: 'validation_failed',
        message: errors[0]
      }
      return
    }
    loading.value = true
    error.value = null
    try {
      const res = props.fetcher
        ? await props.fetcher(query)
        : await defaultFetcher(query)
      const parsed = parseListResponse(res)
      if (parsed.ok) {
        items.value = parsed.items
        pagination.value = parsed.pagination
      } else {
        items.value = []
        error.value = parsed.error
      }
    } catch (e) {
      items.value = []
      error.value = classifyError(e)
    } finally {
      loading.value = false
    }
  }

  const reload = () => fetchList()

  const handlePageChange = (val) => {
    page.value = val
    fetchList()
  }

  const handleSizeChange = (val) => {
    pageSize.value = val
    page.value = 1
    fetchList()
  }

  onMounted(fetchList)
</script>

<style scoped>
  .gva-table-box :deep(.el-alert) {
    margin-bottom: 12px;
  }
</style>
