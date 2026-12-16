<template>
  <div class="cms-actors-page">
    <!-- 查询区：契约筛选键 type_id/status/level/pic/wd/recycle -->
    <div class="gva-search-box">
      <el-form ref="searchForm" :inline="true" :model="searchInfo" @submit.prevent>
        <el-form-item label="关键词">
          <el-input
            v-model="searchInfo.wd"
            placeholder="姓名 / 英文名 / 别名"
            clearable
            @keyup.enter="onSubmit"
          />
        </el-form-item>
        <el-form-item label="分类 ID">
          <el-input
            v-model="searchInfo.type_id"
            placeholder="type_id"
            clearable
            @keyup.enter="onSubmit"
          />
        </el-form-item>
        <el-form-item label="状态">
          <el-select v-model="searchInfo.status" placeholder="全部" clearable style="width: 110px">
            <el-option label="启用" :value="1" />
            <el-option label="禁用" :value="0" />
          </el-select>
        </el-form-item>
        <el-form-item label="级别">
          <el-input
            v-model="searchInfo.level"
            placeholder="0-9"
            clearable
            @keyup.enter="onSubmit"
          />
        </el-form-item>
        <el-form-item label="图片">
          <el-select v-model="searchInfo.pic" placeholder="全部" clearable style="width: 130px">
            <el-option label="无图" value="empty" />
            <el-option label="外链图" value="external" />
            <el-option label="同步失败" value="sync_failed" />
          </el-select>
        </el-form-item>
        <el-form-item label="回收站">
          <el-select v-model="searchInfo.recycle" placeholder="否" clearable style="width: 90px">
            <el-option label="是" :value="1" />
            <el-option label="否" :value="0" />
          </el-select>
        </el-form-item>
        <el-form-item>
          <el-button type="primary" icon="search" @click="onSubmit">查询</el-button>
          <el-button icon="refresh" @click="onReset">重置</el-button>
        </el-form-item>
      </el-form>
    </div>

    <div class="gva-table-box">
      <!-- 错误 / 无权限状态：403 视为权限态，其余按加载失败提示 -->
      <el-alert
        v-if="error"
        :title="errorTitle"
        :type="errorType"
        :closable="false"
        show-icon
        class="cms-actors-alert"
      />

      <el-table v-loading="loading" :data="tableData" row-key="id">
        <el-table-column align="left" label="ID" min-width="70" prop="id" />
        <el-table-column align="left" label="姓名" min-width="150" prop="name" />
        <el-table-column align="left" label="英文名" min-width="150" prop="en" />
        <el-table-column align="left" label="分类" min-width="80" prop="type_id" />
        <el-table-column align="left" label="状态" min-width="90">
          <template #default="scope">
            <el-tag :type="statusTagType(scope.row)">
              {{ statusText(scope.row) }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column align="left" label="级别" min-width="70" prop="level" />
        <el-table-column align="left" label="点击" min-width="90" prop="hits" />
        <el-table-column align="left" label="更新时间" min-width="170">
          <template #default="scope">
            {{ formatDate(scope.row.updated_at) }}
          </template>
        </el-table-column>
        <template #empty>
          <el-empty v-if="!error" description="暂无演员数据" :image-size="80" />
        </template>
      </el-table>

      <div class="gva-pagination">
        <el-pagination
          :current-page="pagination.page"
          :page-size="pagination.perPage"
          :page-sizes="[10, 20, 50, 100]"
          :total="pagination.total"
          layout="total, sizes, prev, pager, next, jumper"
          @current-change="handleCurrentChange"
          @size-change="handleSizeChange"
        />
      </div>
    </div>
  </div>
</template>

<script setup>
  import { computed, reactive, ref } from 'vue'
  import service from '@/utils/request'
  import { fetchActors, ActorListError } from './actors.js'

  defineOptions({
    name: 'Actors'
  })

  const loading = ref(false)
  const error = ref(null)
  const tableData = ref([])
  const pagination = reactive({ page: 1, perPage: 20, total: 0, totalPages: 0 })

  const searchInfo = reactive({
    wd: '',
    type_id: '',
    status: '',
    level: '',
    pic: '',
    recycle: ''
  })

  const emptySearch = () => ({
    wd: '',
    type_id: '',
    status: '',
    level: '',
    pic: '',
    recycle: ''
  })

  // 只提交非空筛选键；0（status/recycle）也是有效值，不能丢弃。
  const buildFilters = () => {
    const filters = {}
    for (const key of ['type_id', 'status', 'level', 'pic', 'wd', 'recycle']) {
      const v = searchInfo[key]
      if (v !== '' && v !== null && v !== undefined) filters[key] = v
    }
    return filters
  }

  const getTableData = async () => {
    loading.value = true
    error.value = null
    try {
      const result = await fetchActors(service, {
        page: pagination.page,
        perPage: pagination.perPage,
        filters: buildFilters()
      })
      tableData.value = result.items
      pagination.page = result.pagination.page
      pagination.perPage = result.pagination.perPage
      pagination.total = result.pagination.total
      pagination.totalPages = result.pagination.totalPages
    } catch (err) {
      tableData.value = []
      error.value =
        err instanceof ActorListError
          ? err
          : { code: 'error', httpStatus: 0, message: String((err && err.message) || err) }
    } finally {
      loading.value = false
    }
  }

  const isForbidden = computed(
    () => error.value && (error.value.httpStatus === 403 || error.value.code === 'forbidden')
  )

  const errorTitle = computed(() => {
    if (!error.value) return ''
    if (isForbidden.value) return '无权限访问演员列表（缺少 actor.read 权限）'
    if (error.value.httpStatus === 422) {
      return `查询参数不合法：${error.value.message || error.value.code}`
    }
    return `加载失败：${error.value.message || error.value.code}`
  })

  const errorType = computed(() => (isForbidden.value ? 'warning' : 'error'))

  const statusText = (row) => {
    if (row && row.recycled_at) return '已回收'
    return row && row.status === 1 ? '启用' : '禁用'
  }

  const statusTagType = (row) => {
    if (row && row.recycled_at) return 'info'
    return row && row.status === 1 ? 'success' : 'info'
  }

  const onSubmit = () => {
    pagination.page = 1
    getTableData()
  }

  const onReset = () => {
    Object.assign(searchInfo, emptySearch())
    pagination.page = 1
    getTableData()
  }

  const handleCurrentChange = (page) => {
    pagination.page = page
    getTableData()
  }

  const handleSizeChange = (size) => {
    pagination.perPage = size
    pagination.page = 1
    getTableData()
  }

  const formatDate = (value) => {
    if (!value) return '-'
    const s = String(value)
    if (s.includes('T')) return s.replace('T', ' ').slice(0, 19)
    return s.slice(0, 19)
  }

  getTableData()
</script>

<style scoped>
  .cms-actors-alert {
    margin-bottom: 12px;
  }
</style>
