<template>
  <div class="cms-cards">
    <div class="gva-search-box">
      <el-form :inline="true" @submit.prevent>
        <el-form-item label="销售状态">
          <el-select v-model="query.saleStatus" placeholder="全部" clearable style="width: 110px">
            <el-option v-for="(label, value) in SALE_STATUS_LABELS" :key="value" :label="label" :value="Number(value)" />
          </el-select>
        </el-form-item>
        <el-form-item label="使用状态">
          <el-select v-model="query.useStatus" placeholder="全部" clearable style="width: 110px">
            <el-option v-for="(label, value) in USE_STATUS_LABELS" :key="value" :label="label" :value="Number(value)" />
          </el-select>
        </el-form-item>
        <el-form-item label="会员ID">
          <el-input v-model="query.userId" placeholder="会员ID" clearable style="width: 120px" @keyup.enter="onSearch" />
        </el-form-item>
        <el-form-item label="卡号">
          <el-input v-model="query.wd" placeholder="卡号模糊" clearable style="width: 150px" @keyup.enter="onSearch" />
        </el-form-item>
        <el-form-item>
          <el-button type="primary" icon="search" @click="onSearch">查询</el-button>
          <el-button type="primary" icon="plus" @click="openBatch">批量生成</el-button>
          <el-button type="danger" icon="delete" :disabled="selectedIds.length === 0" @click="onBatchDelete">批量删除</el-button>
          <el-button type="danger" plain icon="delete" @click="onDeleteAll">删除全部</el-button>
        </el-form-item>
      </el-form>
    </div>

    <el-alert v-if="state === 'forbidden'" title="无权限：缺少 card.read 权限点" type="warning" show-icon :closable="false" class="mb-3" />
    <el-alert v-else-if="state === 'error'" :title="errorTitle" type="error" show-icon :closable="false" class="mb-3" />

    <el-table v-loading="state === 'loading'" :data="items" row-key="id" border @selection-change="onSelectionChange">
      <el-table-column type="selection" width="46" />
      <el-table-column align="left" label="ID" prop="id" width="90" />
      <el-table-column align="left" label="卡号" prop="no" min-width="180" show-overflow-tooltip />
      <el-table-column align="left" label="金额" prop="money" width="100" />
      <el-table-column align="left" label="积分" prop="points" width="90" />
      <el-table-column align="left" label="销售" width="90">
        <template #default="scope">{{ scope.row.saleStatusLabel }}</template>
      </el-table-column>
      <el-table-column align="left" label="使用" width="90">
        <template #default="scope">{{ scope.row.useStatusLabel }}</template>
      </el-table-column>
      <el-table-column align="left" label="会员ID" prop="userId" width="100" />
      <el-table-column align="left" label="使用时间" min-width="170">
        <template #default="scope">{{ scope.row.usedAt || '-' }}</template>
      </el-table-column>
      <el-table-column align="left" label="生成时间" min-width="170">
        <template #default="scope">{{ scope.row.createdAt || '-' }}</template>
      </el-table-column>
    </el-table>

    <div class="gva-pagination">
      <el-pagination
        :current-page="pagination.page"
        :page-size="pagination.per_page"
        :page-sizes="[10, 20, 50, 100]"
        :total="pagination.total"
        layout="total, sizes, prev, pager, next, jumper"
        @current-change="onPageChange"
        @size-change="onSizeChange"
      />
    </div>

    <el-dialog v-model="batchVisible" title="批量生成卡券" width="480px" :close-on-click-modal="false">
      <el-form label-width="110px" @submit.prevent>
        <el-form-item label="数量" :error="batchErrors.count">
          <el-input-number v-model="batchForm.count" :min="1" :max="BATCH_COUNT_MAX" style="width: 100%" />
        </el-form-item>
        <el-form-item label="金额" :error="batchErrors.money">
          <el-input-number v-model="batchForm.money" :min="0" :precision="2" style="width: 100%" />
        </el-form-item>
        <el-form-item label="积分" :error="batchErrors.points">
          <el-input-number v-model="batchForm.points" :min="0" style="width: 100%" />
        </el-form-item>
        <el-form-item label="卡号字符集">
          <el-select v-model="batchForm.noCharset" style="width: 100%">
            <el-option v-for="opt in CHARSET_OPTIONS" :key="opt.value" :label="opt.label" :value="opt.value" />
          </el-select>
        </el-form-item>
        <el-form-item label="密码字符集">
          <el-select v-model="batchForm.pwdCharset" style="width: 100%">
            <el-option v-for="opt in CHARSET_OPTIONS" :key="opt.value" :label="opt.label" :value="opt.value" />
          </el-select>
        </el-form-item>
        <el-form-item label="返回格式">
          <el-radio-group v-model="batchForm.format">
            <el-radio value="json">JSON（页面展示密码）</el-radio>
            <el-radio value="csv">CSV（下载）</el-radio>
          </el-radio-group>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="batchVisible = false">取消</el-button>
        <el-button type="primary" :loading="mutating" @click="onSubmitBatch">生成</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="resultVisible" title="生成结果（密码仅此一次展示）" width="640px">
      <el-table :data="batchResult" border max-height="420">
        <el-table-column align="left" label="卡号" prop="no" min-width="200" show-overflow-tooltip />
        <el-table-column align="left" label="密码" prop="password" min-width="180" show-overflow-tooltip />
        <el-table-column align="left" label="金额" prop="money" width="90" />
        <el-table-column align="left" label="积分" prop="points" width="90" />
      </el-table>
    </el-dialog>
  </div>
