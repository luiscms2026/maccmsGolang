<template>
  <div>
    <div class="gva-search-box">
      <el-button type="primary" icon="plus" @click="openCreate">
        新建标签
      </el-button>
      <el-button
        type="danger"
        icon="delete"
        :disabled="selectedIds.length === 0 || mutating"
        @click="onBatchDelete"
      >
        批量删除{{ selectedIds.length ? `（${selectedIds.length}）` : '' }}
      </el-button>
      <el-button type="primary" icon="refresh" :loading="loading" @click="reload">
        刷新
      </el-button>
    </div>

    <div class="gva-table-box" v-loading="loading">
      <el-table
        v-if="state === LIST_STATE.READY"
        :data="items"
        row-key="id"
        style="width: 100%"
        tooltip-effect="dark"
        @selection-change="onSelectionChange"
      >
        <el-table-column type="selection" width="46" />
        <el-table-column align="left" label="ID" prop="id" width="90" />
        <el-table-column
          align="left"
          label="标签名"
          prop="name"
          min-width="180"
          show-overflow-tooltip
        />
        <el-table-column
          align="left"
          label="Slug"
          prop="slug"
          min-width="180"
          show-overflow-tooltip
        />
        <el-table-column
          align="left"
          label="引用次数"
          prop="use_count"
          width="110"
        />
        <el-table-column align="left" label="操作" width="150" fixed="right">
          <template #default="scope">
            <el-button link type="primary" size="small" @click="openEdit(scope.row)">
              编辑
            </el-button>
            <el-button link type="danger" size="small" @click="onDeleteOne(scope.row)">
              删除
            </el-button>
          </template>
        </el-table-column>
      </el-table>

      <el-empty
        v-else-if="state === LIST_STATE.EMPTY"
        description="暂无标签数据"
      />

      <el-alert
        v-else-if="state === LIST_STATE.FORBIDDEN"
        title="没有访问标签列表的权限"
        type="warning"
        show-icon
        :closable="false"
      />

      <el-alert
        v-else-if="state === LIST_STATE.ERROR"
        :title="errorMessage"
        type="error"
        show-icon
        :closable="false"
      />

      <div v-if="pagination.total > 0" class="gva-pagination">
        <el-pagination
          :current-page="page"
          :page-size="pageSize"
          :page-sizes="PAGE_SIZES"
          :total="pagination.total"
          layout="total, sizes, prev, pager, next, jumper"
          @current-change="handlePageChange"
          @size-change="handleSizeChange"
        />
      </div>
    </div>

    <el-dialog
      v-model="dialogVisible"
      :title="editingId === null ? '新建标签' : '编辑标签'"
      width="420px"
      :close-on-click-modal="false"
    >
      <el-form label-width="80px" @submit.prevent>
        <el-form-item label="标签名" :error="nameError">
          <el-input
            v-model="nameInput"
            placeholder="请输入标签名"
            :maxlength="NAME_MAX"
            clearable
            @keyup.enter="onSubmit"
          />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="dialogVisible = false">取消</el-button>
        <el-button type="primary" :loading="mutating" @click="onSubmit">
          保存
        </el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup>
  import { computed, onMounted, ref } from 'vue'
  import { ElMessage, ElMessageBox } from 'element-plus'
  import {
    createTag,
    deleteTags,
    fetchTagsList,
    updateTag
  } from './api.js'
  import {
    LIST_STATE,
    ERROR_KIND,
    PAGE_SIZES,
    buildQuery,
    deriveState
  } from './listLogic.js'
  import { NAME_MAX, validateName, validateDeleteIds } from './formLogic.js'

  defineOptions({
    name: 'CmsTagsList'
  })

  const page = ref(1)
  const pageSize = ref(20)
  const loading = ref(false)
  const items = ref([])
  const pagination = ref({
    page: 1,
    per_page: 20,
    total: 0,
    total_pages: 0
  })
  const error = ref(null)

  const selectedIds = ref([])
  const mutating = ref(false)
  const dialogVisible = ref(false)
  const editingId = ref(null)
  const nameInput = ref('')
  const nameError = ref('')

  const state = computed(() =>
    deriveState(loading.value, items.value, error.value)
  )
  const errorMessage = computed(() =>
    error.value && error.value.message
      ? error.value.message
      : '加载标签列表失败'
  )

  const fetchList = async () => {
    const { query, errors } = buildQuery({
      page: page.value,
      per_page: pageSize.value
    })
    if (errors.length) {
      items.value = []
      error.value = {
        kind: ERROR_KIND.VALIDATION,
        code: 'validation_failed',
        message: errors[0]
      }
      return
    }
    loading.value = true
    error.value = null
    try {
      const res = await fetchTagsList(query)
      if (res.ok) {
        items.value = res.items
        pagination.value = res.pagination
      } else {
        items.value = []
        error.value = res.error
      }
    } catch (e) {
      items.value = []
      error.value = { kind: ERROR_KIND.UNKNOWN, code: 'unknown_error', message: e.message || '请求失败' }
    } finally {
      loading.value = false
    }
  }

  const reload = () => fetchList()

  const handlePageChange = (val) => {
    page.value = val
    fetchList()
  }

  const handleSizeChange = (val) => {
    pageSize.value = val
    page.value = 1
    fetchList()
  }

  const onSelectionChange = (rows) => {
    selectedIds.value = rows.map((row) => row.id)
  }

  const openCreate = () => {
    editingId.value = null
    nameInput.value = ''
    nameError.value = ''
    dialogVisible.value = true
  }

  const openEdit = (row) => {
    editingId.value = row.id
    nameInput.value = row.name
    nameError.value = ''
    dialogVisible.value = true
  }

  const onSubmit = async () => {
    const checked = validateName(nameInput.value)
    if (!checked.ok) {
      nameError.value = checked.errors[0].message
      return
    }
    nameError.value = ''
    mutating.value = true
    const result =
      editingId.value === null
        ? await createTag(checked.name)
        : await updateTag(editingId.value, checked.name)
    mutating.value = false
    if (!result.ok) {
      ElMessage.error(result.error && result.error.message ? result.error.message : '操作失败')
      return
    }
    ElMessage.success(editingId.value === null ? '已创建标签' : '已更新标签')
    dialogVisible.value = false
    fetchList()
  }

  const onDeleteOne = async (row) => {
    try {
      await ElMessageBox.confirm(
        `确认删除标签「${row.name}」？若仍被内容引用将无法删除。`,
        '删除标签',
        { type: 'warning', confirmButtonText: '删除', cancelButtonText: '取消' }
      )
    } catch (e) {
      return
    }
    await doDelete([row.id])
  }

  const onBatchDelete = async () => {
    const checked = validateDeleteIds(selectedIds.value)
    if (!checked.ok) {
      ElMessage.error(checked.errors[0].message)
      return
    }
    try {
      await ElMessageBox.confirm(
        `确认删除选中的 ${checked.ids.length} 个标签？若仍被内容引用将无法删除。`,
        '批量删除',
        { type: 'warning', confirmButtonText: '删除', cancelButtonText: '取消' }
      )
    } catch (e) {
      return
    }
    await doDelete(checked.ids)
  }

  const doDelete = async (ids) => {
    mutating.value = true
    const result = await deleteTags(ids)
    mutating.value = false
    if (!result.ok) {
      ElMessage.error(result.error && result.error.message ? result.error.message : '删除失败')
      return
    }
    ElMessage.success('已删除标签')
    selectedIds.value = []
    fetchList()
  }

  onMounted(fetchList)
</script>

<style scoped>
  .gva-search-box {
    display: flex;
    gap: 8px;
    align-items: center;
  }

  .gva-table-box :deep(.el-alert) {
    margin-bottom: 12px;
  }
</style>
