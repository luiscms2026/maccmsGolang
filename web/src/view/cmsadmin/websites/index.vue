<template>
  <div class="cms-websites-list">
    <!-- 筛选栏：v11 `status` 参数过滤 is_locked（锁定），`audit` 参数过滤
         status（审核/收录），命名与后端契约一致 -->
    <div class="filter-bar">
      <el-input
        v-model="filters.wd"
        class="filter-wd"
        placeholder="关键词（名称/副标题）"
        clearable
        :maxlength="MAX_WD_LENGTH"
        @keyup.enter="onSearch"
      />
      <el-select v-model="filters.audit" class="filter-select" placeholder="审核状态" clearable>
        <el-option label="待审核" :value="STATUS_PENDING" />
        <el-option label="已审核" :value="STATUS_APPROVED" />
      </el-select>
      <el-select v-model="filters.status" class="filter-select" placeholder="锁定状态" clearable>
        <el-option label="正常" :value="UNLOCKED" />
        <el-option label="已锁定" :value="LOCKED" />
      </el-select>
      <el-select v-model="filters.level" class="filter-select" placeholder="推荐级别" clearable>
        <el-option v-for="n in 10" :key="n - 1" :label="String(n - 1)" :value="n - 1" />
      </el-select>
      <el-input
        v-model="filters.typeId"
        class="filter-type"
        placeholder="分类 ID"
        clearable
        @keyup.enter="onSearch"
      />
      <el-select v-model="filters.order" class="filter-order" placeholder="排序">
        <el-option
          v-for="o in ALLOWED_ORDERS"
          :key="o"
          :label="orderLabel(o)"
          :value="o"
        />
      </el-select>
      <el-switch
        v-model="filters.recycle"
        class="filter-recycle"
        active-text="回收站"
        inactive-text="正常"
      />
      <el-button type="primary" icon="search" @click="onSearch">查询</el-button>
      <el-button icon="refresh" @click="onReset">重置</el-button>
    </div>

    <!-- 权限不足 -->
    <el-alert
      v-if="state.phase === 'forbidden'"
      title="无权限：缺少 website.read 权限，无法查看网址列表"
      type="warning"
      show-icon
      :closable="false"
      class="mb-3"
    />
    <!-- 加载失败 -->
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
        <el-table-column label="封面" width="90">
          <template #default="scope">
            <el-image
              v-if="scope.row.pic"
              :src="scope.row.pic"
              fit="cover"
              class="website-cover"
              :preview-src-list="[scope.row.pic]"
              preview-teleported
            >
              <template #error>
                <span class="cover-fallback">无图</span>
              </template>
            </el-image>
            <span v-else class="cover-fallback">—</span>
          </template>
        </el-table-column>
        <el-table-column align="left" label="名称" prop="name" min-width="160" show-overflow-tooltip />
        <el-table-column align="left" label="英文标识" prop="en" min-width="120" show-overflow-tooltip />
        <el-table-column align="left" label="分类ID" prop="type_id" width="90" />
        <el-table-column align="left" label="父分类ID" prop="type_id_1" width="100" />
        <el-table-column align="left" label="审核" width="90">
          <template #default="scope">
            <el-tag :type="statusTagType(scope.row.status)" disable-transitions>
              {{ scope.row.statusLabel }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column align="left" label="锁定" width="90">
          <template #default="scope">
            <el-tag :type="lockedTagType(scope.row.is_locked)" disable-transitions>
              {{ scope.row.lockedLabel }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column align="left" label="等级" prop="level" width="70" />
        <el-table-column align="left" label="排序" prop="sort" width="80" />
        <el-table-column align="left" label="跳转地址" prop="jump_url" min-width="160" show-overflow-tooltip />
        <el-table-column align="left" label="总点击" prop="hits" width="100" />
        <el-table-column align="left" label="今日" prop="hits_day" width="90" />
        <el-table-column align="left" label="本周" prop="hits_week" width="90" />
        <el-table-column align="left" label="本月" prop="hits_month" width="90" />
        <el-table-column align="left" label="更新时间" prop="updated_at" width="170" />
        <el-table-column align="left" label="回收" width="90">
          <template #default="scope">
            <el-tag v-if="scope.row.recycled_at" type="warning" disable-transitions>已回收</el-tag>
            <el-tag v-else type="success" disable-transitions>正常</el-tag>
          </template>
        </el-table-column>

        <template #empty>
          <el-empty v-if="state.phase !== 'loading'" description="暂无网址数据" />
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
  import { fetchWebsiteList } from './api.js'
  import {
    createListModel,
    DEFAULT_PAGE,
    DEFAULT_PER_PAGE,
    MAX_WD_LENGTH,
    ALLOWED_ORDERS,
    STATUS_PENDING,
    STATUS_APPROVED,
    UNLOCKED,
    LOCKED,
    statusTagType,
    lockedTagType,
    orderLabel,
    formatErrorTitle
  } from './listLogic.js'

  defineOptions({
    name: 'CmsWebsitesList'
  })

  const filters = reactive({
    wd: '',
    audit: null,
    status: null,
    level: null,
    typeId: null,
    order: null,
    recycle: false
  })

  const state = reactive({
    phase: 'idle',
    items: [],
    pagination: { page: DEFAULT_PAGE, per_page: DEFAULT_PER_PAGE, total: 0, total_pages: 0 },
    error: null,
    query: {
      page: DEFAULT_PAGE,
      perPage: DEFAULT_PER_PAGE,
      order: null,
      recycle: 0,
      typeId: null,
      level: null,
      status: null,
      audit: null,
      pic: '',
      wd: ''
    }
  })

  const model = createListModel({ fetchPage: fetchWebsiteList, state })

  const load = () => model.load()

  // 同步筛选栏到查询状态（分页/筛选共用同一 state.query）。
  function syncFilters() {
    model.setQuery({
      order: filters.order,
      recycle: filters.recycle,
      typeId: filters.typeId,
      level: filters.level,
      status: filters.status,
      audit: filters.audit,
      pic: '',
      wd: filters.wd
    })
  }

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
    syncFilters()
    load()
  }

  const onReset = () => {
    filters.wd = ''
    filters.audit = null
    filters.status = null
    filters.level = null
    filters.typeId = null
    filters.order = null
    filters.recycle = false
    model.setQuery({
      page: DEFAULT_PAGE,
      perPage: DEFAULT_PER_PAGE,
      order: null,
      recycle: 0,
      typeId: null,
      level: null,
      status: null,
      audit: null,
      pic: '',
      wd: ''
    })
    load()
  }

  const errorTitle = computed(() => formatErrorTitle(state.error))

  onMounted(() => {
    load()
  })
</script>

<style scoped>
  .cms-websites-list .filter-bar {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    margin-bottom: 16px;
  }

  .cms-websites-list .filter-wd {
    width: 220px;
  }

  .cms-websites-list .filter-select {
    width: 120px;
  }

  .cms-websites-list .filter-type {
    width: 120px;
  }

  .cms-websites-list .filter-order {
    width: 150px;
  }

  .cms-websites-list .filter-recycle {
    margin: 0 4px;
  }

  .cms-websites-list .website-cover {
    width: 60px;
    height: 40px;
    border-radius: 4px;
    display: block;
  }

  .cms-websites-list .cover-fallback {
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

  .cms-websites-list .gva-pagination {
    margin-top: 16px;
    display: flex;
    justify-content: flex-end;
  }
</style>
