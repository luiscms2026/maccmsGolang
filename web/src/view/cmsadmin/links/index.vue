<template>
  <div class="cms-links-list">
    <div class="gva-search-box">
      <el-form :inline="true" :model="searchInfo" @submit.prevent>
        <el-form-item label="关键词">
          <el-input
            v-model="searchInfo.wd"
            placeholder="名称 / 链接关键词"
            clearable
            style="width: 220px"
            @keyup.enter="onSearch"
          />
        </el-form-item>
        <el-form-item label="状态">
          <el-select
            v-model="searchInfo.status"
            placeholder="全部"
            clearable
            style="width: 120px"
          >
            <el-option label="正常" :value="STATUS_ENABLED" />
            <el-option label="禁用" :value="STATUS_DISABLED" />
          </el-select>
        </el-form-item>
        <el-form-item>
          <el-button type="primary" icon="search" :loading="state.phase === 'loading'" @click="onSearch">
            查询
          </el-button>
          <el-button icon="refresh" @click="onReset">重置</el-button>
        </el-form-item>
      </el-form>
    </div>

    <div class="gva-table-box">
      <el-alert
        v-if="state.phase === 'forbidden'"
        title="无权限：缺少 link.read 权限，无法查看友链列表"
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
          <el-button size="small" type="danger" plain @click="load"> 重试 </el-button>
        </template>
      </el-alert>

      <el-table
        v-loading="state.phase === 'loading'"
        :data="state.items"
        row-key="id"
        element-loading-text="加载中..."
      >
        <el-table-column align="left" label="ID" prop="id" width="70" />
        <el-table-column align="left" label="类型" width="100">
          <template #default="scope">
            <el-tag :type="scope.row.type === TYPE_IMAGE ? 'primary' : 'info'" disable-transitions>
              {{ scope.row.typeLabel }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column align="left" label="名称" prop="name" min-width="160" show-overflow-tooltip />
        <el-table-column align="left" label="链接" prop="url" min-width="200" show-overflow-tooltip />
        <el-table-column align="left" label="Logo" prop="logo" min-width="180" show-overflow-tooltip />
        <el-table-column align="left" label="排序" prop="sort" width="80" />
        <el-table-column align="left" label="状态" width="90">
          <template #default="scope">
            <el-tag :type="scope.row.status === STATUS_ENABLED ? 'success' : 'info'" disable-transitions>
              {{ scope.row.statusLabel }}
            </el-tag>
          </template>
        </el-table-column>

        <template #empty>
          <el-empty
            v-if="state.phase !== 'loading'"
            description="暂无友链数据"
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
  import { fetchLinkList } from './api.js'
  import {
    createListModel,
    DEFAULT_PAGE,
    DEFAULT_PER_PAGE,
    STATUS_ENABLED,
    STATUS_DISABLED,
    TYPE_IMAGE,
    formatErrorTitle
  } from './listLogic.js'

  defineOptions({
    name: 'CmsLinksList'
  })

  const searchInfo = reactive({
    wd: '',
    status: null
  })

  const state = reactive({
    phase: 'idle',
    items: [],
    pagination: { page: DEFAULT_PAGE, per_page: DEFAULT_PER_PAGE, total: 0, total_pages: 0 },
    error: null,
    query: {
      page: DEFAULT_PAGE,
      perPage: DEFAULT_PER_PAGE,
      status: null,
      wd: ''
    }
  })

  const model = createListModel({ fetchPage: fetchLinkList, state })

  const load = () => model.load()

  const syncSearch = () => {
    model.setQuery({ status: searchInfo.status, wd: searchInfo.wd })
  }

  const onSearch = () => {
    model.setQuery({ page: DEFAULT_PAGE })
    syncSearch()
    load()
  }

  const onReset = () => {
    searchInfo.wd = ''
    searchInfo.status = null
    model.setQuery({ page: DEFAULT_PAGE, perPage: DEFAULT_PER_PAGE, status: null, wd: '' })
    load()
  }

  const handleCurrentChange = (page) => {
    model.setQuery({ page })
    load()
  }

  const handleSizeChange = (perPage) => {
    model.setQuery({ page: DEFAULT_PAGE, perPage })
    load()
  }

  const errorTitle = computed(() => formatErrorTitle(state.error))

  onMounted(() => {
    syncSearch()
    load()
  })
</script>

<style scoped>
  .cms-links-list .gva-pagination {
    margin-top: 16px;
    display: flex;
    justify-content: flex-end;
  }
</style>
