<template>
  <div class="cms-live-categories">
    <div class="gva-table-box">
      <div class="gva-table-box__toolbar">
        <el-button type="primary" icon="plus" @click="openCreate">
          新建分类
        </el-button>
        <el-button icon="refresh" :loading="state.phase === 'loading'" @click="load">
          刷新
        </el-button>
      </div>

      <el-alert
        v-if="state.phase === 'forbidden'"
        title="无权限：缺少 live_category.read 权限，无法查看直播分类"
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

      <el-table
        v-loading="state.phase === 'loading'"
        :data="state.items"
        row-key="id"
        element-loading-text="加载中..."
      >
        <el-table-column align="left" label="ID" prop="id" width="70" />
        <el-table-column align="left" label="名称" prop="name" min-width="160" show-overflow-tooltip />
        <el-table-column align="left" label="英文别名" prop="en" min-width="140" show-overflow-tooltip />
        <el-table-column align="left" label="图片" width="90">
          <template #default="scope">
            <el-image
              v-if="scope.row.pic"
              :src="scope.row.pic"
              fit="cover"
              style="width: 40px; height: 40px"
              :preview-src-list="[scope.row.pic]"
              :preview-teleported="true"
            />
            <span v-else class="text-gray-400">—</span>
          </template>
        </el-table-column>
        <el-table-column align="left" label="排序" prop="sort" width="80" />
        <el-table-column align="left" label="状态" width="90">
          <template #default="scope">
            <el-tag :type="statusTagType(scope.row.status)" disable-transitions>
              {{ statusLabel(scope.row.status) }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column align="left" label="更新时间" prop="updated_at" min-width="160" />
        <el-table-column align="left" label="操作" width="160" fixed="right">
          <template #default="scope">
            <el-button link type="primary" size="small" @click="openEdit(scope.row)">
              编辑
            </el-button>
            <el-button link type="danger" size="small" @click="onDelete(scope.row)">
              删除
            </el-button>
          </template>
        </el-table-column>

        <template #empty>
          <el-empty
            v-if="state.phase !== 'loading'"
            description="暂无数据"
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

    <!-- 新建 / 编辑表单对话框 -->
    <el-dialog
      v-model="dialog.visible"
      :title="dialog.mode === 'create' ? '新建直播分类' : '编辑直播分类'"
      width="520px"
      :close-on-click-modal="false"
      @closed="onDialogClosed"
    >
      <el-form ref="formRef" :model="form" :rules="formRules" label-width="90px">
        <el-form-item label="名称" prop="name">
          <el-input
            v-model="form.name"
            :maxlength="NAME_MAX"
            show-word-limit
            placeholder="请输入分类名称（必填）"
          />
        </el-form-item>
        <el-form-item label="英文别名" prop="en">
          <el-input
            v-model="form.en"
            :maxlength="EN_MAX"
            show-word-limit
            placeholder="留空则由名称自动派生"
          />
        </el-form-item>
        <el-form-item label="图片地址" prop="pic">
          <el-input
            v-model="form.pic"
            :maxlength="PIC_MAX"
            show-word-limit
            placeholder="http(s):// 或 mac: 协议地址，可留空"
          />
        </el-form-item>
        <el-form-item label="排序" prop="sort">
          <el-input-number
            v-model="form.sort"
            :min="SORT_MIN"
            :max="SORT_MAX"
            :step="1"
            step-strictly
            controls-position="right"
          />
        </el-form-item>
        <el-form-item label="状态" prop="status">
          <el-switch
            v-model="form.status"
            :active-value="1"
            :inactive-value="0"
            active-text="启用"
            inactive-text="停用"
          />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="dialog.visible = false">取消</el-button>
        <el-button type="primary" :loading="dialog.saving" @click="onSubmit">
          保存
        </el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup>
  import { computed, onMounted, reactive, ref } from 'vue'
  import { ElMessage, ElMessageBox } from 'element-plus'
  import {
    fetchCategoryList,
    createCategory,
    updateCategory,
    deleteCategory
  } from './api.js'
  import {
    NAME_MAX,
    EN_MAX,
    PIC_MAX,
    SORT_MIN,
    SORT_MAX,
    createListModel,
    validateCategoryField,
    buildCategoryPayload,
    statusLabel,
    statusTagType,
    formatErrorTitle,
    formatDeleteSuccess
  } from './listLogic.js'

  defineOptions({
    name: 'CmsLiveCategoryList'
  })

  // ---- 列表状态机 ----
  const state = reactive({
    phase: 'idle',
    items: [],
    pagination: { page: 1, per_page: 20, total: 0, total_pages: 0 },
    error: null,
    query: { page: 1, perPage: 20 }
  })

  const model = createListModel({ fetchPage: fetchCategoryList, state })
  const load = () => model.load()

  const handleCurrentChange = (page) => {
    model.setQuery({ page })
    load()
  }

  const handleSizeChange = (perPage) => {
    model.setQuery({ page: 1, perPage })
    load()
  }

  const errorTitle = computed(() => formatErrorTitle(state.error))

  // ---- 表单对话框 ----
  const formRef = ref(null)
  const dialog = reactive({
    visible: false,
    mode: 'create', // create | edit
    saving: false,
    id: null
  })

  const emptyForm = () => ({ name: '', en: '', pic: '', sort: 0, status: 1 })
  const form = reactive(emptyForm())

  // 复用 listLogic 的逐字段校验，规则描述符不在此重复（服务端仍为最终裁决）。
  const fieldValidator = (field) => (_rule, value, callback) => {
    const res = validateCategoryField(field, value)
    res.ok ? callback() : callback(new Error(res.message))
  }

  const formRules = {
    name: [{ validator: fieldValidator('name'), trigger: 'blur' }],
    en: [{ validator: fieldValidator('en'), trigger: 'blur' }],
    pic: [{ validator: fieldValidator('pic'), trigger: 'blur' }],
    sort: [{ validator: fieldValidator('sort'), trigger: 'change' }],
    status: [{ validator: fieldValidator('status'), trigger: 'change' }]
  }

  const openCreate = () => {
    Object.assign(form, emptyForm())
    dialog.mode = 'create'
    dialog.id = null
    dialog.visible = true
  }

  const openEdit = (row) => {
    Object.assign(form, {
      name: row.name,
      en: row.en,
      pic: row.pic,
      sort: row.sort,
      status: row.status
    })
    dialog.mode = 'edit'
    dialog.id = row.id
    dialog.visible = true
  }

  const onDialogClosed = () => {
    formRef.value?.clearValidate()
    Object.assign(form, emptyForm())
    dialog.id = null
  }

  const onSubmit = async () => {
    try {
      await formRef.value?.validate()
    } catch {
      return
    }
    const { ok, payload, errors } = buildCategoryPayload({ ...form })
    if (!ok) {
      ElMessage.error(errors[0].message)
      return
    }
    dialog.saving = true
    try {
      const res =
        dialog.mode === 'create'
          ? await createCategory({ payload })
          : await updateCategory({ id: dialog.id, payload })
      if (!res.ok) {
        ElMessage.error(res.message || '保存失败')
        return
      }
      ElMessage.success(dialog.mode === 'create' ? '创建成功' : '保存成功')
      dialog.visible = false
      load()
    } finally {
      dialog.saving = false
    }
  }

  const onDelete = async (row) => {
    try {
      await ElMessageBox.confirm(
        `确定删除分类「${row.name}」吗？该分类下的频道将被移至未分类。`,
        '删除确认',
        { type: 'warning', confirmButtonText: '删除', cancelButtonText: '取消' }
      )
    } catch {
      return
    }
    const res = await deleteCategory({ id: row.id })
    if (!res.ok) {
      ElMessage.error(res.message || '删除失败')
      return
    }
    ElMessage.success(formatDeleteSuccess(res.moved))
    load()
  }

  onMounted(load)
</script>

<style scoped>
  .cms-live-categories .gva-table-box__toolbar {
    margin-bottom: 12px;
    display: flex;
    gap: 8px;
  }
  .cms-live-categories .gva-pagination {
    margin-top: 16px;
    display: flex;
    justify-content: flex-end;
  }
</style>
