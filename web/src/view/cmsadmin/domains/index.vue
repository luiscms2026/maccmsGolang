<template>
  <div class="cms-domains-list">
    <el-alert
      v-if="state.phase === 'forbidden'"
      title="无权限：缺少 domain.read 权限，无法查看域名绑定列表"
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

    <div class="gva-table-box">
      <el-table
        v-loading="state.phase === 'loading'"
        :data="state.items"
        row-key="id"
        element-loading-text="加载中..."
      >
        <el-table-column align="left" label="ID" prop="id" width="70" />
        <el-table-column align="left" label="域名" prop="domain" min-width="180" show-overflow-tooltip />
        <el-table-column align="left" label="绑定类型" width="100">
          <template #default="scope">
            <el-tag size="small" disable-transitions>
              {{ scope.row.bindTypeLabel }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column align="left" label="绑定ID" width="100">
          <template #default="scope">
            {{ scope.row.bind_id === null ? '-' : scope.row.bind_id }}
          </template>
        </el-table-column>
        <el-table-column align="left" label="状态" width="90">
          <template #default="scope">
            <el-tag :type="scope.row.status === STATUS_ENABLED ? 'success' : 'info'" disable-transitions>
              {{ scope.row.statusLabel }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column align="left" label="排序" prop="sort" width="80" />

        <template #empty>
          <el-empty
            v-if="state.phase !== 'loading'"
            description="暂无域名绑定数据"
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
  import { fetchDomainList } from './api.js'
  import {
    createListModel,
    DEFAULT_PAGE,
    DEFAULT_PER_PAGE,
    STATUS_ENABLED,
    formatErrorTitle
  } from './listLogic.js'

  defineOptions({
    name: 'CmsDomainsList'
  })

  const state = reactive({
    phase: 'idle',
    items: [],
    pagination: { page: DEFAULT_PAGE, per_page: DEFAULT_PER_PAGE, total: 0, total_pages: 0 },
    error: null,
    query: {
      page: DEFAULT_PAGE,
      perPage: DEFAULT_PER_PAGE
    }
  })

  const model = createListModel({ fetchPage: fetchDomainList, state })

  const load = () => model.load()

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
    load()
  })
</script>

<style scoped>
  .cms-domains-list .gva-pagination {
    margin-top: 16px;
    display: flex;
    justify-content: flex-end;
  }
</style>
