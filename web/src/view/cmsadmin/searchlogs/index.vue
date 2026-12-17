<template>
  <div class="cms-searchlogs-list">
    <div class="gva-search-box">
      <el-form :inline="true" @submit.prevent>
        <el-form-item label="关键词">
          <el-input
            v-model="state.query.keyword"
            placeholder="精确匹配关键词"
            clearable
            :maxlength="KEYWORD_MAX_LEN"
            style="width: 200px"
            @keyup.enter="onSearch"
            @clear="onSearch"
          />
        </el-form-item>
        <el-form-item label="模块">
          <el-select
            v-model="state.query.mid"
            placeholder="全部"
            clearable
            style="width: 140px"
          >
            <el-option
              v-for="opt in MID_FILTER_OPTIONS"
              :key="opt.value"
              :label="opt.label"
              :value="opt.value"
            />
          </el-select>
        </el-form-item>
        <el-form-item>
          <el-button type="primary" icon="search" @click="onSearch">查询</el-button>
          <el-button icon="refresh" @click="onReset">重置</el-button>
        </el-form-item>
      </el-form>
    </div>

    <div class="cms-searchlogs-toolbar">
      <el-button
        type="warning"
        icon="refresh"
        :loading="refreshing"
        @click="onRefreshHot"
      >
        刷新热词
      </el-button>
    </div>

    <div class="gva-table-box">
      <el-alert
        v-if="state.phase === 'forbidden'"
        title="无权限：缺少 search_log.read 权限，无法查看搜索日志"
        type="warning"
        show-icon
        :closable="false"
        class="mb-3"
      />
      <el-alert
        v-else-if="state.phase === 'error'"
        :title="errorTitle"
        type="error"
        show-icon
        :closable="false"
        class="mb-3"
      >
        <template #default>
          <el-button size="small" type="danger" plain @click="load">重试</el-button>
        </template>
      </el-alert>

      <el-table
        v-loading="state.phase === 'loading'"
        :data="state.items"
        row-key="id"
        element-loading-text="加载中..."
      >
        <el-table-column align="left" label="ID" prop="id" width="90" />
        <el-table-column align="left" label="用户ID" prop="userId" width="110" />
        <el-table-column align="left" label="模块" width="110">
          <template #default="scope">
            {{ scope.row.midLabel }}
          </template>
        </el-table-column>
        <el-table-column align="left" label="关键词" prop="keyword" min-width="200" show-overflow-tooltip />
        <el-table-column align="left" label="语言" prop="lang" width="90" />
        <el-table-column align="left" label="记录时间" width="180">
          <template #default="scope">
            {{ scope.row.createdAt || '-' }}
          </template>
        </el-table-column>

        <template #empty>
          <el-empty
            v-if="state.phase !== 'loading'"
            description="暂无搜索日志数据"
          />
        </template>
      </el-table>

      <div class="gva-pagination">
        <el-pagination
          :current-page="state.pagination.page"
          :page-size="state.pagination.per_page"
          :page-sizes="[10, 20, 50, 100]"
          :total="state.pagination.total"
          layout="total, sizes, prev, pager, next, jumper"
          @current-change="handleCurrentChange"
          @size-change="handleSizeChange"
        />
      </div>
    </div>
  </div>
</template>

<script setup>
  import { computed, onMounted, reactive, ref } from 'vue'
  import { ElMessage } from 'element-plus'
  import { fetchSearchLogList, refreshHotWords } from './api.js'
  import {
    createListModel,
    DEFAULT_PAGE,
    DEFAULT_PER_PAGE,
    KEYWORD_MAX_LEN,
    MID_FILTER_OPTIONS,
    formatErrorTitle,
    formatRefreshMessage
  } from './listLogic.js'

  defineOptions({
    name: 'CmsSearchLogsList'
  })

  const state = reactive({
    phase: 'idle',
    items: [],
    pagination: { page: DEFAULT_PAGE, per_page: DEFAULT_PER_PAGE, total: 0, total_pages: 0 },
    error: null,
    query: {
      page: DEFAULT_PAGE,
      perPage: DEFAULT_PER_PAGE,
      keyword: '',
      mid: null
    }
  })

  const model = createListModel({ fetchPage: fetchSearchLogList, state })

  const refreshing = ref(false)

  const load = () => model.load()

  const handleCurrentChange = (page) => {
    model.setQuery({ page })
    load()
  }

  const handleSizeChange = (perPage) => {
    model.setQuery({ page: DEFAULT_PAGE, perPage })
    load()
  }

  const onSearch = () => {
    model.setQuery({ page: DEFAULT_PAGE })
    load()
  }

  const onReset = () => {
    model.setQuery({
      page: DEFAULT_PAGE,
      perPage: DEFAULT_PER_PAGE,
      keyword: '',
      mid: null
    })
    load()
  }

  // 刷新热词：POST /admin/search-logs/refresh-hot。成功把缓冲词刷进库后重新
  // 拉取列表（刷新会新增 search_query_log 行）；403 提示缺少 search_log.refresh。
  const onRefreshHot = async () => {
    if (refreshing.value) return
    refreshing.value = true
    try {
      const result = await refreshHotWords()
      if (result.ok) {
        ElMessage.success(formatRefreshMessage(result))
        load()
      } else if (result.code === 'forbidden' || result.httpStatus === 403) {
        ElMessage.error('无权限：缺少 search_log.refresh 权限点')
      } else {
        ElMessage.error(result.message || '刷新失败，请稍后重试')
      }
    } finally {
      refreshing.value = false
    }
  }

  const errorTitle = computed(() => formatErrorTitle(state.error))

  onMounted(() => {
    load()
  })
</script>

<style scoped>
  .cms-searchlogs-toolbar {
    display: flex;
    justify-content: flex-end;
    margin-bottom: 8px;
  }

  .cms-searchlogs-list .gva-pagination {
    margin-top: 16px;
    display: flex;
    justify-content: flex-end;
  }
</style>
