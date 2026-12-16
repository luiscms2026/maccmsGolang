<template>
  <div class="cms-manga-list">
    <div class="gva-search-box">
      <el-form :inline="true" :model="filters" @submit.prevent>
        <el-form-item label="关键词">
          <el-input
            v-model="filters.wd"
            placeholder="名称 / 副标题 / 作者"
            clearable
            @keyup.enter="onSearch"
          />
        </el-form-item>
        <el-form-item label="分类ID">
          <el-input
            v-model="filters.type_id"
            placeholder="type_id"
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
        <el-form-item label="锁定">
          <el-select v-model="filters.is_locked" placeholder="全部" clearable>
            <el-option label="已锁定" :value="1" />
            <el-option label="未锁定" :value="0" />
          </el-select>
        </el-form-item>
        <el-form-item label="需积分">
          <el-select v-model="filters.has_points" placeholder="全部" clearable>
            <el-option label="是" :value="1" />
            <el-option label="否" :value="0" />
          </el-select>
        </el-form-item>
        <el-form-item label="有章节">
          <el-select v-model="filters.has_chapters" placeholder="全部" clearable>
            <el-option label="是" :value="1" />
            <el-option label="否" :value="0" />
          </el-select>
        </el-form-item>
        <el-form-item label="审核">
          <el-select v-model="filters.check" placeholder="全部" clearable>
            <el-option
              v-for="(label, val) in CHECK_STATE_LABEL"
              :key="val"
              :label="label"
              :value="Number(val)"
            />
          </el-select>
        </el-form-item>
        <el-form-item label="图片">
          <el-select v-model="filters.pic" placeholder="全部" clearable>
            <el-option
              v-for="p in PIC_OPTIONS"
              :key="p"
              :label="picLabel(p)"
              :value="p"
            />
          </el-select>
        </el-form-item>
        <el-form-item label="回收站">
          <el-switch v-model="filters.recycle" />
        </el-form-item>
        <el-form-item label="排序">
          <el-select v-model="order" style="width: 130px" @change="onSearch">
            <el-option v-for="o in ORDER_OPTIONS" :key="o" :label="o" :value="o" />
          </el-select>
        </el-form-item>
        <el-form-item label="只看重名">
          <el-switch v-model="repeat" @change="onSearch" />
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
      title="无权限：缺少 manga.read 权限，无法查看漫画列表"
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
        <el-table-column align="left" label="封面" width="90">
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
        <el-table-column align="left" label="名称" min-width="180" show-overflow-tooltip>
          <template #default="scope">
            <div>{{ scope.row.name }}</div>
            <div v-if="scope.row.sub" class="manga-sub">{{ scope.row.sub }}</div>
          </template>
        </el-table-column>
        <el-table-column align="left" label="分类" width="90">
          <template #default="scope">
            {{ scope.row.type_id }} / {{ scope.row.type_id_1 }}
          </template>
        </el-table-column>
        <el-table-column align="left" label="作者" prop="author" min-width="110" show-overflow-tooltip />
        <el-table-column align="left" label="连载" prop="serial" min-width="100" show-overflow-tooltip />
        <el-table-column align="left" label="状态" width="80">
          <template #default="scope">
            <el-tag :type="scope.row.status ? 'success' : 'danger'" disable-transitions>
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
        <el-table-column align="left" label="总集数" prop="total" width="80" />
        <el-table-column align="left" label="章节数" prop="chapter_count" width="80" />
        <el-table-column align="left" label="线路数" prop="source_count" width="80" />
        <el-table-column align="left" label="总点击" prop="hits" width="90" />
        <el-table-column align="left" label="评分" prop="score" width="80" />
        <el-table-column align="left" label="审核" width="90">
          <template #default="scope">
            <el-tag :type="checkStateTagType(scope.row.check_state)" disable-transitions>
              {{ checkStateLabel(scope.row.check_state) }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column align="left" label="AI SEO" width="90">
          <template #default="scope">
            {{ seoAiStatusLabel(scope.row.seo_ai_status) }}
          </template>
        </el-table-column>
        <el-table-column align="left" label="更新时间" min-width="160">
          <template #default="scope">{{ formatDate(scope.row.updated_at) }}</template>
        </el-table-column>
        <el-table-column v-if="filters.recycle" align="left" label="回收时间" min-width="160">
          <template #default="scope">{{ formatDate(scope.row.recycled_at) }}</template>
        </el-table-column>

        <template #empty>
          <el-empty
            v-if="state.phase !== 'loading'"
            :description="state.phase === 'empty' ? '暂无漫画数据' : '暂无漫画数据'"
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
  import { fetchMangaList } from './api.js'
  import {
    createListModel,
    ORDER_OPTIONS,
    PIC_OPTIONS,
    DEFAULT_ORDER,
    CHECK_STATE,
    statusLabel,
    picLabel,
    checkStateLabel,
    seoAiStatusLabel,
    formatErrorTitle
  } from './listLogic.js'

  defineOptions({
    name: 'CmsMangaList'
  })

  // check_state 展示文案（机器码 → 文案）。
  const CHECK_STATE_LABEL = {
    [CHECK_STATE.UNCHECKED]: '未审核',
    [CHECK_STATE.OK]: '通过',
    [CHECK_STATE.FAILING]: '检查失败',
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

  // 筛选表单（暴露契约允许的字段子集；完整字段集在 listLogic.js 的
  // mangaFilterFields 中统一校验，保证按契约构建查询、不发非法键）。
  const filters = reactive({
    wd: '',
    type_id: '',
    status: '',
    level: '',
    is_locked: '',
    has_points: '',
    has_chapters: '',
    check: '',
    pic: '',
    recycle: false
  })

  const order = ref(DEFAULT_ORDER)
  const repeat = ref(false)

  const state = reactive({
    phase: 'idle',
    items: [],
    pagination: { page: 1, per_page: 20, total: 0, total_pages: 0 },
    error: null,
    query: {
      page: 1,
      perPage: 20,
      order: DEFAULT_ORDER,
      repeat: false,
      filters: {}
    }
  })

  const model = createListModel({ fetchPage: fetchMangaList, state })

  const currentFilters = () => ({ ...filters })

  const load = () => model.load()

  const onSearch = () => {
    model.setQuery({
      page: 1,
      order: order.value,
      repeat: repeat.value,
      filters: currentFilters()
    })
    load()
  }

  const onReset = () => {
    filters.wd = ''
    filters.type_id = ''
    filters.status = ''
    filters.level = ''
    filters.is_locked = ''
    filters.has_points = ''
    filters.has_chapters = ''
    filters.check = ''
    filters.pic = ''
    filters.recycle = false
    order.value = DEFAULT_ORDER
    repeat.value = false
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

  const checkStateTagType = (state) => CHECK_STATE_TAG[Number(state)] ?? 'info'

  // computed：模板 `:title="errorTitle"` 会自动解包为字符串，而不是把函数
  // 本身传给 el-alert。GVA 信封无 trace_id，仅展示 msg 文本。
  const errorTitle = computed(() => formatErrorTitle(state.error))

  onMounted(() => {
    model.setQuery({ order: order.value, repeat: repeat.value, filters: currentFilters() })
    load()
  })
</script>

<style scoped>
  .manga-sub {
    font-size: 12px;
    color: var(--el-text-color-secondary);
  }
  .cms-manga-list .gva-pagination {
    margin-top: 16px;
    display: flex;
    justify-content: flex-end;
  }
</style>
