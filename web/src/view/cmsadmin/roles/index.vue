<template>
  <div class="cms-role-list">
    <div class="gva-search-box">
      <el-form :inline="true" :model="filters" @submit.prevent>
        <el-form-item label="关键词">
          <el-input
            v-model="filters.wd"
            placeholder="角色名 / 英文名"
            clearable
            @keyup.enter="onSearch"
          />
        </el-form-item>
        <el-form-item label="影片ID">
          <el-input
            v-model="vodId"
            placeholder="vod_id"
            clearable
            @keyup.enter="onSearch"
          />
        </el-form-item>
        <el-form-item label="状态">
          <el-select v-model="filters.status" placeholder="全部" clearable>
            <el-option label="启用" :value="1" />
            <el-option label="禁用" :value="0" />
          </el-select>
        </el-form-item>
        <el-form-item label="等级">
          <el-select v-model="filters.level" placeholder="全部" clearable>
            <el-option v-for="n in 10" :key="n - 1" :label="String(n - 1)" :value="n - 1" />
          </el-select>
        </el-form-item>
        <el-form-item label="图片">
          <el-select v-model="filters.pic" placeholder="全部" clearable>
            <el-option v-for="p in PIC_OPTIONS" :key="p" :label="picLabel(p)" :value="p" />
          </el-select>
        </el-form-item>
        <el-form-item label="回收站">
          <el-switch v-model="filters.recycle" />
        </el-form-item>
        <el-form-item>
          <el-button type="primary" icon="search" @click="onSearch">
            查询
          </el-button>
          <el-button icon="refresh" @click="onReset"> 重置 </el-button>
        </el-form-item>
      </el-form>
    </div>

    <el-alert
      v-if="state.phase === 'forbidden'"
      title="无权限：缺少 role.read 权限，无法查看角色列表"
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
        <el-table-column align="left" label="图片" width="90">
          <template #default="scope">
            <el-image
              v-if="scope.row.pic"
              :src="scope.row.pic"
              fit="cover"
              style="width: 56px; height: 76px"
              :preview-src-list="[scope.row.pic]"
              :preview-teleported="true"
            />
            <span v-else class="text-gray-400">—</span>
          </template>
        </el-table-column>
        <el-table-column align="left" label="角色名" min-width="150" show-overflow-tooltip>
          <template #default="scope">
            {{ scope.row.name }}
          </template>
        </el-table-column>
        <el-table-column align="left" label="英文名" prop="en" min-width="130" show-overflow-tooltip />
        <el-table-column align="left" label="所属影片" min-width="140" show-overflow-tooltip>
          <template #default="scope">
            {{ vodDisplay(scope.row) }}
          </template>
        </el-table-column>
        <el-table-column align="left" label="演员" min-width="120" show-overflow-tooltip>
          <template #default="scope">
            {{ actorDisplay(scope.row) }}
          </template>
        </el-table-column>
        <el-table-column align="left" label="状态" width="80">
          <template #default="scope">
            <el-tag :type="scope.row.status ? 'success' : 'info'" disable-transitions>
              {{ statusLabel(scope.row.status) }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column align="left" label="锁定" width="70">
          <template #default="scope">
            <el-tag v-if="scope.row.is_locked" type="danger" disable-transitions>锁</el-tag>
            <span v-else>—</span>
          </template>
        </el-table-column>
        <el-table-column align="left" label="等级" prop="level" width="70" />
        <el-table-column align="left" label="排序" prop="sort" width="80" />
        <el-table-column align="left" label="点击" prop="hits" width="90" />
        <el-table-column align="left" label="更新时间" min-width="160">
          <template #default="scope">{{ formatDate(scope.row.updated_at) }}</template>
        </el-table-column>
        <el-table-column v-if="filters.recycle" align="left" label="回收时间" min-width="160">
          <template #default="scope">{{ formatDate(scope.row.recycled_at) }}</template>
        </el-table-column>

        <template #empty>
          <el-empty
            v-if="state.phase !== 'loading'"
            :description="state.phase === 'empty' ? '暂无角色数据' : '暂无角色数据'"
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
  import { formatDate } from '@/utils/format'
  import { fetchRoleList } from './api.js'
  import {
    createListModel,
    PIC_OPTIONS,
    statusLabel,
    picLabel,
    formatErrorTitle
  } from './listLogic.js'

  defineOptions({
    name: 'CmsRoleList'
  })

  // 筛选表单（暴露契约允许的字段子集；完整字段集在 listLogic.js 的
  // roleFilterFields 中统一校验，保证按契约构建查询、不发非法键）。
  const filters = reactive({
    wd: '',
    status: '',
    level: '',
    pic: '',
    recycle: false
  })

  // vod_id 是 GET /admin/roles 的独立查询参数（非筛选字段），只接受正整数；
  // 提供时列表按 sort ASC, id ASC 返回（同一影片内的展示顺序）。
  const vodId = ref('')

  const state = reactive({
    phase: 'idle',
    items: [],
    pagination: { page: 1, per_page: 20, total: 0, total_pages: 0 },
    error: null,
    query: {
      page: 1,
      perPage: 20,
      vodId: '',
      filters: {}
    }
  })

  const model = createListModel({ fetchPage: fetchRoleList, state })

  const currentFilters = () => ({ ...filters })

  const load = () => model.load()

  const onSearch = () => {
    model.setQuery({
      page: 1,
      vodId: vodId.value,
      filters: currentFilters()
    })
    load()
  }

  const onReset = () => {
    filters.wd = ''
    filters.status = ''
    filters.level = ''
    filters.pic = ''
    filters.recycle = false
    vodId.value = ''
    onSearch()
  }

  const handleCurrentChange = (page) => {
    model.setQuery({ page })
    load()
  }

  const handleSizeChange = (perPage) => {
    model.setQuery({ page: 1, perPage })
    load()
  }

  // 展示所属影片：优先服务端富化的 vod_name，缺省退回 vod_id，不伪造。
  const vodDisplay = (row) => {
    if (!row) return '—'
    if (row.vod_name) return row.vod_name
    if (row.vod_id === null || row.vod_id === undefined || row.vod_id === 0) return '—'
    return `#${row.vod_id}`
  }

  // 展示演员：优先 actor_name，缺省退回 actor_id，不伪造。
  const actorDisplay = (row) => {
    if (!row) return '—'
    if (row.actor_name) return row.actor_name
    if (row.actor_id === null || row.actor_id === undefined || row.actor_id === 0) return '—'
    return `#${row.actor_id}`
  }

  // computed：模板 `:title="errorTitle"` 会自动解包为字符串，而不是把函数
  // 本身传给 el-alert。GVA 信封无 trace_id，仅展示 msg 文本。
  const errorTitle = computed(() => formatErrorTitle(state.error))

  onMounted(() => {
    model.setQuery({ vodId: vodId.value, filters: currentFilters() })
    load()
  })
</script>

<style scoped>
  .cms-role-list .gva-pagination {
    margin-top: 16px;
    display: flex;
    justify-content: flex-end;
  }
</style>
