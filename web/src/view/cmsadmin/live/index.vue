<template>
  <div class="cms-live-list">
    <div class="gva-search-box">
      <el-form :inline="true" :model="filters" @submit.prevent>
        <el-form-item label="关键词">
          <el-input
            v-model="filters.wd"
            placeholder="频道名"
            clearable
            style="width: 200px"
            @keyup.enter="onSearch"
          />
        </el-form-item>
        <el-form-item label="分类ID">
          <el-input
            v-model="filters.cate_id"
            placeholder="cate_id（0=无分类）"
            clearable
            style="width: 180px"
            @keyup.enter="onSearch"
          />
        </el-form-item>
        <el-form-item label="状态">
          <el-select v-model="filters.status" placeholder="全部" clearable style="width: 120px">
            <el-option
              v-for="s in STATUS_OPTIONS"
              :key="s.value"
              :label="s.label"
              :value="s.value"
            />
          </el-select>
        </el-form-item>
        <el-form-item>
          <el-button type="primary" icon="search" @click="onSearch">查询</el-button>
          <el-button icon="refresh" @click="onReset">重置</el-button>
        </el-form-item>
      </el-form>
    </div>

    <el-alert
      v-if="state.phase === 'forbidden'"
      title="无权限：缺少 live.read 权限，无法查看直播频道列表"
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
      <div class="mb-2 flex items-center gap-2">
        <el-button type="primary" icon="plus" @click="openCreate">新建</el-button>
        <el-button
          type="warning"
          icon="edit"
          :disabled="selection.length === 0"
          @click="openBatchDialog"
        >
          批量修改
        </el-button>
        <el-button
          type="danger"
          icon="delete"
          :disabled="selection.length === 0"
          @click="onBatchDelete"
        >
          批量删除
        </el-button>
      </div>

      <el-table
        v-loading="state.phase === 'loading'"
        :data="state.items"
        row-key="id"
        element-loading-text="加载中..."
        @selection-change="handleSelectionChange"
      >
        <el-table-column type="selection" width="50" />
        <el-table-column align="left" label="ID" prop="id" width="70" />
        <el-table-column align="left" label="封面" width="90">
          <template #default="scope">
            <el-image
              v-if="scope.row.pic"
              :src="scope.row.pic"
              fit="cover"
              style="width: 56px; height: 40px"
              :preview-src-list="[scope.row.pic]"
              :preview-teleported="true"
            />
            <span v-else class="text-gray-400">—</span>
          </template>
        </el-table-column>
        <el-table-column align="left" label="名称" prop="name" min-width="160" show-overflow-tooltip />
        <el-table-column align="left" label="拼音/英文" prop="en" min-width="120" show-overflow-tooltip />
        <el-table-column align="left" label="分类" prop="cate_id" width="70" />
        <el-table-column align="left" label="状态" width="80">
          <template #default="scope">
            <el-tag :type="statusTagType(scope.row.status)" disable-transitions>
              {{ statusLabel(scope.row.status) }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column align="left" label="排序" prop="sort" width="70" />
        <el-table-column align="left" label="推荐位" prop="level" width="70" />
        <el-table-column align="left" label="锁定" width="70">
          <template #default="scope">
            <el-tag v-if="Number(scope.row.is_locked) === 1" type="danger" disable-transitions>锁</el-tag>
            <span v-else>—</span>
          </template>
        </el-table-column>
        <el-table-column align="left" label="点击数" prop="hits" width="90" />
        <el-table-column align="left" label="更新时间" prop="updated_at" min-width="160" />
        <el-table-column align="left" label="操作" width="140" fixed="right">
          <template #default="scope">
            <el-button size="small" type="primary" link @click="openEdit(scope.row)">编辑</el-button>
            <el-button size="small" type="danger" link @click="onDelete(scope.row)">删除</el-button>
          </template>
        </el-table-column>

        <template #empty>
          <el-empty v-if="state.phase === 'empty'" description="暂无数据" />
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

    <!-- 新建/编辑表单 -->
    <el-dialog
      v-model="formVisible"
      :title="formMode === 'create' ? '新建直播频道' : '编辑直播频道'"
      width="820px"
      destroy-on-close
    >
      <el-form :model="form" label-width="90px">
        <el-row :gutter="12">
          <el-col :span="12">
            <el-form-item label="分类ID" required>
              <el-input-number v-model="form.cate_id" :min="0" :max="4294967295" controls-position="right" style="width: 100%" />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="名称" required>
              <el-input v-model="form.name" maxlength="255" />
            </el-form-item>
          </el-col>
        </el-row>
        <el-row :gutter="12">
          <el-col :span="12">
            <el-form-item label="拼音/英文">
              <el-input v-model="form.en" maxlength="255" placeholder="留空自动生成" />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="副标题">
              <el-input v-model="form.sub" maxlength="255" />
            </el-form-item>
          </el-col>
        </el-row>
        <el-row :gutter="12">
          <el-col :span="12">
            <el-form-item label="封面">
              <el-input v-model="form.pic" maxlength="1024" placeholder="http(s) 图片地址" />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="简介">
              <el-input v-model="form.blurb" maxlength="255" />
            </el-form-item>
          </el-col>
        </el-row>
        <el-row :gutter="12">
          <el-col :span="8">
            <el-form-item label="状态">
              <el-select v-model="form.status" style="width: 100%">
                <el-option
                  v-for="s in STATUS_OPTIONS"
                  :key="s.value"
                  :label="s.label"
                  :value="s.value"
                />
              </el-select>
            </el-form-item>
          </el-col>
          <el-col :span="8">
            <el-form-item label="锁定">
              <el-select v-model="form.is_locked" style="width: 100%">
                <el-option
                  v-for="l in IS_LOCKED_OPTIONS"
                  :key="l.value"
                  :label="l.label"
                  :value="l.value"
                />
              </el-select>
            </el-form-item>
          </el-col>
          <el-col :span="8">
            <el-form-item label="推荐位">
              <el-select v-model="form.level" style="width: 100%">
                <el-option
                  v-for="l in LEVEL_OPTIONS"
                  :key="l.value"
                  :label="l.label"
                  :value="l.value"
                />
              </el-select>
            </el-form-item>
          </el-col>
        </el-row>
        <el-row :gutter="12">
          <el-col :span="12">
            <el-form-item label="排序">
              <el-input-number v-model="form.sort" :min="0" :max="65535" controls-position="right" style="width: 100%" />
            </el-form-item>
          </el-col>
        </el-row>
        <el-form-item label="正文">
          <el-input v-model="form.content" type="textarea" :rows="3" maxlength="65535" />
        </el-form-item>

        <el-form-item label="线路(urls)">
          <div class="w-full">
            <el-button size="small" type="primary" plain icon="plus" @click="addUrl">添加线路</el-button>
            <el-table :data="form.urls" size="small" class="mt-2" border>
              <el-table-column label="线路号(sort)" width="130">
                <template #default="scope">
                  <el-input-number
                    v-model="scope.row.sort"
                    :min="1"
                    :max="255"
                    controls-position="right"
                    style="width: 100%"
                    placeholder="留空自动"
                  />
                </template>
              </el-table-column>
              <el-table-column label="清晰度" min-width="120">
                <template #default="scope">
                  <el-input v-model="scope.row.quality" maxlength="30" placeholder="标清/高清" />
                </template>
              </el-table-column>
              <el-table-column label="协议" width="110">
                <template #default="scope">
                  <el-select v-model="scope.row.protocol" style="width: 100%">
                    <el-option v-for="p in PROTOCOLS" :key="p" :label="p" :value="p" />
                  </el-select>
                </template>
              </el-table-column>
              <el-table-column label="地址" min-width="240">
                <template #default="scope">
                  <el-input v-model="scope.row.url" maxlength="1024" placeholder="http(s)/rtmp" />
                </template>
              </el-table-column>
              <el-table-column label="" width="60">
                <template #default="scope">
                  <el-button size="small" type="danger" link @click="removeUrl(scope.$index)">删除</el-button>
                </template>
              </el-table-column>
            </el-table>
          </div>
        </el-form-item>

        <el-form-item label="译文(i18n)">
          <div class="w-full">
            <el-button size="small" type="primary" plain icon="plus" @click="addI18n">添加语言</el-button>
            <div
              v-for="(row, idx) in form.i18n"
              :key="idx"
              class="mt-2 rounded border border-gray-200 p-2"
            >
              <div class="flex items-center gap-2">
                <el-input v-model="row.lang" maxlength="20" placeholder="语言代码" style="width: 120px" />
                <el-input v-model="row.name" maxlength="255" placeholder="名称" />
                <el-input v-model="row.sub" maxlength="255" placeholder="副标题" />
                <el-input v-model="row.blurb" maxlength="255" placeholder="简介" />
                <el-button size="small" type="danger" link @click="removeI18n(idx)">删除</el-button>
              </div>
              <el-input
                v-model="row.content"
                type="textarea"
                :rows="2"
                maxlength="65535"
                placeholder="正文"
                class="mt-2"
              />
            </div>
          </div>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="formVisible = false">取消</el-button>
        <el-button type="primary" :loading="submitting" @click="submitForm">保存</el-button>
      </template>
    </el-dialog>

    <!-- 批量修改 -->
    <el-dialog v-model="batchVisible" title="批量修改" width="420px" destroy-on-close>
      <el-form :model="batchSet" label-width="90px">
        <el-form-item label="状态">
          <el-select v-model="batchSet.status" placeholder="不修改" clearable style="width: 100%">
            <el-option
              v-for="s in STATUS_OPTIONS"
              :key="s.value"
              :label="s.label"
              :value="s.value"
            />
          </el-select>
        </el-form-item>
        <el-form-item label="锁定">
          <el-select v-model="batchSet.is_locked" placeholder="不修改" clearable style="width: 100%">
            <el-option
              v-for="l in IS_LOCKED_OPTIONS"
              :key="l.value"
              :label="l.label"
              :value="l.value"
            />
          </el-select>
        </el-form-item>
        <el-form-item label="排序">
          <el-input-number v-model="batchSet.sort" :min="0" :max="65535" controls-position="right" style="width: 100%" />
        </el-form-item>
        <el-form-item label="分类ID">
          <el-input-number v-model="batchSet.cate_id" :min="1" :max="4294967295" controls-position="right" style="width: 100%" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="batchVisible = false">取消</el-button>
        <el-button type="primary" :loading="submitting" @click="submitBatch">确定</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup>
  import { computed, onMounted, reactive, ref } from 'vue'
  import { ElMessage, ElMessageBox } from 'element-plus'
  import {
    fetchLiveList,
    fetchLiveDetail,
    createLive,
    updateLive,
    deleteLives,
    batchLives
  } from './api.js'
  import {
    STATUS_OPTIONS,
    IS_LOCKED_OPTIONS,
    LEVEL_OPTIONS,
    PROTOCOLS,
    createListModel,
    buildChannelPayload,
    buildDeletePayload,
    buildBatchPayload,
    parseDeletedCount,
    parseBatchResult,
    statusLabel,
    statusTagType,
    formatErrorTitle
  } from './listLogic.js'

  defineOptions({
    name: 'CmsLiveList'
  })

  const filters = reactive({
    wd: '',
    cate_id: '',
    status: ''
  })

  const state = reactive({
    phase: 'idle',
    items: [],
    pagination: { page: 1, per_page: 20, total: 0, total_pages: 0 },
    error: null,
    query: { page: 1, perPage: 20, filters: {} }
  })

  const model = createListModel({ fetchPage: fetchLiveList, state })
  const selection = ref([])

  const emptyUrl = () => ({ sort: null, quality: '', protocol: 'hls', url: '' })
  const emptyI18n = () => ({ lang: '', name: '', sub: '', blurb: '', content: '' })

  const form = reactive({
    cate_id: 0,
    name: '',
    sub: '',
    en: '',
    pic: '',
    status: 1,
    is_locked: 0,
    sort: 0,
    level: 0,
    blurb: '',
    content: '',
    urls: [],
    i18n: []
  })

  const batchSet = reactive({
    status: null,
    is_locked: null,
    sort: null,
    cate_id: null
  })

  const formVisible = ref(false)
  const batchVisible = ref(false)
  const formMode = ref('create')
  const editingId = ref(null)
  const originalI18nLangs = ref([])
  const submitting = ref(false)

  const currentFilters = () => ({ ...filters })

  const load = () => model.load()

  const onSearch = () => {
    model.setQuery({ page: 1, filters: currentFilters() })
    load()
  }

  const onReset = () => {
    filters.wd = ''
    filters.cate_id = ''
    filters.status = ''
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

  const handleSelectionChange = (rows) => {
    selection.value = rows
  }

  const fillForm = (detail) => {
    form.cate_id = Number(detail.cate_id ?? 0)
    form.name = detail.name ?? ''
    form.sub = detail.sub ?? ''
    form.en = detail.en ?? ''
    form.pic = detail.pic ?? ''
    form.status = Number(detail.status ?? 1)
    form.is_locked = Number(detail.is_locked ?? 0)
    form.sort = Number(detail.sort ?? 0)
    form.level = Number(detail.level ?? 0)
    form.blurb = detail.blurb ?? ''
    form.content = detail.content ?? ''
    form.urls = Array.isArray(detail.urls)
      ? detail.urls.map((u) => ({ sort: u.sort ?? null, quality: u.quality ?? '', protocol: u.protocol ?? 'hls', url: u.url ?? '' }))
      : []
    form.i18n = Object.entries(detail.i18n || {}).map(([lang, v]) => ({
      lang,
      name: v.name ?? '',
      sub: v.sub ?? '',
      blurb: v.blurb ?? '',
      content: v.content ?? ''
    }))
    originalI18nLangs.value = Object.keys(detail.i18n || {})
  }

  const resetForm = () => {
    form.cate_id = 0
    form.name = ''
    form.sub = ''
    form.en = ''
    form.pic = ''
    form.status = 1
    form.is_locked = 0
    form.sort = 0
    form.level = 0
    form.blurb = ''
    form.content = ''
    form.urls = []
    form.i18n = []
    originalI18nLangs.value = []
  }

  const openCreate = () => {
    formMode.value = 'create'
    editingId.value = null
    resetForm()
    formVisible.value = true
  }

  const openEdit = async (row) => {
    formMode.value = 'edit'
    editingId.value = row.id
    resetForm()
    formVisible.value = true
    const result = await fetchLiveDetail(row.id)
    if (!result.ok) {
      ElMessage.error(result.message || '加载详情失败')
      formVisible.value = false
      return
    }
    fillForm(result.data)
  }

  const submitForm = async () => {
    const built = buildChannelPayload(form, originalI18nLangs.value)
    if (!built.ok) {
      ElMessage.error(built.errors[0].message)
      return
    }
    submitting.value = true
    try {
      const result =
        formMode.value === 'create'
          ? await createLive(built.payload)
          : await updateLive(editingId.value, built.payload)
      if (!result.ok) {
        ElMessage.error(result.message)
        return
      }
      ElMessage.success(formMode.value === 'create' ? '创建成功' : '保存成功')
      formVisible.value = false
      load()
    } finally {
      submitting.value = false
    }
  }

  const addUrl = () => form.urls.push(emptyUrl())
  const removeUrl = (idx) => form.urls.splice(idx, 1)
  const addI18n = () => form.i18n.push(emptyI18n())
  const removeI18n = (idx) => form.i18n.splice(idx, 1)

  const onDelete = async (row) => {
    try {
      await ElMessageBox.confirm(`确定删除频道「${row.name}」吗？`, '提示', {
        type: 'warning',
        confirmButtonText: '删除',
        cancelButtonText: '取消'
      })
    } catch {
      return
    }
    const result = await deleteLives([row.id])
    if (!result.ok) {
      ElMessage.error(result.message)
      return
    }
    const deleted = parseDeletedCount(result.data)
    ElMessage.success(`已删除 ${deleted ?? 0} 个频道`)
    load()
  }

  const onBatchDelete = async () => {
    const ids = selection.value.map((r) => r.id)
    try {
      await ElMessageBox.confirm(`确定删除选中的 ${ids.length} 个频道吗？`, '提示', {
        type: 'warning',
        confirmButtonText: '删除',
        cancelButtonText: '取消'
      })
    } catch {
      return
    }
    const built = buildDeletePayload(ids)
    if (!built.ok) {
      ElMessage.error(built.errors[0].message)
      return
    }
    const result = await deleteLives(built.payload.ids)
    if (!result.ok) {
      ElMessage.error(result.message)
      return
    }
    const deleted = parseDeletedCount(result.data)
    ElMessage.success(`已删除 ${deleted ?? 0} 个频道`)
    load()
  }

  const openBatchDialog = () => {
    batchSet.status = null
    batchSet.is_locked = null
    batchSet.sort = null
    batchSet.cate_id = null
    batchVisible.value = true
  }

  const submitBatch = async () => {
    const ids = selection.value.map((r) => r.id)
    const built = buildBatchPayload(ids, batchSet)
    if (!built.ok) {
      ElMessage.error(built.errors[0].message)
      return
    }
    submitting.value = true
    try {
      const result = await batchLives(built.payload.ids, built.payload.set)
      if (!result.ok) {
        ElMessage.error(result.message)
        return
      }
      const parsed = parseBatchResult(result.data)
      ElMessage.success(`已更新 ${parsed ? parsed.updated : 0} 个频道`)
      batchVisible.value = false
      load()
    } finally {
      submitting.value = false
    }
  }

  const errorTitle = computed(() => formatErrorTitle(state.error))

  onMounted(() => {
    model.setQuery({ filters: currentFilters() })
    load()
  })
</script>

<style scoped>
  .cms-live-list .gva-pagination {
    margin-top: 16px;
    display: flex;
    justify-content: flex-end;
  }
</style>
