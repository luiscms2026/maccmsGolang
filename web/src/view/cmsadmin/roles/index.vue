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
      <div class="mb-3">
        <el-button type="primary" icon="plus" @click="openCreate">新建角色</el-button>
        <ContentBatch resource="roles" :selection="selection" @saved="load" />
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

    <el-dialog v-model="dialogVisible" :title="editingId ? '编辑角色' : '新建角色'" width="680px" destroy-on-close @closed="onDialogClosed">
      <el-form ref="formRef" :model="form" :rules="formRules" label-width="90px">
        <el-row :gutter="12">
          <el-col :span="12">
            <el-form-item label="影片 ID" prop="vod_id">
              <el-input v-model="form.vod_id" placeholder="必填" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="角色名" prop="name">
              <el-input v-model="form.name" placeholder="必填" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="演员 ID">
              <el-input v-model="form.actor_id" placeholder="0=仅有姓名" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="演员名">
              <el-input v-model="form.actor_name" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="英文名">
              <el-input v-model="form.en" placeholder="留空自动转写" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="首字母">
              <el-input v-model="form.letter" maxlength="1" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="剧照">
              <el-input v-model="form.pic" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="排序">
              <el-input-number v-model="form.sort" :min="0" :max="65535" />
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
            <el-form-item label="备注">
              <el-input v-model="form.remarks" type="textarea" :rows="2" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="24">
            <el-form-item label="正文">
              <el-input v-model="form.content" type="textarea" :rows="3" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="跳转地址">
              <el-input v-model="form.jump_url" clearable />
            </el-form-item>
          </el-col>
        </el-row>
        <el-form-item label="多语言">
          <ContentI18nPane v-model="translations" type="role" :original="original" />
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
  import { formatDate } from '@/utils/format'
  import { fetchRoleList, fetchRoleDetail, saveRole, recycleRoles, restoreRoles, deleteRoles, classifyCrudError } from './api.js'
  import {
    createListModel,
    PIC_OPTIONS,
    statusLabel,
    picLabel,
    formatErrorTitle
  } from './listLogic.js'
  import { emptyForm, fromDetail, validateForm, buildPayload } from './formLogic.js'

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

  const selection = ref([])
  const onSelectionChange = (rows) => {
    selection.value = rows
  }

  // ——— 新建 / 编辑表单 ———

  const dialogVisible = ref(false)
  const saving = ref(false)
  const editingId = ref(null)
  const { original, translations, resetTranslations, withTranslations } = useContentTranslations('role')
  const form = reactive(emptyForm())
  const formRef = ref(null)

  const formRules = {
    name: [{ required: true, message: '角色名不能为空', trigger: 'blur' }],
    vod_id: [{ required: true, message: '必须选择所属影片', trigger: 'blur' }]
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
      const detail = await fetchRoleDetail(row.id)
      resetTranslations(detail.i18n)
      Object.assign(form, fromDetail(detail))
      dialogVisible.value = true
    } catch (e) {
      ElMessage.error(classifyCrudError(e).message || '加载角色详情失败')
    }
  }

  const onDialogClosed = () => {
    editingId.value = null
    Object.assign(form, emptyForm())
    formRef.value?.clearValidate()
  }

  const onSubmitForm = async () => {
    const isCreate = !editingId.value
    const check = validateForm(form, { isCreate })
    if (!check.ok) {
      ElMessage.error(check.errors[0].message)
      return
    }
    saving.value = true
    try {
      await saveRole(editingId.value, withTranslations(buildPayload(form)))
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
    ElMessageBox.confirm(`确定将 ${target.length} 个角色放入回收站？`, '回收确认', { type: 'warning', confirmButtonText: '放入回收站', cancelButtonText: '取消' })
      .then(async () => {
        try {
          await recycleRoles(target)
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
    ElMessageBox.confirm(`确定恢复 ${target.length} 个角色？`, '恢复确认', { type: 'info', confirmButtonText: '恢复', cancelButtonText: '取消' })
      .then(async () => {
        try {
          await restoreRoles(target)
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
    ElMessageBox.confirm(`确定永久删除 ${target.length} 个角色？仅回收站内的角色可删除。`, '永久删除确认', { type: 'error', confirmButtonText: '永久删除', cancelButtonText: '取消' })
      .then(async () => {
        try {
          await deleteRoles(target)
          ElMessage.success('已删除')
          load()
        } catch (e) {
          const c = classifyCrudError(e)
          ElMessage.error(c.code === 'role_not_in_recycle' ? '仅回收站内的角色可删除' : c.message || '删除失败')
        }
      })
      .catch(() => {})
  }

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
