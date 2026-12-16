<template>
  <div class="cms-sites-list">
    <el-alert
      v-if="state.phase === 'forbidden'"
      title="无权限：缺少 site.read 权限，无法查看站点列表"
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
        <el-table-column align="left" label="站点名" prop="name" min-width="160" show-overflow-tooltip />
        <el-table-column align="left" label="关键词" prop="keywords" min-width="140" show-overflow-tooltip />
        <el-table-column align="left" label="描述" prop="description" min-width="180" show-overflow-tooltip />
        <el-table-column align="left" label="PC模板" prop="template_dir" width="110" show-overflow-tooltip />
        <el-table-column align="left" label="移动模板" prop="mob_template_dir" width="110" show-overflow-tooltip />
        <el-table-column align="left" label="广告目录" prop="ads_dir" width="110" show-overflow-tooltip />
        <el-table-column align="left" label="地图目录" prop="map_dir" width="110" show-overflow-tooltip />
        <el-table-column align="left" label="HTML目录" prop="html_dir" width="110" show-overflow-tooltip />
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
            description="暂无站点数据"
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
  import { fetchSiteList } from './api.js'
  import {
    createListModel,
    DEFAULT_PAGE,
    DEFAULT_PER_PAGE,
    STATUS_ENABLED,
    formatErrorTitle
  } from './listLogic.js'

  defineOptions({
    name: 'CmsSitesList'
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

  const model = createListModel({ fetchPage: fetchSiteList, state })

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
  .cms-sites-list .gva-pagination {
    margin-top: 16px;
    display: flex;
    justify-content: flex-end;
  }
</style>
