<template>
  <div class="cms-topics-page">
    <!-- 筛选栏 -->
    <div class="filter-bar">
      <el-input
        v-model="filters.wd"
        class="filter-wd"
        placeholder="关键词（名称/副标题/英文标识）"
        clearable
        :maxlength="MAX_WD_LENGTH"
        @keyup.enter="onSearch"
      />
      <el-select
        v-model="filters.status"
        class="filter-status"
        placeholder="状态"
        clearable
      >
        <el-option :label="statusLabel(TOPIC_STATUS.VISIBLE)" :value="TOPIC_STATUS.VISIBLE" />
        <el-option :label="statusLabel(TOPIC_STATUS.HIDDEN)" :value="TOPIC_STATUS.HIDDEN" />
      </el-select>
      <el-switch
        v-model="filters.recycle"
        class="filter-recycle"
        active-text="回收站"
        inactive-text="正常"
      />
      <el-button type="primary" @click="onSearch">查询</el-button>
      <el-button @click="onReset">重置</el-button>
    </div>

    <!-- 权限 / 未登录 / 错误状态 -->
    <el-result
      v-if="status === 'forbidden'"
      icon="warning"
      title="无权限"
      :sub-title="message || '当前账号没有 topic.read 权限，无法查看专题列表'"
    >
      <template #extra>
        <el-button type="primary" @click="load">重试</el-button>
      </template>
    </el-result>

    <el-result
      v-else-if="status === 'unauthenticated'"
      icon="error"
      title="未登录"
      :sub-title="message || '登录已过期，请重新登录'"
    />

    <el-result
      v-else-if="status === 'error'"
      icon="error"
      title="加载失败"
      :sub-title="message || '请求失败，请稍后重试'"
    >
      <template #extra>
        <el-button type="primary" @click="load">重试</el-button>
      </template>
    </el-result>

    <!-- 列表 -->
    <template v-else>
      <el-table
        v-loading="status === 'loading'"
        :data="rows"
        border
        stripe
        row-key="id"
        class="topics-table"
        :empty-text="status === 'empty' ? '暂无专题数据' : ''"
      >
        <el-table-column prop="id" label="ID" width="80" />
        <el-table-column label="封面" width="100">
          <template #default="{ row }">
            <el-image
              v-if="row.pic"
              :src="row.pic"
              fit="cover"
              class="topic-cover"
              :preview-src-list="[row.pic]"
              preview-teleported
            >
              <template #error>
                <span class="cover-fallback">无图</span>
              </template>
            </el-image>
            <span v-else class="cover-fallback">—</span>
          </template>
        </el-table-column>
        <el-table-column prop="name" label="名称" min-width="140" show-overflow-tooltip />
        <el-table-column prop="en" label="英文标识" min-width="120" show-overflow-tooltip />
        <el-table-column label="状态" width="90">
          <template #default="{ row }">
            <el-tag :type="statusTagType(row.status)" disable-transitions>
              {{ statusLabel(row.status) }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column prop="sort" label="排序" width="80" />
        <el-table-column prop="level" label="等级" width="80" />
        <el-table-column prop="hits" label="总点击" width="100" />
        <el-table-column prop="hits_day" label="今日" width="90" />
        <el-table-column prop="hits_week" label="本周" width="90" />
        <el-table-column prop="hits_month" label="本月" width="90" />
        <el-table-column prop="updated_at" label="更新时间" width="170" />
        <el-table-column label="回收" width="90">
          <template #default="{ row }">
            <el-tag v-if="row.recycled_at" type="warning" disable-transitions>已回收</el-tag>
            <el-tag v-else type="success" disable-transitions>正常</el-tag>
          </template>
        </el-table-column>
      </el-table>

      <!-- 分页 -->
      <div class="pagination-bar">
        <el-pagination
          v-model:current-page="currentPage"
          v-model:page-size="pageSize"
          :page-sizes="[20, 50, 100]"
          :total="pagination.total"
          layout="total, sizes, prev, pager, next, jumper"
          :disabled="status === 'loading'"
          @current-change="load"
          @size-change="onPageSizeChange"
        />
      </div>
    </template>
  </div>
</template>

<script setup>
  import { onMounted, reactive, ref } from 'vue'
  import { fetchTopicPage } from './api.js'
  import {
    MAX_WD_LENGTH,
    TOPIC_STATUS,
    buildQuery,
    statusLabel,
    statusTagType
  } from './listLogic.js'

  defineOptions({
    name: 'CmsTopicList'
  })

  const filters = reactive({
    wd: '',
    status: '',
    recycle: false
  })

  const currentPage = ref(1)
  const pageSize = ref(20)
  const rows = ref([])
  const pagination = reactive({
    page: 1,
    per_page: 20,
    total: 0,
    total_pages: 0
  })

  // status: idle | loading | ready | empty | forbidden | unauthenticated | error
  const status = ref('idle')
  const message = ref('')

  // load 组装查询参数 → 本地请求适配 → 归一化结果 → 驱动 加载/空/错误/权限 状态。
  const load = async () => {
    const { params, errors } = buildQuery({
      page: currentPage.value,
      perPage: pageSize.value,
      status: filters.status,
      wd: filters.wd,
      recycle: filters.recycle
    })
    if (errors.length) {
      status.value = 'error'
      message.value = errors[0].message
      return
    }

    status.value = 'loading'
    message.value = ''
    const result = await fetchTopicPage(params)
    if (!result.ok) {
      if (result.kind === 'forbidden' || result.kind === 'unauthenticated') {
        status.value = result.kind
      } else {
        status.value = 'error'
      }
      message.value = result.message || ''
      return
    }

    rows.value = result.items
    Object.assign(pagination, result.pagination)
    status.value = result.items.length === 0 ? 'empty' : 'ready'
  }

  const onSearch = () => {
    currentPage.value = 1
    load()
  }

  const onReset = () => {
    filters.wd = ''
    filters.status = ''
    filters.recycle = false
    currentPage.value = 1
    pageSize.value = 20
    load()
  }

  const onPageSizeChange = () => {
    currentPage.value = 1
    load()
  }

  onMounted(load)
</script>

<style scoped>
  .cms-topics-page {
    padding: 8px 0;
  }

  .filter-bar {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    margin-bottom: 16px;
  }

  .filter-wd {
    width: 260px;
  }

  .filter-status {
    width: 120px;
  }

  .filter-recycle {
    margin: 0 4px;
  }

  .topics-table {
    width: 100%;
  }

  .topic-cover {
    width: 60px;
    height: 40px;
    border-radius: 4px;
    display: block;
  }

  .cover-fallback {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 60px;
    height: 40px;
    color: #909399;
    font-size: 12px;
    background: #f5f7fa;
    border-radius: 4px;
  }

  .pagination-bar {
    display: flex;
    justify-content: flex-end;
    margin-top: 16px;
  }
</style>
