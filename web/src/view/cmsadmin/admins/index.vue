<template>
  <div class="cms-admins-list">
    <div class="gva-search-box">
      <el-form :inline="true" :model="searchInfo" @submit.prevent>
        <el-form-item label="账号">
          <el-input
            v-model="searchInfo.name"
            placeholder="请输入账号名"
            clearable
            style="width: 200px"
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
          <el-button type="primary" icon="search" :loading="loading" @click="onSearch">
            查询
          </el-button>
          <el-button icon="refresh" @click="onReset">重置</el-button>
        </el-form-item>
      </el-form>
    </div>

    <div class="gva-table-box">
      <!-- 权限不足：403 admin.read 缺失 -->
      <el-alert
        v-if="state === 'forbidden'"
        type="warning"
        :closable="false"
        show-icon
        title="无权限访问"
        description="当前账号缺少 admin.read 权限点，无法查看管理员列表。"
      />

      <!-- 加载失败 -->
      <el-alert
        v-else-if="state === 'error'"
        type="error"
        :closable="false"
        show-icon
        title="加载失败"
      >
        <div class="cms-admins-list__error">
          <span>{{ errorMessage }}</span>
          <el-button size="small" type="danger" plain @click="load">重试</el-button>
        </div>
      </el-alert>

      <!-- 列表 / 空态 -->
      <template v-else>
        <el-table v-loading="state === 'loading'" :data="rows" row-key="id" border>
          <el-table-column align="left" label="ID" prop="id" min-width="70" />
          <el-table-column align="left" label="账号" prop="name" min-width="180" />
          <el-table-column align="left" label="状态" min-width="100">
            <template #default="scope">
              <el-tag :type="scope.row.status === STATUS_ENABLED ? 'success' : 'info'">
                {{ scope.row.statusLabel }}
              </el-tag>
            </template>
          </el-table-column>
          <el-table-column align="left" label="角色ID" prop="authorityId" min-width="90" />
          <template #empty>
            <el-empty description="暂无管理员数据" />
          </template>
        </el-table>

        <div class="gva-pagination">
          <el-pagination
            v-model:current-page="page"
            v-model:page-size="perPage"
            :page-sizes="[10, 20, 30, 50, 100]"
            :total="total"
            layout="total, sizes, prev, pager, next, jumper"
            @current-change="load"
            @size-change="onSizeChange"
          />
        </div>
      </template>
    </div>
  </div>
</template>

<script setup>
  import { computed, onMounted, reactive, ref } from 'vue'
  import { fetchAdminList } from './api.js'
  import {
    DEFAULT_PAGE,
    DEFAULT_PER_PAGE,
    STATUS_ENABLED,
    STATUS_DISABLED,
    classifyState,
    errorKind,
    loadListPage
  } from './listLogic.js'

  defineOptions({
    name: 'CmsAdminsList'
  })

  const loading = ref(false)
  const forbidden = ref(false)
  const errorMessage = ref('')
  const rows = ref([])
  const total = ref(0)
  const page = ref(DEFAULT_PAGE)
  const perPage = ref(DEFAULT_PER_PAGE)

  const searchInfo = reactive({
    name: '',
    status: null
  })

  const state = computed(() =>
    classifyState({
      loading: loading.value,
      forbidden: forbidden.value,
      error: !!errorMessage.value,
      rows: rows.value
    })
  )

  async function load(nextPage) {
    if (typeof nextPage === 'number' && nextPage > 0) {
      page.value = nextPage
    }
    loading.value = true
    forbidden.value = false
    errorMessage.value = ''
    try {
      const result = await loadListPage(fetchAdminList, {
        page: page.value,
        perPage: perPage.value,
        name: searchInfo.name,
        status: searchInfo.status
      })
      if (result.ok) {
        rows.value = result.rows
        total.value = result.total
      } else {
        errorMessage.value = result.error
      }
    } catch (err) {
      const kind = errorKind(err)
      if (kind === 'forbidden') {
        forbidden.value = true
      } else if (kind === 'unauthorized') {
        // 401 已由共享请求层处理（跳转登录），这里只给占位提示。
        errorMessage.value = '登录已过期'
      } else {
        errorMessage.value = '加载失败，请稍后重试'
      }
    } finally {
      loading.value = false
    }
  }

  function onSearch() {
    page.value = DEFAULT_PAGE
    load()
  }

  function onReset() {
    searchInfo.name = ''
    searchInfo.status = null
    page.value = DEFAULT_PAGE
    perPage.value = DEFAULT_PER_PAGE
    load()
  }

  function onSizeChange() {
    page.value = DEFAULT_PAGE
    load()
  }

  onMounted(() => {
    load()
  })
</script>

<style scoped>
  .cms-admins-list__error {
    display: flex;
    align-items: center;
    gap: 12px;
  }
</style>
