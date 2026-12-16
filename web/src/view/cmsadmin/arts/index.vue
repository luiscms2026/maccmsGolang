<template>
  <div>
    <div class="gva-search-box">
      <el-form :inline="true" :model="searchInfo" label-width="auto">
        <el-form-item label="关键词">
          <el-input
            v-model="searchInfo.wd"
            clearable
            placeholder="标题/副标题/作者"
            @keyup.enter="onSubmit"
          />
        </el-form-item>
        <el-form-item label="分类ID">
          <el-input-number
            v-model="searchInfo.typeId"
            :min="1"
            :controls="false"
            placeholder="分类ID"
          />
        </el-form-item>
        <el-form-item label="等级">
          <el-select v-model="searchInfo.level" clearable placeholder="全部">
            <el-option v-for="n in 10" :key="n - 1" :label="String(n - 1)" :value="n - 1" />
          </el-select>
        </el-form-item>
        <el-form-item label="状态">
          <el-select v-model="searchInfo.status" clearable placeholder="全部">
            <el-option label="启用" :value="1" />
            <el-option label="禁用" :value="0" />
          </el-select>
        </el-form-item>
        <el-form-item label="锁定">
          <el-select v-model="searchInfo.isLocked" clearable placeholder="全部">
            <el-option label="已锁定" :value="1" />
            <el-option label="未锁定" :value="0" />
          </el-select>
        </el-form-item>
        <el-form-item label="需积分">
          <el-select v-model="searchInfo.hasPoints" clearable placeholder="全部">
            <el-option label="是" :value="1" />
            <el-option label="否" :value="0" />
          </el-select>
        </el-form-item>
        <el-form-item label="审核">
          <el-select v-model="searchInfo.check" clearable placeholder="全部">
            <el-option v-for="(label, val) in CHECK_STATE_LABEL" :key="val" :label="label" :value="Number(val)" />
          </el-select>
        </el-form-item>
        <el-form-item label="图片">
          <el-select v-model="searchInfo.pic" clearable placeholder="全部">
            <el-option label="无图片" value="empty" />
            <el-option label="外链图片" value="external" />
            <el-option label="同步失败" value="sync_failed" />
          </el-select>
        </el-form-item>
        <el-form-item label="排序">
          <el-select v-model="searchInfo.order" placeholder="排序">
            <el-option v-for="o in ORDER_VALUES" :key="o" :label="orderLabel(o)" :value="o" />
          </el-select>
        </el-form-item>
        <el-form-item label="重复">
          <el-checkbox v-model="searchInfo.repeat">只看重名</el-checkbox>
        </el-form-item>
        <el-form-item label="回收站">
          <el-checkbox v-model="searchInfo.recycle">已回收</el-checkbox>
        </el-form-item>
        <el-form-item>
          <el-button type="primary" icon="search" @click="onSubmit">查询</el-button>
          <el-button icon="refresh" @click="onReset">重置</el-button>
        </el-form-item>
      </el-form>
    </div>

    <div class="gva-table-box" v-loading="loading">
      <!-- 权限 / 登录 / 加载失败状态 -->
      <el-alert
        v-if="viewState === 'permission'"
        title="没有文章列表的访问权限（art.read）"
        type="warning"
        :closable="false"
        show-icon
      />
      <el-alert
        v-else-if="viewState === 'auth'"
        title="未登录或登录已失效"
        type="warning"
        :closable="false"
        show-icon
      />
      <el-alert
        v-else-if="viewState === 'error'"
        :title="errorMessage || '文章列表加载失败'"
        type="error"
        :closable="false"
        show-icon
      >
        <template #default>
          <el-button link type="primary" @click="fetchList">重试</el-button>
        </template>
      </el-alert>

      <!-- 空状态 -->
      <el-empty v-else-if="viewState === 'empty'" description="暂无文章数据" />

      <!-- 列表 + 分页 -->
      <template v-else>
        <el-table :data="items" style="width: 100%" tooltip-effect="dark" row-key="id">
          <el-table-column align="left" label="ID" prop="id" width="70" />
          <el-table-column align="left" label="标题" min-width="220" show-overflow-tooltip>
            <template #default="scope">
              <div>{{ scope.row.name }}</div>
              <div v-if="scope.row.sub" class="art-sub">{{ scope.row.sub }}</div>
            </template>
          </el-table-column>
          <el-table-column align="left" label="分类" prop="type_id" width="70" />
          <el-table-column align="left" label="作者" prop="author" min-width="110" show-overflow-tooltip />
          <el-table-column align="left" label="状态" width="80">
            <template #default="scope">
              <el-tag :type="scope.row.status ? 'success' : 'danger'">
                {{ scope.row.status ? '启用' : '禁用' }}
              </el-tag>
            </template>
          </el-table-column>
          <el-table-column align="left" label="锁定" width="80">
            <template #default="scope">
              <el-tag v-if="scope.row.is_locked" type="warning">已锁定</el-tag>
              <span v-else>-</span>
            </template>
          </el-table-column>
          <el-table-column align="left" label="等级" prop="level" width="70" />
          <el-table-column align="left" label="页数" prop="page_count" width="70" />
          <el-table-column align="left" label="点击" prop="hits" width="90" />
          <el-table-column align="left" label="评分" prop="score" width="80" />
          <el-table-column align="left" label="审核" width="90">
            <template #default="scope">
              <el-tag :type="checkStateTag(scope.row.check_state)">
                {{ CHECK_STATE_LABEL[scope.row.check_state] ?? scope.row.check_state }}
              </el-tag>
            </template>
          </el-table-column>
          <el-table-column align="left" label="AI SEO" width="90">
            <template #default="scope">
              {{ SEO_AI_LABEL[scope.row.seo_ai_status] ?? scope.row.seo_ai_status }}
            </template>
          </el-table-column>
          <el-table-column align="left" label="更新时间" width="170">
            <template #default="scope">{{ formatDate(scope.row.updated_at) }}</template>
          </el-table-column>
          <el-table-column v-if="searchInfo.recycle" align="left" label="回收时间" width="170">
            <template #default="scope">{{ formatDate(scope.row.recycled_at) }}</template>
          </el-table-column>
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
  import { computed, reactive, ref, onMounted } from 'vue'
  import { ElMessage } from 'element-plus'
  import { formatDate } from '@/utils/format'
  import {
    ORDER_VALUES,
    DEFAULT_ORDER,
    DEFAULT_PER_PAGE,
    CHECK_STATE,
    SEO_AI_STATUS,
    buildQuery,
    normalizePage,
    classifyError,
    classifyState
  } from './listLogic.js'
  import { getArtList } from './request.js'

  defineOptions({
    name: 'CmsAdminArtsList'
  })

  // check_state / seo_ai_status 标签（契约机器码 → 展示文案/颜色）。
  const CHECK_STATE_LABEL = {
    [CHECK_STATE.UNCHECKED]: '未审核',
    [CHECK_STATE.OK]: '通过',
    [CHECK_STATE.FAILING]: '失败中',
    [CHECK_STATE.DISABLED]: '已停用',
    [CHECK_STATE.ADMIN_DISABLED]: '管理员停用'
  }
  const CHECK_STATE_TAG = {
    [CHECK_STATE.UNCHECKED]: 'info',
    [CHECK_STATE.OK]: 'success',
    [CHECK_STATE.FAILING]: 'warning',
    [CHECK_STATE.DISABLED]: 'danger',
    [CHECK_STATE.ADMIN_DISABLED]: 'danger'
  }
  const SEO_AI_LABEL = {
    [SEO_AI_STATUS.NONE]: '无',
    [SEO_AI_STATUS.OPTIMIZED]: '已优化',
    [SEO_AI_STATUS.FALLBACK]: '降级'
  }
  const ORDER_LABEL = {
    updated_at: '更新时间',
    id: 'ID',
    hits: '总点击',
    hits_day: '今日点击',
    hits_week: '本周点击',
    hits_month: '本月点击'
  }

  const searchInfo = reactive({
    wd: '',
    typeId: null,
    level: null,
    status: '',
    isLocked: '',
    hasPoints: '',
    check: null,
    pic: '',
    order: DEFAULT_ORDER,
    repeat: false,
    recycle: false
  })

  const page = ref(1)
  const pageSize = ref(DEFAULT_PER_PAGE)
  const total = ref(0)
  const items = ref(null) // null = 尚未成功加载
  const loading = ref(false)
  const errorKind = ref(null) // null | 'permission' | 'auth' | 'error'
  const errorMessage = ref('')

  const viewState = computed(() =>
    classifyState({
      loading: loading.value,
      errorKind: errorKind.value,
      items: items.value
    })
  )

  const orderLabel = (o) => ORDER_LABEL[o] || o
  const checkStateTag = (v) => CHECK_STATE_TAG[v] ?? 'info'

  const fetchList = async () => {
    const { params, errors } = buildQuery({
      page: page.value,
      perPage: pageSize.value,
      order: searchInfo.order,
      repeat: searchInfo.repeat,
      recycle: searchInfo.recycle,
      typeId: searchInfo.typeId,
      level: searchInfo.level,
      status: searchInfo.status,
      isLocked: searchInfo.isLocked,
      hasPoints: searchInfo.hasPoints,
      check: searchInfo.check,
      pic: searchInfo.pic,
      wd: searchInfo.wd
    })
    if (errors.length) {
      ElMessage.error(errors[0].message)
      return
    }
    loading.value = true
    errorKind.value = null
    errorMessage.value = ''
    try {
      const res = await getArtList(params)
      if (res && res.code === 0) {
        const p = normalizePage(res.data)
        items.value = p.items
        total.value = p.total
        page.value = p.page
        pageSize.value = p.perPage
      } else {
        errorKind.value = 'error'
        errorMessage.value = res?.msg || '文章列表加载失败'
      }
    } catch (e) {
      const c = classifyError(e)
      errorKind.value =
        c.kind === 'permission' ? 'permission' : c.kind === 'auth' ? 'auth' : 'error'
      errorMessage.value = c.message
    } finally {
      loading.value = false
    }
  }

  const onSubmit = () => {
    page.value = 1
    fetchList()
  }

  const onReset = () => {
    Object.assign(searchInfo, {
      wd: '',
      typeId: null,
      level: null,
      status: '',
      isLocked: '',
      hasPoints: '',
      check: null,
      pic: '',
      order: DEFAULT_ORDER,
      repeat: false,
      recycle: false
    })
    page.value = 1
    pageSize.value = DEFAULT_PER_PAGE
    fetchList()
  }

  const handleCurrentChange = (val) => {
    page.value = val
    fetchList()
  }

  const handleSizeChange = (val) => {
    pageSize.value = val
    page.value = 1
    fetchList()
  }

  onMounted(() => {
    fetchList()
  })
</script>

<style scoped>
  .art-sub {
    font-size: 12px;
    color: var(--el-text-color-secondary);
  }
</style>
