<template>
  <div class="cms-users-list">
    <div class="gva-search-box">
      <el-form :inline="true" :model="filters" @submit.prevent>
        <el-form-item label="账号">
          <el-input
            v-model="filters.name"
            placeholder="账号名"
            clearable
            @keyup.enter="onSearch"
          />
        </el-form-item>
        <el-form-item label="昵称">
          <el-input
            v-model="filters.nick_name"
            placeholder="昵称"
            clearable
            @keyup.enter="onSearch"
          />
        </el-form-item>
        <el-form-item label="状态">
          <el-select v-model="filters.status" placeholder="全部" clearable>
            <el-option label="待激活" :value="STATUS_PENDING" />
            <el-option label="正常" :value="STATUS_NORMAL" />
            <el-option label="封禁" :value="STATUS_BANNED" />
          </el-select>
        </el-form-item>
        <el-form-item label="会员组">
          <el-input
            v-model="filters.group_id"
            placeholder="会员组ID"
            clearable
            @keyup.enter="onSearch"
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

    <el-alert
      v-if="state.phase === 'forbidden'"
      title="无权限：缺少 user.read 权限，无法查看会员列表"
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
        border
      >
        <el-table-column align="left" label="ID" prop="id" width="70" />
        <el-table-column align="left" label="账号" prop="name" min-width="120" show-overflow-tooltip />
        <el-table-column align="left" label="昵称" prop="nick_name" min-width="110" show-overflow-tooltip />
        <el-table-column align="left" label="会员组" min-width="120">
          <template #default="scope">
            <el-tag
              v-for="gid in displayGroupIds(scope.row)"
              :key="gid"
              type="info"
              size="small"
              disable-transitions
            >
              {{ gid }}
            </el-tag>
            <span v-if="displayGroupIds(scope.row).length === 0">—</span>
          </template>
        </el-table-column>
        <el-table-column align="left" label="状态" width="90">
          <template #default="scope">
            <el-tag :type="statusTagType(scope.row.status)" disable-transitions>
              {{ statusLabel(scope.row.status) }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column align="left" label="积分" prop="points" width="90" />
        <el-table-column align="left" label="冻结积分" prop="points_froze" width="100" />
        <el-table-column align="left" label="VIP到期" prop="vip_end_at" min-width="160" />
        <el-table-column align="left" label="邀请码" width="110">
          <template #default="scope">
            <el-tag v-if="scope.row.invite_code" type="info" size="small" disable-transitions>
              {{ scope.row.invite_code }}
            </el-tag>
            <span v-else>—</span>
          </template>
        </el-table-column>
        <el-table-column align="left" label="注册时间" prop="created_at" min-width="160" />
        <el-table-column label="操作" width="90" fixed="right">
          <template #default="{ row }">
            <router-link :to="{ name: 'cms-user-manage', query: { id: row.id } }">管理</router-link>
          </template>
        </el-table-column>

        <template #empty>
          <el-empty
            v-if="state.phase !== 'loading'"
            description="暂无会员数据"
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
  import { fetchUserList } from './api.js'
  import {
    createListModel,
    STATUS_PENDING,
    STATUS_NORMAL,
    STATUS_BANNED,
    statusLabel,
    statusTagType,
    displayGroupIds,
    formatErrorTitle
  } from './listLogic.js'

  defineOptions({
    name: 'CmsUsersList'
  })

  // 筛选表单（暴露 v11 admin-ui 的 4 个筛选项；完整字段集在 listLogic.js 的
  // userFilterFields 中统一校验，保证按契约构建查询、不发非法键）。日期区间
  // 筛选（vip_end_from/to、created_from/to）契约已支持但页面不暴露，与 v11
  // admin-ui 只提供 4 个筛选项一致。
  const filters = reactive({
    name: '',
    nick_name: '',
    status: '',
    group_id: ''
  })

  const state = reactive({
    phase: 'idle',
    items: [],
    pagination: { page: 1, per_page: 20, total: 0, total_pages: 0 },
    error: null,
    query: {
      page: 1,
      perPage: 20,
      filters: {}
    }
  })

  const model = createListModel({ fetchPage: fetchUserList, state })

  const currentFilters = () => ({ ...filters })

  const load = () => model.load()

  const onSearch = () => {
    model.setQuery({ page: 1, filters: currentFilters() })
    load()
  }

  const onReset = () => {
    filters.name = ''
    filters.nick_name = ''
    filters.status = ''
    filters.group_id = ''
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

  // computed：模板 `:title="errorTitle"` 会自动解包为字符串，而不是把函数
  // 本身传给 el-alert。GVA 信封无 trace_id，仅展示 msg 文本。
  const errorTitle = computed(() => formatErrorTitle(state.error))

  onMounted(() => {
    model.setQuery({ filters: currentFilters() })
    load()
  })
</script>

<style scoped>
  .cms-users-list .gva-pagination {
    margin-top: 16px;
    display: flex;
    justify-content: flex-end;
  }
</style>
