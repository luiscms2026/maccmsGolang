<template>
  <div class="cms-notify-list">
    <div class="gva-search-box">
      <el-form :inline="true" :model="filters" @submit.prevent>
        <el-form-item label="会员ID">
          <el-input
            v-model="filters.user_id"
            placeholder="0=广播"
            clearable
            style="width: 140px"
            @keyup.enter="onSearch"
          />
        </el-form-item>
        <el-form-item label="类型">
          <el-input
            v-model="filters.type"
            placeholder="如 announce"
            clearable
            style="width: 140px"
            @keyup.enter="onSearch"
          />
        </el-form-item>
        <el-form-item label="已读状态">
          <el-select v-model="filters.is_read" placeholder="全部" clearable style="width: 120px">
            <el-option
              v-for="o in IS_READ_OPTIONS"
              :key="o.value"
              :label="o.label"
              :value="o.value"
            />
          </el-select>
        </el-form-item>
        <el-form-item label="标题关键词">
          <el-input
            v-model="filters.keyword"
            placeholder="标题模糊搜索"
            clearable
            style="width: 180px"
            @keyup.enter="onSearch"
          />
        </el-form-item>
        <el-form-item>
          <el-button type="primary" icon="search" @click="onSearch"> 查询 </el-button>
          <el-button icon="refresh" @click="onReset"> 重置 </el-button>
        </el-form-item>
      </el-form>
    </div>

    <el-alert
      v-if="state.phase === 'forbidden'"
      title="无权限：缺少 notify.read 权限，无法查看通知列表"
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
    />

    <div class="gva-table-box">
      <el-table
        v-loading="state.phase === 'loading'"
        :data="state.items"
        row-key="id"
        element-loading-text="加载中..."
      >
        <el-table-column align="left" label="ID" prop="id" width="70" />
        <el-table-column align="left" label="范围" width="90">
          <template #default="scope">
            <el-tag :type="scope.row.is_broadcast ? 'warning' : 'info'" disable-transitions>
              {{ broadcastLabel(scope.row.is_broadcast) }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column align="left" label="会员ID" prop="user_id" width="90" />
        <el-table-column align="left" label="类型" prop="type" width="110" show-overflow-tooltip />
        <el-table-column align="left" label="标题" prop="title" min-width="180" show-overflow-tooltip />
        <el-table-column align="left" label="内容" prop="content" min-width="220" show-overflow-tooltip />
        <el-table-column align="left" label="链接" prop="link" min-width="140" show-overflow-tooltip />
        <el-table-column align="left" label="已读" width="80">
          <template #default="scope">
            <el-tag :type="scope.row.is_read ? 'success' : 'info'" disable-transitions>
              {{ isReadLabel(scope.row.is_read) }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column align="left" label="创建时间" prop="created_at" min-width="160" />

        <template #empty>
          <el-empty
            v-if="state.phase !== 'loading'"
            description="暂无通知数据"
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
  import { computed, onMounted, reactive } from 'vue'
  import { fetchNotificationList } from './api.js'
  import {
    createListModel,
    IS_READ_OPTIONS,
    DEFAULT_PAGE,
    DEFAULT_PER_PAGE,
    isReadLabel,
    broadcastLabel,
    formatErrorTitle
  } from './listLogic.js'

  defineOptions({
    name: 'CmsNotifyList'
  })

  // 筛选表单（只暴露契约允许的四个字段；完整字段集在 listLogic.js 的
  // notificationFilterFields 中统一校验，保证按契约构建查询、不发非法键）。
  const filters = reactive({
    user_id: '',
    type: '',
    is_read: '',
    keyword: ''
  })

  const state = reactive({
    phase: 'idle',
    items: [],
    pagination: { page: DEFAULT_PAGE, per_page: DEFAULT_PER_PAGE, total: 0, total_pages: 0 },
    error: null,
    query: {
      page: DEFAULT_PAGE,
      perPage: DEFAULT_PER_PAGE,
      filters: {}
    }
  })

  const model = createListModel({ fetchPage: fetchNotificationList, state })

  const currentFilters = () => ({ ...filters })

  const load = () => model.load()

  const onSearch = () => {
    model.setQuery({
      page: DEFAULT_PAGE,
      filters: currentFilters()
    })
    load()
  }

  const onReset = () => {
    filters.user_id = ''
    filters.type = ''
    filters.is_read = ''
    filters.keyword = ''
    onSearch()
  }

  const handleCurrentChange = (page) => {
    model.setQuery({ page })
    load()
  }

  const handleSizeChange = (perPage) => {
    model.setQuery({ page: DEFAULT_PAGE, perPage })
    load()
  }

  // computed：模板 `:title="errorTitle"` 会自动解包为字符串，而不是把函数
  // 本身传给 el-alert。GVA 信封无 trace_id，仅展示 msg 文本。
  const errorTitle = computed(() => formatErrorTitle(state.error))

  onMounted(() => {
    model.setQuery({ filters: currentFilters() })
    load()
  })
</script>

<style scoped>
  .cms-notify-list .gva-pagination {
    margin-top: 16px;
    display: flex;
    justify-content: flex-end;
  }
</style>