</template>

<script setup>
  import { computed, onMounted, reactive, ref } from 'vue'
  import { ElMessage, ElMessageBox } from 'element-plus'
  import { batchCreateCards, deleteCards, fetchCardsList } from './api.js'
  import {
    DEFAULT_PAGE,
    DEFAULT_PER_PAGE,
    BATCH_COUNT_MAX,
    CHARSET_OPTIONS,
    SALE_STATUS_LABELS,
    USE_STATUS_LABELS,
    buildQuery,
    validateBatch,
    validateDeleteIds,
    formatErrorTitle
  } from './cardsLogic.js'

  defineOptions({ name: 'CmsCards' })

  const state = ref('idle')
  const items = ref([])
  const pagination = ref({ page: DEFAULT_PAGE, per_page: DEFAULT_PER_PAGE, total: 0, total_pages: 0 })
  const error = ref(null)
  const query = reactive({ page: DEFAULT_PAGE, perPage: DEFAULT_PER_PAGE, saleStatus: null, useStatus: null, userId: null, wd: '' })
  const selectedIds = ref([])

  const batchVisible = ref(false)
  const resultVisible = ref(false)
  const mutating = ref(false)
  const batchForm = reactive({ count: 10, money: 0, points: 0, noCharset: 'mixed', pwdCharset: 'mixed', format: 'json' })
  const batchErrors = reactive({ count: '', money: '', points: '' })
  const batchResult = ref([])

  const errorTitle = computed(() => formatErrorTitle(error.value))

  async function load() {
    const built = buildQuery(query)
    if (!built.ok) {
      state.value = 'error'
      error.value = { message: built.errors[0].message }
      return
    }
    state.value = 'loading'
    error.value = null
    try {
      const res = await fetchCardsList(built.query)
      if (res.ok) {
        items.value = res.items
        pagination.value = res.pagination
        state.value = 'success'
      } else {
        items.value = []
        error.value = { message: res.message }
        state.value = res.code === 'forbidden' ? 'forbidden' : 'error'
      }
    } catch (e) {
      items.value = []
      error.value = { message: e.message || '请求失败' }
      state.value = 'error'
    }
  }

  const onSearch = () => { query.page = DEFAULT_PAGE; load() }
  const onPageChange = (p) => { query.page = p; load() }
  const onSizeChange = (s) => { query.page = DEFAULT_PAGE; query.perPage = s; load() }
  const onSelectionChange = (rows) => { selectedIds.value = rows.map((r) => r.id) }

  const openBatch = () => {
    Object.assign(batchForm, { count: 10, money: 0, points: 0, noCharset: 'mixed', pwdCharset: 'mixed', format: 'json' })
    batchErrors.count = ''
    batchErrors.money = ''
    batchErrors.points = ''
    batchVisible.value = true
  }

  const onSubmitBatch = async () => {
    const checked = validateBatch(batchForm)
    if (!checked.ok) {
      batchErrors.count = ''
      batchErrors.money = ''
      batchErrors.points = ''
      for (const e of checked.errors) batchErrors[e.field] = e.message
      return
    }
    mutating.value = true
    const result = await batchCreateCards(checked.body)
    mutating.value = false
    if (!result.ok) {
      ElMessage.error(result.message)
      return
    }
    batchVisible.value = false
    if (checked.body.format === 'csv') {
      ElMessage.success('已生成卡券（CSV 下载）')
      load()
      return
    }
    batchResult.value = (result.data && Array.isArray(result.data.items)) ? result.data.items : []
    resultVisible.value = true
    load()
  }

  const onBatchDelete = async () => {
    const checked = validateDeleteIds(selectedIds.value)
    if (!checked.ok) { ElMessage.error(checked.errors[0].message); return }
    try {
      await ElMessageBox.confirm(`确认删除选中的 ${checked.ids.length} 张卡券？`, '批量删除', { type: 'warning', confirmButtonText: '删除', cancelButtonText: '取消' })
    } catch (e) { return }
    mutating.value = true
    const result = await deleteCards(checked.ids)
    mutating.value = false
    if (!result.ok) { ElMessage.error(result.message); return }
    ElMessage.success('已删除卡券')
    selectedIds.value = []
    load()
  }

  const onDeleteAll = async () => {
    try {
      await ElMessageBox.confirm('确认删除全部卡券？此操作不可撤销。', '删除全部', { type: 'warning', confirmButtonText: '删除全部', cancelButtonText: '取消' })
    } catch (e) { return }
    mutating.value = true
    const result = await deleteCards(null)
    mutating.value = false
    if (!result.ok) { ElMessage.error(result.message); return }
    ElMessage.success('已删除全部卡券')
    selectedIds.value = []
    load()
  }

  onMounted(load)
</script>

<style scoped>
  .cms-cards .gva-pagination {
    margin-top: 16px;
    display: flex;
    justify-content: flex-end;
  }
</style>
