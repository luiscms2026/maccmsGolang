<template>
  <div class="cms-actor-list">
    <div class="gva-search-box">
      <el-form :inline="true" :model="filters" @submit.prevent>
        <el-form-item label="关键词">
          <el-input
            v-model="filters.wd"
            placeholder="姓名 / 英文名 / 别名"
            clearable
            @keyup.enter="onSearch"
          />
        </el-form-item>
        <el-form-item label="分类 ID">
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
        <el-form-item label="图片">
          <el-select v-model="filters.pic" placeholder="全部" clearable>
            <el-option v-for="p in PIC_OPTIONS" :key="p" :label="picLabel(p)" :value="p" />
          </el-select>
        </el-form-item>
        <el-form-item label="回收站">
          <el-switch v-model="filters.recycle" />
        </el-form-item>
        <el-form-item>
          <el-button type="primary" icon="search" @click="onSearch">查询</el-button>
          <el-button icon="refresh" @click="onReset">重置</el-button>
        </el-form-item>
      </el-form>
    </div>

    <el-alert
      v-if="state.phase === 'forbidden'"
      title="无权限：缺少 actor.read 权限，无法查看演员列表"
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
        <el-button type="primary" icon="plus" @click="openCreate">
          新建演员
        </el-button>
        <el-button :disabled="!selection.length" @click="openBatch">
          批量编辑
        </el-button>
        <el-button
          type="success"
          icon="refresh-left"
          :disabled="selection.length === 0"
          @click="onRestore"
        >
          恢复
        </el-button>
        <el-button
          type="warning"
          icon="delete"
          :disabled="selection.length === 0"
          @click="onRecycle"
        >
          放入回收站
        </el-button>
        <el-button
          type="danger"
          icon="delete"
          :disabled="selection.length === 0"
          @click="onDelete"
        >
          物理删除
        </el-button>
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
        <el-table-column align="left" label="图片" width="80">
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
        <el-table-column align="left" label="姓名" min-width="140" show-overflow-tooltip>
          <template #default="scope">{{ scope.row.name }}</template>
        </el-table-column>
        <el-table-column align="left" label="英文名" prop="en" min-width="130" show-overflow-tooltip />
        <el-table-column align="left" label="分类" prop="type_id" width="70" />
        <el-table-column align="left" label="状态" width="80">
          <template #default="scope">
            <el-tag v-if="scope.row.recycled_at" type="info" disable-transitions>已回收</el-tag>
            <el-tag v-else :type="scope.row.status ? 'success' : 'info'" disable-transitions>
              {{ statusLabel(scope.row.status) }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column align="left" label="级别" prop="level" width="70" />
        <el-table-column align="left" label="点击" prop="hits" width="90" />
        <el-table-column align="left" label="更新时间" min-width="160">
          <template #default="scope">{{ formatDate(scope.row.updated_at) }}</template>
        </el-table-column>
        <el-table-column align="left" label="操作" width="200" fixed="right">
          <template #default="scope">
            <el-button link type="primary" icon="edit" @click="openEdit(scope.row)">编辑</el-button>
            <el-button
              v-if="!scope.row.recycled_at"
              link
              type="warning"
              icon="delete"
              @click="onRecycle([scope.row.id])"
            >
              回收
            </el-button>
            <el-button
              v-else
              link
              type="success"
              icon="refresh-left"
              @click="onRestore([scope.row.id])"
            >
              恢复
            </el-button>
            <el-button
              v-if="scope.row.recycled_at"
              link
              type="danger"
              icon="delete"
              @click="onDelete([scope.row.id])"
            >
              删除
            </el-button>
          </template>
        </el-table-column>

        <template #empty>
          <el-empty
            v-if="state.phase !== 'loading'"
            :description="state.phase === 'empty' ? '暂无演员数据' : '暂无演员数据'"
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

    <el-dialog
      v-model="dialogVisible"
      :title="editingId ? '编辑演员' : '新建演员'"
      width="720px"
      destroy-on-close
      @closed="onDialogClosed"
    >
      <el-form ref="formRef" :model="form" :rules="formRules" label-width="90px">
        <el-row :gutter="12">
          <el-col :span="12">
            <el-form-item label="分类 ID" prop="type_id">
              <el-input v-model="form.type_id" placeholder="必填（演员分类）" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="姓名" prop="name">
              <el-input v-model="form.name" placeholder="必填" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="英文名" prop="en">
              <el-input v-model="form.en" placeholder="留空自动转写" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="别名" prop="alias">
              <el-input v-model="form.alias" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="性别" prop="sex">
              <el-input v-model="form.sex" maxlength="1" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="首字母" prop="letter">
              <el-input v-model="form.letter" maxlength="1" placeholder="留空自动派生" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="颜色" prop="color">
              <el-input v-model="form.color" maxlength="6" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="级别" prop="level">
              <el-input-number v-model="form.level" :min="0" :max="9" />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="锁定" prop="is_locked">
              <el-switch v-model="form.is_locked" :active-value="1" :inactive-value="0" />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="状态" prop="status">
              <el-select v-model="form.status">
                <el-option label="启用" :value="1" />
                <el-option label="禁用" :value="0" />
              </el-select>
            </el-form-item>
          </el-col>
          <el-col :span="24">
            <el-form-item label="图片" prop="pic">
              <el-input v-model="form.pic" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="24">
            <el-form-item label="简介" prop="blurb">
              <el-input v-model="form.blurb" type="textarea" :rows="2" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="备注" prop="remarks">
              <el-input v-model="form.remarks" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="地区" prop="area">
              <el-input v-model="form.area" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="身高" prop="height">
              <el-input v-model="form.height" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="体重" prop="weight">
              <el-input v-model="form.weight" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="生日" prop="birthday">
              <el-input v-model="form.birthday" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="出生地" prop="birth_area">
              <el-input v-model="form.birth_area" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="血型" prop="blood">
              <el-input v-model="form.blood" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="星座" prop="starsign">
              <el-input v-model="form.starsign" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="学校" prop="school">
              <el-input v-model="form.school" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="作品" prop="works">
              <el-input v-model="form.works" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="模板" prop="tpl">
              <el-input v-model="form.tpl" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="跳转地址" prop="jump_url">
              <el-input v-model="form.jump_url" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="24">
            <el-form-item label="正文" prop="content">
              <el-input v-model="form.content" type="textarea" :rows="3" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="生成时间" prop="made_at">
              <el-input v-model="form.made_at" placeholder="YYYY-MM-DD HH:mm:ss" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="标签" prop="tags">
              <el-select v-model="form.tags" multiple filterable allow-create default-first-option placeholder="回车创建标签（最多 50）" style="width: 100%">
                <el-option v-for="t in form.tags" :key="t" :label="t" :value="t" />
              </el-select>
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="扩展分类" prop="classes">
              <el-select v-model="form.classes" multiple filterable allow-create default-first-option placeholder="回车创建分类（最多 20）" style="width: 100%">
                <el-option v-for="c in form.classes" :key="c" :label="c" :value="c" />
              </el-select>
            </el-form-item>
          </el-col>
          <el-col :span="24">
            <el-form-item label="多语言" prop="i18n">
              <ContentI18nPane v-model="form.i18n" type="actor" :original="originalI18n" />
            </el-form-item>
          </el-col>
        </el-row>
      </el-form>
      <template #footer>
        <el-button @click="dialogVisible = false">取消</el-button>
        <el-button type="primary" :loading="saving" @click="onSubmitForm">保存</el-button>
      </template>
    </el-dialog>
    <el-dialog v-model="batchVisible" :title="`批量编辑 ${batchIds.length} 个演员`" width="460px">
      <el-form label-width="110px" @submit.prevent="submitBatch">
        <el-form-item label="修改字段">
          <el-select v-model="batchField" @change="batchValue = batchField === 'type_id' ? 1 : 0">
            <el-option label="状态" value="status" />
            <el-option label="锁定" value="is_locked" />
            <el-option label="级别" value="level" />
            <el-option label="分类 ID" value="type_id" />
            <el-option label="随机点击量" value="hits_random" />
          </el-select>
        </el-form-item>
        <el-form-item :label="batchField === 'hits_random' ? '点击量下限' : '新值'">
          <el-switch v-if="batchField === 'status' || batchField === 'is_locked'" v-model="batchValue" :active-value="1" :inactive-value="0" :active-text="batchField === 'status' ? '启用' : '锁定'" />
          <el-input-number v-else v-model="batchValue" :min="batchField === 'type_id' ? 1 : 0" :max="batchLimits[batchField]" :precision="0" />
        </el-form-item>
        <el-form-item v-if="batchField === 'hits_random'" label="点击量上限">
          <el-input-number v-model="batchMax" :min="0" :max="batchLimits.hits_random" :precision="0" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="batchVisible = false">取消</el-button>
        <el-button type="primary" :loading="saving" @click="submitBatch">确认批量修改</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup>
  import { computed, onMounted, reactive, ref } from 'vue'
  import { ElMessage, ElMessageBox } from 'element-plus'
  import { formatDate } from '@/utils/format'
  import ContentI18nPane from '@/components/cmsadmin/ContentI18nPane.vue'
  import {
    fetchActorList,
    fetchActorDetail,
    saveActor,
    batchActors,
    recycleActors,
    restoreActors,
    deleteActors,
    classifyError
  } from './api.js'
  import {
    createListModel,
    PIC_OPTIONS,
    statusLabel,
    picLabel,
    formatErrorTitle
  } from './listLogic.js'
  import { emptyForm, fromDetail, validateForm, buildPayload } from './formLogic.js'

  defineOptions({
    name: 'CmsActorList'
  })

  const filters = reactive({
    type_id: '',
    status: '',
    level: '',
    pic: '',
    wd: '',
    recycle: false
  })

  const state = reactive({
    phase: 'idle',
    items: [],
    pagination: { page: 1, per_page: 20, total: 0, total_pages: 0 },
    error: null,
    query: { page: 1, perPage: 20, filters: {} }
  })

  const model = createListModel({ fetchPage: fetchActorList, state })
  const load = () => model.load()

  const selection = ref([])

  const onSelectionChange = (rows) => {
    selection.value = rows
  }

  const onSearch = () => {
    model.setQuery({ page: 1, filters: { ...filters } })
    load()
  }

  const onReset = () => {
    filters.type_id = ''
    filters.status = ''
    filters.level = ''
    filters.pic = ''
    filters.wd = ''
    filters.recycle = false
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

  const errorTitle = computed(() => formatErrorTitle(state.error))

  // ——— 新建 / 编辑表单 ———

  const dialogVisible = ref(false)
  const saving = ref(false)
  const editingId = ref(null)
  const form = reactive(emptyForm())
  const formRef = ref(null)
  const originalI18n = ref({})

  const formRules = {
    name: [{ required: true, message: '姓名不能为空', trigger: 'blur' }],
    type_id: [{ required: true, message: '必须选择分类', trigger: 'blur' }]
  }

  const openCreate = () => {
    editingId.value = null
    Object.assign(form, emptyForm())
    originalI18n.value = {}
    dialogVisible.value = true
  }

  const openEdit = async (row) => {
    editingId.value = row.id
    Object.assign(form, emptyForm())
    try {
      const detail = await fetchActorDetail(row.id)
      if (editingId.value !== row.id) return
      Object.assign(form, fromDetail(detail))
      originalI18n.value = form.i18n
      dialogVisible.value = true
    } catch (err) {
      const e = classifyError(err)
      ElMessage.error(e.message || '加载演员详情失败')
    }
  }

  const onDialogClosed = () => {
    editingId.value = null
    Object.assign(form, emptyForm())
    originalI18n.value = {}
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
      const payload = buildPayload(form, { originalI18n: originalI18n.value })
      await saveActor(editingId.value, payload)
      ElMessage.success('保存成功')
      dialogVisible.value = false
      load()
    } catch (err) {
      const e = classifyError(err)
      ElMessage.error(e.message || '保存失败')
    } finally {
      saving.value = false
    }
  }

  // ——— 回收 / 恢复 / 删除（带确认） ———

  const collectIds = (idsArg) => {
    if (idsArg && Array.isArray(idsArg)) return idsArg
    return selection.value.map((r) => r.id)
  }

  const batchVisible = ref(false)
  const batchIds = ref([])
  const batchField = ref('status')
  const batchValue = ref(0)
  const batchMax = ref(0)
  const batchLimits = { type_id: 65535, level: 9, hits_random: 4294967295 }
  const openBatch = () => {
    batchIds.value = collectIds()
    batchField.value = 'status'
    batchValue.value = 0
    batchMax.value = 0
    batchVisible.value = true
  }

  const submitBatch = async () => {
    if (saving.value || !batchIds.value.length) return
    const random = batchField.value === 'hits_random'
    if (!Number.isInteger(batchValue.value) || (random && (!Number.isInteger(batchMax.value) || batchValue.value > batchMax.value))) {
      ElMessage.error('请输入有效的整数或范围')
      return
    }
    saving.value = true
    try {
      const value = random ? { min: batchValue.value, max: batchMax.value } : batchValue.value
      const result = await batchActors(batchIds.value, { [batchField.value]: value })
      const message = `已更新 ${result.updated} 个，跳过 ${result.skipped} 个`
      if (result.skipped) ElMessage.warning(message)
      else ElMessage.success(message)
      batchVisible.value = false
      load()
    } catch (err) {
      ElMessage.error(classifyError(err).message)
    } finally {
      saving.value = false
    }
  }

  const onRecycle = (ids) => {
    const target = collectIds(ids)
    if (!target.length) return
    ElMessageBox.confirm(`确定将 ${target.length} 个演员放入回收站？`, '回收确认', {
      type: 'warning',
      confirmButtonText: '放入回收站',
      cancelButtonText: '取消'
    })
      .then(async () => {
        try {
          await recycleActors(target)
          ElMessage.success('已放入回收站')
          load()
        } catch (err) {
          ElMessage.error(classifyError(err).message || '回收失败')
        }
      })
      .catch(() => {})
  }

  const onRestore = (ids) => {
    const target = collectIds(ids)
    if (!target.length) return
    ElMessageBox.confirm(`确定恢复 ${target.length} 个演员？`, '恢复确认', {
      type: 'info',
      confirmButtonText: '恢复',
      cancelButtonText: '取消'
    })
      .then(async () => {
        try {
          await restoreActors(target)
          ElMessage.success('已恢复')
          load()
        } catch (err) {
          ElMessage.error(classifyError(err).message || '恢复失败')
        }
      })
      .catch(() => {})
  }

  const onDelete = (ids) => {
    const target = collectIds(ids)
    if (!target.length) return
    ElMessageBox.confirm(
      `确定永久删除 ${target.length} 个演员？仅回收站内的演员可被删除，删除后不可恢复。`,
      '永久删除确认',
      { type: 'error', confirmButtonText: '永久删除', cancelButtonText: '取消' }
    )
      .then(async () => {
        try {
          await deleteActors(target)
          ElMessage.success('已删除')
          load()
        } catch (err) {
          const e = classifyError(err)
          ElMessage.error(e.code === 'actor_not_in_recycle' ? '仅回收站内的演员可删除' : e.message || '删除失败')
        }
      })
      .catch(() => {})
  }

  onMounted(() => {
    model.setQuery({ filters: { ...filters } })
    load()
  })
</script>

<style scoped>
  .cms-actor-list .gva-pagination {
    margin-top: 16px;
    display: flex;
    justify-content: flex-end;
  }
</style>
