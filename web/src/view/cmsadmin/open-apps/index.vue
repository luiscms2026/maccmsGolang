<template>
  <div class="cms-open-apps">
    <!-- 查询区：仅 page/per_page/status 白名单键，status 0/1 -->
    <div class="gva-search-box">
      <el-form :inline="true" :model="searchInfo" @submit.prevent>
        <el-form-item label="状态">
          <el-select v-model="searchInfo.status" placeholder="全部" clearable style="width: 120px">
            <el-option label="启用" :value="STATUS_ENABLED" />
            <el-option label="禁用" :value="STATUS_DISABLED" />
          </el-select>
        </el-form-item>
        <el-form-item>
          <el-button type="primary" icon="search" :loading="loading" @click="onSearch">查询</el-button>
          <el-button icon="refresh" @click="onReset">重置</el-button>
        </el-form-item>
      </el-form>
    </div>

    <div class="gva-table-box">
      <!-- 加载中：表格骨架 + loading 遮罩 -->
      <el-table
        v-if="state === VIEW_STATE.LOADING || state === VIEW_STATE.READY"
        v-loading="state === VIEW_STATE.LOADING"
        :data="items"
        row-key="id"
        style="width: 100%"
      >
        <el-table-column label="ID" prop="id" width="70" />
        <el-table-column label="名称" prop="name" min-width="140" show-overflow-tooltip />
        <el-table-column label="App Key" prop="app_key" min-width="200" show-overflow-tooltip />
        <el-table-column label="App Secret" prop="app_secret" min-width="120" show-overflow-tooltip />
        <el-table-column label="状态" width="88">
          <template #default="scope">
            <el-tag :type="statusTagType(scope.row.status)" disable-transitions>
              {{ statusLabel(scope.row.status) }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column label="权限" min-width="160">
          <template #default="scope">
            <template v-if="scope.row.scope.length">
              <el-tag
                v-for="s in scope.row.scope"
                :key="s"
                size="small"
                disable-transitions
                class="cms-open-apps__scope-tag"
              >
                {{ scopeLabel(s) }}
              </el-tag>
            </template>
            <span v-else>-</span>
          </template>
        </el-table-column>
        <el-table-column label="每日配额" width="100">
          <template #default="scope">
            {{ scope.row.daily_quota <= 0 ? '不限' : scope.row.daily_quota }}
          </template>
        </el-table-column>
        <el-table-column label="备注" prop="remark" min-width="140" show-overflow-tooltip />
        <el-table-column label="最后调用" width="160">
          <template #default="scope">
            {{ scope.row.last_called_at ?? '从未调用' }}
          </template>
        </el-table-column>
        <el-table-column label="创建时间" prop="created_at" width="160" />
        <el-table-column label="更新时间" prop="updated_at" width="160" />
      </el-table>

      <!-- 空态：成功但无数据 -->
      <el-empty v-else-if="state === VIEW_STATE.EMPTY" description="暂无开放应用数据" />

      <!-- 无权限：401 / 403（open_app.read 缺失） -->
      <el-result
        v-else-if="state === VIEW_STATE.PERMISSION"
        icon="warning"
        title="无访问权限"
        :sub-title="`当前账号无权查看开放应用（${errorCode || 'forbidden'}）`"
      />

      <!-- 出错：网络 / 服务端错误，可重试 -->
      <el-result v-else-if="state === VIEW_STATE.ERROR" icon="error" title="加载失败" :sub-title="errorMessage">
        <template #extra>
          <el-button type="primary" @click="load">重试</el-button>
        </template>
      </el-result>

      <!-- 就绪时分页（按 v11 契约 page/per_page） -->
      <div v-if="state === VIEW_STATE.READY" class="gva-pagination">
        <el-pagination
          layout="total, sizes, prev, pager, next, jumper"
          :current-page="page"
          :page-size="perPage"
          :page-sizes="[10, 20, 50, 100]"
          :total="total"
          @current-change="handleCurrentChange"
          @size-change="handleSizeChange"
        />
      </div>
    </div>
  </div>
</template>

<script setup>
  import { ref, reactive, computed } from 'vue'
  import { listOpenApps } from './openAppApi.js'
  import {
    deriveViewState,
    VIEW_STATE,
    PAGE_DEFAULT,
    PER_PAGE_DEFAULT,
    STATUS_ENABLED,
    STATUS_DISABLED,
    statusLabel,
    statusTagType,
    scopeLabel
  } from './openAppsLogic.js'

  defineOptions({
    name: 'CmsOpenAppsList'
  })

  // 分页与结果
  const page = ref(PAGE_DEFAULT)
  const perPage = ref(PER_PAGE_DEFAULT)
  const total = ref(0)
  const items = ref([])

  // 状态：loading / permission / error / empty / ready
  const loading = ref(true)
  const failed = ref(false)
  const errorKind = ref('')
  const errorMessage = ref('')
  const errorCode = ref('')

  const searchInfo = reactive({
    status: null
  })

  const state = computed(() =>
    deriveViewState({
      loading: loading.value,
      ok: !failed.value,
      kind: errorKind.value,
      items: items.value
    })
  )

  const load = async () => {
    loading.value = true
    failed.value = false
    errorKind.value = ''
    errorMessage.value = ''
    errorCode.value = ''
    const res = await listOpenApps({
      page: page.value,
      perPage: perPage.value,
      status: searchInfo.status
    })
    loading.value = false

    if (res.ok) {
      items.value = res.items
      total.value = res.total
      page.value = res.page
      perPage.value = res.perPage
      return
    }

    failed.value = true
    errorKind.value = res.kind
    errorMessage.value = res.message || '加载失败'
    errorCode.value = res.code || ''
  }

  const onSearch = () => {
    page.value = PAGE_DEFAULT
    load()
  }

  const onReset = () => {
    searchInfo.status = null
    page.value = PAGE_DEFAULT
    perPage.value = PER_PAGE_DEFAULT
    load()
  }

  const handleCurrentChange = (val) => {
    page.value = val
    load()
  }

  const handleSizeChange = (val) => {
    perPage.value = val
    page.value = 1
    load()
  }

  load()
</script>

<style scoped>
  .cms-open-apps {
    padding: 8px;
  }

  .cms-open-apps__scope-tag {
    margin-right: 4px;
  }
</style>
