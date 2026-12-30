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
      <div class="mb-3">
        <el-button type="primary" icon="plus" @click="openCreate">新建漫画</el-button>
        <ContentBatch resource="mangas" :selection="selection" @saved="load" />
        <ContentSheet resource="mangas" @saved="load" />
        <el-button type="success" icon="refresh-left" :disabled="selection.length === 0" @click="onRestore()">恢复</el-button>
        <el-button type="warning" icon="delete" :disabled="selection.length === 0" @click="onRecycle()">放入回收站</el-button>
        <el-button type="danger" icon="delete" :disabled="selection.length === 0" @click="onDelete()">物理删除</el-button>
      </div>
      <el-table
        v-loading="state.phase === 'loading'"
        :data="state.items"
        row-key="id"
        element-loading-text="加载中..."
        @selection-change="onSelectionChange"
      >
        <el-table-column type="selection" width="46" />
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
        <el-table-column align="left" label="操作" width="180" fixed="right">
          <template #default="scope">
            <el-button link type="primary" icon="edit" @click="openEdit(scope.row)">编辑</el-button>
            <el-button v-if="!scope.row.recycled_at" link type="warning" icon="delete" @click="onRecycle([scope.row.id])">回收</el-button>
            <el-button v-else link type="success" icon="refresh-left" @click="onRestore([scope.row.id])">恢复</el-button>
            <el-button v-if="scope.row.recycled_at" link type="danger" icon="delete" @click="onDelete([scope.row.id])">删除</el-button>
          </template>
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

    <el-dialog v-model="dialogVisible" :title="editingId ? '编辑漫画' : '新建漫画'" width="760px" destroy-on-close @closed="onDialogClosed">
      <el-form ref="formRef" :model="form" :rules="formRules" label-width="90px">
        <el-row :gutter="12">
          <el-col :span="12">
            <el-form-item label="分类 ID" prop="type_id">
              <el-input v-model="form.type_id" placeholder="必填" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="漫画名" prop="name">
              <el-input v-model="form.name" placeholder="必填" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="副标题">
              <el-input v-model="form.sub" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="英文名">
              <el-input v-model="form.en" placeholder="留空自动转写" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="作者">
              <el-input v-model="form.author" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="连载状态">
              <el-input v-model="form.serial" placeholder="如 更新至 12 集" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="封面图">
              <el-input v-model="form.pic" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="级别">
              <el-input-number v-model="form.level" :min="0" :max="9" />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="状态">
              <el-select v-model="form.status">
                <el-option label="启用" :value="1" />
                <el-option label="禁用" :value="0" />
              </el-select>
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="锁定">
              <el-switch v-model="form.is_locked" :active-value="1" :inactive-value="0" />
            </el-form-item>
          </el-col>
          <el-col :span="24">
            <el-form-item label="简介">
              <el-input v-model="form.blurb" type="textarea" :rows="2" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="24">
            <el-form-item label="正文">
              <el-input v-model="form.content" type="textarea" :rows="3" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="24">
            <el-form-item label="标签">
              <el-select v-model="form.tags" multiple filterable allow-create default-first-option placeholder="回车创建标签" style="width: 100%">
                <el-option v-for="t in form.tags" :key="t" :label="t" :value="t" />
              </el-select>
            </el-form-item>
          </el-col>
        </el-row>

        <el-divider content-position="left">章节（线路/话）</el-divider>
        <div v-for="(src, si) in form.chapter_sources" :key="si" class="chapter-src">
          <el-row :gutter="8">
            <el-col :span="6"><el-input v-model="src.sid" placeholder="线路号(留空自动)" /></el-col>
            <el-col :span="12"><el-input v-model="src.name" placeholder="来源名" /></el-col>
            <el-col :span="6"><el-button v-if="form.chapter_sources.length > 1" link type="danger" @click="form.chapter_sources.splice(si, 1)">删除线路</el-button></el-col>
          </el-row>
          <div v-for="(ch, ci) in src.chapters" :key="ci" class="chapter-row">
            <el-row :gutter="8">
              <el-col :span="6"><el-input v-model="ch.nid" placeholder="话号(留空自动)" /></el-col>
              <el-col :span="8"><el-input v-model="ch.name" placeholder="章节名" /></el-col>
              <el-col :span="8"><el-input v-model="ch.url" placeholder="地址" /></el-col>
              <el-col :span="2"><el-button v-if="src.chapters.length > 1" link type="danger" icon="delete" @click="src.chapters.splice(ci, 1)" /></el-col>
            </el-row>
            <el-input v-model="ch.pages" type="textarea" :rows="2" placeholder="图片地址，每行一个" />
          </div>
          <el-button link type="primary" icon="plus" @click="src.chapters.push({ nid: '', name: '', url: '', pages: '' })">添加章节</el-button>
        </div>
        <el-button link type="primary" icon="plus" @click="form.chapter_sources.push({ sid: '', name: '', chapters: [{ nid: '', name: '', url: '', pages: '' }] })">添加线路</el-button>
        <el-form-item label="多语言">
          <ContentI18nPane v-model="translations" type="mangaText" :original="original" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="dialogVisible = false">取消</el-button>
        <el-button type="primary" :loading="saving" @click="onSubmitForm">保存</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup>
  import { computed, onMounted, reactive, ref } from 'vue'
  import ContentBatch from '@/components/cmsadmin/ContentBatch.vue'
  import ContentSheet from '@/components/cmsadmin/ContentSheet.vue'
  import ContentI18nPane from '@/components/cmsadmin/ContentI18nPane.vue'
  import { useContentTranslations } from '@/components/cmsadmin/useContentTranslations.js'
  import { ElMessage, ElMessageBox } from 'element-plus'
  import { formatDate } from '@/utils/format'
  import { fetchMangaList, fetchMangaDetail, saveManga, recycleMangas, restoreMangas, deleteMangas, classifyCrudError } from './api.js'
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
  import { emptyForm, fromDetail, validateForm, buildPayload } from './formLogic.js'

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

  const selection = ref([])
  const onSelectionChange = (rows) => {
    selection.value = rows
  }

  // ——— 新建 / 编辑表单 ———
  const dialogVisible = ref(false)
  const saving = ref(false)
  const editingId = ref(null)
  const { original, translations, resetTranslations, withTranslations } = useContentTranslations('mangaText')
  const form = reactive(emptyForm())
  const formRef = ref(null)

  const formRules = {
    name: [{ required: true, message: '漫画名不能为空', trigger: 'blur' }],
    type_id: [{ required: true, message: '必须选择分类', trigger: 'blur' }]
  }

  const openCreate = () => {
    resetTranslations()
    editingId.value = null
    Object.assign(form, emptyForm())
    dialogVisible.value = true
  }

  const openEdit = async (row) => {
    editingId.value = row.id
    Object.assign(form, emptyForm())
    try {
      const detail = await fetchMangaDetail(row.id)
      resetTranslations(detail.i18n)
      Object.assign(form, fromDetail(detail))
      dialogVisible.value = true
    } catch (e) {
      ElMessage.error(classifyCrudError(e).message || '加载漫画详情失败')
    }
  }

  const onDialogClosed = () => {
    editingId.value = null
    Object.assign(form, emptyForm())
    formRef.value?.clearValidate()
  }

  const onSubmitForm = async () => {
    const check = validateForm(form, { isCreate: !editingId.value })
    if (!check.ok) {
      ElMessage.error(check.errors[0].message)
      return
    }
    saving.value = true
    try {
      await saveManga(editingId.value, withTranslations(buildPayload(form)))
      ElMessage.success('保存成功')
      dialogVisible.value = false
      load()
    } catch (e) {
      ElMessage.error(classifyCrudError(e).message || '保存失败')
    } finally {
      saving.value = false
    }
  }

  // ——— 回收 / 恢复 / 删除 ———
  const collectIds = (idsArg) => {
    if (idsArg && Array.isArray(idsArg)) return idsArg
    return selection.value.map((r) => r.id)
  }

  const onRecycle = (ids) => {
    const target = collectIds(ids)
    if (!target.length) return
    ElMessageBox.confirm(`确定将 ${target.length} 部漫画放入回收站？`, '回收确认', { type: 'warning', confirmButtonText: '放入回收站', cancelButtonText: '取消' })
      .then(async () => {
        try {
          await recycleMangas(target)
          ElMessage.success('已放入回收站')
          load()
        } catch (e) {
          ElMessage.error(classifyCrudError(e).message || '回收失败')
        }
      })
      .catch(() => {})
  }

  const onRestore = (ids) => {
    const target = collectIds(ids)
    if (!target.length) return
    ElMessageBox.confirm(`确定恢复 ${target.length} 部漫画？`, '恢复确认', { type: 'info', confirmButtonText: '恢复', cancelButtonText: '取消' })
      .then(async () => {
        try {
          await restoreMangas(target)
          ElMessage.success('已恢复')
          load()
        } catch (e) {
          ElMessage.error(classifyCrudError(e).message || '恢复失败')
        }
      })
      .catch(() => {})
  }

  const onDelete = (ids) => {
    const target = collectIds(ids)
    if (!target.length) return
    ElMessageBox.confirm(`确定永久删除 ${target.length} 部漫画？仅回收站内的漫画可删除。`, '永久删除确认', { type: 'error', confirmButtonText: '永久删除', cancelButtonText: '取消' })
      .then(async () => {
        try {
          await deleteMangas(target)
          ElMessage.success('已删除')
          load()
        } catch (e) {
          const c = classifyCrudError(e)
          ElMessage.error(c.code === 'manga_not_in_recycle' ? '仅回收站内的漫画可删除' : c.message || '删除失败')
        }
      })
      .catch(() => {})
  }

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
  .chapter-src {
    margin-bottom: 12px;
    padding: 8px;
    border: 1px solid var(--el-border-color);
    border-radius: 4px;
  }
  .chapter-row {
    margin: 6px 0;
  }
</style>
