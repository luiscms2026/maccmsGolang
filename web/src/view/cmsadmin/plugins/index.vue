<template>
  <div class="cms-plugins">
    <div class="gva-search-box">
      <el-form :inline="true" :model="searchInfo" @submit.prevent="onSearch">
        <el-form-item label="关键词">
          <el-input
            v-model="searchInfo.search"
            placeholder="插件 slug / 名称 / 简介"
            clearable
            :maxlength="MAX_SEARCH_CODE_POINTS"
            show-word-limit
            @keyup.enter="onSearch"
            @clear="onSearch"
          />
        </el-form-item>
        <el-form-item>
          <el-button type="primary" icon="search" @click="onSearch">
            查询
          </el-button>
          <el-button icon="refresh" @click="onReset"> 重置 </el-button>
        </el-form-item>
      </el-form>
    </div>

    <div class="gva-table-box">
      <!-- 无插件查看权限（plugin.read） -->
      <el-result
        v-if="state === VIEW_STATE.FORBIDDEN"
        icon="warning"
        title="403"
        sub-title="无插件查看权限（缺少 plugin.read 权限点）"
      >
        <template #extra>
          <el-button type="primary" @click="getTableData">重试</el-button>
        </template>
      </el-result>

      <!-- 登录失效 -->
      <el-result
        v-else-if="state === VIEW_STATE.UNAUTHORIZED"
        icon="warning"
        title="401"
        sub-title="登录已失效，请重新登录"
      />

      <!-- 加载失败（网络 / 5xx / 参数校验） -->
      <el-result
        v-else-if="state === VIEW_STATE.ERROR"
        icon="error"
        title="加载失败"
        sub-title="插件清单加载失败，请稍后重试"
      >
        <template #extra>
          <el-button type="primary" @click="getTableData">重试</el-button>
        </template>
      </el-result>

      <template v-else>
        <div v-if="legacyCatalog" class="cms-plugins-hint">
          <el-tag type="info" effect="plain">已合并旧目录元数据</el-tag>
        </div>
        <el-table
          v-loading="state === VIEW_STATE.LOADING"
          :data="tableData"
          row-key="slug"
        >
          <el-table-column align="left" label="标识" prop="slug" min-width="140" />
          <el-table-column align="left" label="名称" prop="name" min-width="180" />
          <el-table-column align="left" label="版本" prop="version" min-width="90" />
          <el-table-column align="left" label="作者" prop="author" min-width="120" />
          <el-table-column align="left" label="状态" min-width="90">
            <template #default="scope">
              <el-tag :type="statusTagType(scope.row.status)">
                {{ statusLabel(scope.row.status) }}
              </el-tag>
            </template>
          </el-table-column>
          <el-table-column align="left" label="钩子" min-width="200">
            <template #default="scope">
              <template v-if="scope.row.hooks && scope.row.hooks.length">
                <el-tag
                  v-for="hook in scope.row.hooks"
                  :key="hook"
                  type="info"
                  effect="plain"
                  class="cms-plugins-hook-tag"
                >
                  {{ hook }}
                </el-tag>
              </template>
              <span v-else>-</span>
            </template>
          </el-table-column>
          <el-table-column align="left" label="安装时间" min-width="160">
            <template #default="scope">
              {{ formatTimestamp(scope.row.installed_at) }}
            </template>
          </el-table-column>
          <el-table-column align="left" label="更新时间" min-width="160">
            <template #default="scope">
              {{ formatTimestamp(scope.row.updated_at) }}
            </template>
          </el-table-column>
          <template #empty>
            <el-empty description="暂无匹配的插件" :image-size="80" />
          </template>
        </el-table>
        <div class="gva-pagination">
          <el-pagination
            :current-page="page"
            :page-size="pageSize"
            :page-sizes="[10, 20, 50, 100]"
            :total="total"
            layout="total, sizes, prev, pager, next, jumper"
            @current-change="handleCurrentChange"
            @size-change="handleSizeChange"
          />
        </div>
      </template>
    </div>
  </div>
</template>

<script setup>
  import { ref } from 'vue'
  import { ElMessage } from 'element-plus'
  import {
    MAX_SEARCH_CODE_POINTS,
    VIEW_STATE,
    buildQuery,
    normalizeListResponse,
    classifyError,
    statusLabel,
    statusTagType,
    formatTimestamp
  } from './listLogic.js'
  import { getPluginList } from './api.js'

  defineOptions({
    name: 'CmsPluginList'
  })

  const searchInfo = ref({ search: '' })
  const page = ref(1)
  const pageSize = ref(10)
  const total = ref(0)
  const tableData = ref([])
  const legacyCatalog = ref(false)
  const state = ref(VIEW_STATE.LOADING)

  const getTableData = async () => {
    const { params, errors } = buildQuery({
      search: searchInfo.value.search,
      page: page.value,
      pageSize: pageSize.value
    })
    if (errors.length) {
      ElMessage.error(errors[0].message)
      return
    }
    state.value = VIEW_STATE.LOADING
    try {
      const res = await getPluginList(params)
      const view = normalizeListResponse(res?.data)
      tableData.value = view.items
      total.value = view.total
      legacyCatalog.value = view.legacyCatalog
      state.value = view.items.length ? VIEW_STATE.READY : VIEW_STATE.EMPTY
    } catch (err) {
      state.value = classifyError(err)
    }
  }

  const onSearch = () => {
    page.value = 1
    getTableData()
  }

  const onReset = () => {
    searchInfo.value = { search: '' }
    page.value = 1
    getTableData()
  }

  const handleSizeChange = (val) => {
    pageSize.value = val
    page.value = 1
    getTableData()
  }

  const handleCurrentChange = (val) => {
    page.value = val
    getTableData()
  }

  getTableData()
</script>

<style scoped>
  .cms-plugins-hint {
    margin-bottom: 8px;
  }

  .cms-plugins-hook-tag {
    margin-right: 4px;
  }
</style>
