<template>
  <div class="cms-collects-list">
    <el-alert
      v-if="state.phase === 'forbidden'"
      title="无权限：缺少 collect.read 权限，无法查看资源站列表"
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
        <el-table-column align="left" label="资源站名称" prop="name" min-width="160" show-overflow-tooltip />
        <el-table-column align="left" label="接口地址" prop="url" min-width="220" show-overflow-tooltip />
        <el-table-column align="left" label="接口类型" width="90">
          <template #default="scope">
            <el-tag :type="scope.row.typeTagType" disable-transitions>
              {{ scope.row.typeLabel }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column align="left" label="内容类型" width="90">
          <template #default="scope">
            <el-tag type="info" disable-transitions>
              {{ scope.row.midLabel }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column align="left" label="采集方式" width="110">
          <template #default="scope">
            {{ scope.row.optLabel }}
          </template>
        </el-table-column>
        <el-table-column align="left" label="健康状态" width="100">
          <template #default="scope">
            <el-tag :type="scope.row.checkStatusTagType" disable-transitions>
              {{ scope.row.checkStatusLabel }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column align="left" label="更新时间" prop="updated_at" width="170" show-overflow-tooltip />

        <template #empty>
          <el-empty
            v-if="state.phase !== 'loading'"
            description="暂无资源站数据"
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
  import { fetchCollectList } from './api.js'
  import {
    createListModel,
    DEFAULT_PAGE,
    DEFAULT_PER_PAGE,
    formatErrorTitle
  } from './listLogic.js'

  defineOptions({
    name: 'CmsCollectsList'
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

  const model = createListModel({ fetchPage: fetchCollectList, state })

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
  .cms-collects-list .gva-pagination {
    margin-top: 16px;
    display: flex;
    justify-content: flex-end;
  }
</style>
