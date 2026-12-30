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
      <div class="mb-3">
        <el-button type="primary" icon="plus" @click="openCreate">新建网址</el-button>
        <ContentBatch resource="websites" :selection="selection" @saved="load" />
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
        <el-table-column align="left" label="操作" width="180" fixed="right">
          <template #default="scope">
            <el-button link type="primary" icon="edit" @click="openEdit(scope.row)">编辑</el-button>
            <el-button v-if="!scope.row.recycled_at" link type="warning" icon="delete" @click="onRecycle([scope.row.id])">回收</el-button>
            <el-button v-else link type="success" icon="refresh-left" @click="onRestore([scope.row.id])">恢复</el-button>
            <el-button v-if="scope.row.recycled_at" link type="danger" icon="delete" @click="onDelete([scope.row.id])">删除</el-button>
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

    <el-dialog v-model="dialogVisible" :title="editingId ? '编辑网址' : '新建网址'" width="680px" destroy-on-close @closed="onDialogClosed">
      <el-form ref="formRef" :model="form" :rules="formRules" label-width="90px">
        <el-row :gutter="12">
          <el-col :span="12">
            <el-form-item label="分类 ID" prop="type_id">
              <el-input v-model="form.type_id" placeholder="必填" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="站点名" prop="name">
              <el-input v-model="form.name" placeholder="必填（≤60 字）" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="副标题">
              <el-input v-model="form.sub" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="英文标识">
              <el-input v-model="form.en" placeholder="留空自动转写" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="跳转地址">
              <el-input v-model="form.jump_url" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="封面图">
              <el-input v-model="form.pic" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="LOGO">
              <el-input v-model="form.logo" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="地区">
              <el-input v-model="form.area" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="站点语言">
              <el-input v-model="form.lang" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="排序">
              <el-input-number v-model="form.sort" :min="0" :max="2147483647" />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="级别">
              <el-input-number v-model="form.level" :min="0" :max="9" />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="审核">
              <el-select v-model="form.status">
                <el-option label="已审" :value="1" />
                <el-option label="待审" :value="0" />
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
        <el-form-item label="多语言">
          <ContentI18nPane v-model="translations" type="website" :original="original" />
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
  import ContentI18nPane from '@/components/cmsadmin/ContentI18nPane.vue'
  import { useContentTranslations } from '@/components/cmsadmin/useContentTranslations.js'
  import { ElMessage, ElMessageBox } from 'element-plus'
  import { fetchWebsiteList, fetchWebsiteDetail, saveWebsite, recycleWebsites, restoreWebsites, deleteWebsites, classifyCrudError } from './api.js'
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
  import { emptyForm, fromDetail, validateForm, buildPayload } from './formLogic.js'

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

  const selection = ref([])
  const onSelectionChange = (rows) => {
    selection.value = rows
  }

  // ——— 新建 / 编辑表单 ———
  const dialogVisible = ref(false)
  const saving = ref(false)
  const editingId = ref(null)
  const { original, translations, resetTranslations, withTranslations } = useContentTranslations('website')
  const form = reactive(emptyForm())
  const formRef = ref(null)

  const formRules = {
    name: [{ required: true, message: '站点名不能为空', trigger: 'blur' }],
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
      const detail = await fetchWebsiteDetail(row.id)
      resetTranslations(detail.i18n)
      Object.assign(form, fromDetail(detail))
      dialogVisible.value = true
    } catch (e) {
      ElMessage.error(classifyCrudError(e).message || '加载网址详情失败')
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
      await saveWebsite(editingId.value, withTranslations(buildPayload(form)))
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
    ElMessageBox.confirm(`确定将 ${target.length} 个网址放入回收站？`, '回收确认', { type: 'warning', confirmButtonText: '放入回收站', cancelButtonText: '取消' })
      .then(async () => {
        try {
          await recycleWebsites(target)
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
    ElMessageBox.confirm(`确定恢复 ${target.length} 个网址？`, '恢复确认', { type: 'info', confirmButtonText: '恢复', cancelButtonText: '取消' })
      .then(async () => {
        try {
          await restoreWebsites(target)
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
    ElMessageBox.confirm(`确定永久删除 ${target.length} 个网址？仅回收站内的网址可删除。`, '永久删除确认', { type: 'error', confirmButtonText: '永久删除', cancelButtonText: '取消' })
      .then(async () => {
        try {
          await deleteWebsites(target)
          ElMessage.success('已删除')
          load()
        } catch (e) {
          const c = classifyCrudError(e)
          ElMessage.error(c.code === 'website_not_in_recycle' ? '仅回收站内的网址可删除' : c.message || '删除失败')
        }
      })
      .catch(() => {})
  }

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
