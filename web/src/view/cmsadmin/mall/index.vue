<template>
  <div class="cms-mall">
    <el-tabs v-model="activeTab">
      <el-tab-pane label="商品管理" name="goods">
        <div class="gva-search-box">
          <el-form :inline="true" @submit.prevent>
            <el-form-item label="状态">
              <el-select v-model="goodsQuery.status" placeholder="全部" clearable style="width: 110px">
                <el-option v-for="opt in GOODS_STATUS_OPTIONS" :key="opt.value" :label="opt.label" :value="opt.value" />
              </el-select>
            </el-form-item>
            <el-form-item label="类型">
              <el-select v-model="goodsQuery.type" placeholder="全部" clearable style="width: 130px">
                <el-option v-for="opt in GOODS_TYPE_OPTIONS" :key="opt.value" :label="opt.label" :value="opt.value" />
              </el-select>
            </el-form-item>
            <el-form-item label="关键词">
              <el-input v-model="goodsQuery.wd" placeholder="商品名模糊" clearable style="width: 160px" @keyup.enter="loadGoods" />
            </el-form-item>
            <el-form-item>
              <el-button type="primary" icon="search" @click="loadGoods">查询</el-button>
              <el-button type="primary" icon="plus" @click="openCreate">新建商品</el-button>
              <el-button type="danger" icon="delete" :disabled="selectedGoodsIds.length === 0" @click="onBatchDelete">批量删除</el-button>
            </el-form-item>
          </el-form>
        </div>

        <el-alert v-if="goodsState === 'forbidden'" title="无权限：缺少 mall.read 权限点" type="warning" show-icon :closable="false" class="mb-3" />
        <el-alert v-else-if="goodsState === 'error'" :title="goodsErrorTitle" type="error" show-icon :closable="false" class="mb-3" />

        <el-table v-loading="goodsState === 'loading'" :data="goodsItems" row-key="id" border @selection-change="onGoodsSelection">
          <el-table-column type="selection" width="46" />
          <el-table-column align="left" label="ID" prop="id" width="80" />
          <el-table-column align="left" label="商品名" prop="name" min-width="180" show-overflow-tooltip />
          <el-table-column align="left" label="类型" width="110">
            <template #default="scope">{{ scope.row.typeLabel }}</template>
          </el-table-column>
          <el-table-column align="left" label="积分" prop="points" width="90" />
          <el-table-column align="left" label="库存" prop="stock" width="90" />
          <el-table-column align="left" label="排序" prop="sort" width="80" />
          <el-table-column align="left" label="状态" width="90">
            <template #default="scope">
              <el-tag :type="scope.row.status === GOODS_STATUS_ON ? 'success' : 'info'">{{ scope.row.statusLabel }}</el-tag>
            </template>
          </el-table-column>
          <el-table-column align="left" label="操作" width="150" fixed="right">
            <template #default="scope">
              <el-button link type="primary" size="small" @click="openEdit(scope.row)">编辑</el-button>
              <el-button link type="danger" size="small" @click="onDeleteOne(scope.row)">删除</el-button>
            </template>
          </el-table-column>
        </el-table>

        <div class="gva-pagination">
          <el-pagination
            :current-page="goodsPagination.page"
            :page-size="goodsPagination.per_page"
            :page-sizes="[10, 20, 50, 100]"
            :total="goodsPagination.total"
            layout="total, sizes, prev, pager, next, jumper"
            @current-change="(p) => onGoodsPageChange(p)"
            @size-change="(s) => onGoodsSizeChange(s)"
          />
        </div>
      </el-tab-pane>

      <el-tab-pane label="订单列表" name="orders">
        <div class="gva-search-box">
          <el-form :inline="true" @submit.prevent>
            <el-form-item label="状态">
              <el-select v-model="ordersQuery.status" placeholder="全部" clearable style="width: 120px">
                <el-option v-for="opt in ORDER_STATUS_OPTIONS" :key="opt.value" :label="opt.label" :value="opt.value" />
              </el-select>
            </el-form-item>
            <el-form-item label="会员ID">
              <el-input v-model="ordersQuery.userId" placeholder="会员ID" clearable style="width: 130px" @keyup.enter="loadOrders" />
            </el-form-item>
            <el-form-item>
              <el-button type="primary" icon="search" @click="loadOrders">查询</el-button>
            </el-form-item>
          </el-form>
        </div>

        <el-alert v-if="ordersState === 'forbidden'" title="无权限：缺少 mall.order.read 权限点" type="warning" show-icon :closable="false" class="mb-3" />
        <el-alert v-else-if="ordersState === 'error'" :title="ordersErrorTitle" type="error" show-icon :closable="false" class="mb-3" />

        <el-table v-loading="ordersState === 'loading'" :data="orderItems" row-key="id" border>
          <el-table-column align="left" label="ID" prop="id" width="90" />
          <el-table-column align="left" label="会员ID" prop="userId" width="100" />
          <el-table-column align="left" label="商品" prop="goodsName" min-width="160" show-overflow-tooltip />
          <el-table-column align="left" label="类型" width="110">
            <template #default="scope">{{ scope.row.goodsTypeLabel }}</template>
          </el-table-column>
          <el-table-column align="left" label="积分" prop="points" width="90" />
          <el-table-column align="left" label="数量" prop="quantity" width="80" />
          <el-table-column align="left" label="状态" width="100">
            <template #default="scope">{{ scope.row.statusLabel }}</template>
          </el-table-column>
          <el-table-column align="left" label="下单时间" min-width="170">
            <template #default="scope">{{ scope.row.createdAt || '-' }}</template>
          </el-table-column>
        </el-table>

        <div class="gva-pagination">
          <el-pagination
            :current-page="ordersPagination.page"
            :page-size="ordersPagination.per_page"
            :page-sizes="[10, 20, 50, 100]"
            :total="ordersPagination.total"
            layout="total, sizes, prev, pager, next, jumper"
            @current-change="(p) => onOrdersPageChange(p)"
            @size-change="(s) => onOrdersSizeChange(s)"
          />
        </div>
      </el-tab-pane>
    </el-tabs>

    <el-dialog v-model="dialogVisible" :title="editingId === null ? '新建商品' : '编辑商品'" width="480px" :close-on-click-modal="false">
      <el-form label-width="90px" @submit.prevent>
        <el-form-item label="商品名" :error="formErrors.name">
          <el-input v-model="goodsForm.name" placeholder="商品名" clearable />
        </el-form-item>
        <el-form-item label="类型" :error="formErrors.type">
          <el-select v-model="goodsForm.type" placeholder="选择类型" style="width: 100%">
            <el-option v-for="opt in GOODS_TYPE_OPTIONS" :key="opt.value" :label="opt.label" :value="opt.value" />
          </el-select>
        </el-form-item>
        <el-form-item label="积分" :error="formErrors.points">
          <el-input-number v-model="goodsForm.points" :min="0" style="width: 100%" />
        </el-form-item>
        <el-form-item label="库存" :error="formErrors.stock">
          <el-input-number v-model="goodsForm.stock" :min="0" style="width: 100%" />
        </el-form-item>
        <el-form-item label="排序">
          <el-input-number v-model="goodsForm.sort" :min="0" style="width: 100%" />
        </el-form-item>
        <el-form-item label="状态">
          <el-radio-group v-model="goodsForm.status">
            <el-radio :value="GOODS_STATUS_ON">上架</el-radio>
            <el-radio :value="GOODS_STATUS_OFF">下架</el-radio>
          </el-radio-group>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="dialogVisible = false">取消</el-button>
        <el-button type="primary" :loading="mutating" @click="onSubmit">保存</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup>
  import { computed, onMounted, reactive, ref } from 'vue'
  import { ElMessage, ElMessageBox } from 'element-plus'
  import {
    createGoods,
    deleteGoods,
    deleteGoodsBatch,
    fetchGoodsList,
    fetchOrdersList,
    updateGoods
  } from './api.js'
  import {
    DEFAULT_PAGE,
    DEFAULT_PER_PAGE,
    GOODS_TYPE_OPTIONS,
    GOODS_STATUS_OPTIONS,
    ORDER_STATUS_OPTIONS,
    GOODS_STATUS_ON,
    GOODS_STATUS_OFF,
    buildGoodsQuery,
    buildOrdersQuery,
    validateGoods,
    validateDeleteIds,
    formatErrorTitle
  } from './mallLogic.js'

  defineOptions({ name: 'CmsMall' })

  const activeTab = ref('goods')

  // ---- goods state ----
  const goodsState = ref('idle')
  const goodsItems = ref([])
  const goodsPagination = ref({ page: DEFAULT_PAGE, per_page: DEFAULT_PER_PAGE, total: 0, total_pages: 0 })
  const goodsError = ref(null)
  const goodsQuery = reactive({ page: DEFAULT_PAGE, perPage: DEFAULT_PER_PAGE, status: null, type: '', wd: '' })
  const selectedGoodsIds = ref([])

  // ---- orders state ----
  const ordersState = ref('idle')
  const orderItems = ref([])
  const ordersPagination = ref({ page: DEFAULT_PAGE, per_page: DEFAULT_PER_PAGE, total: 0, total_pages: 0 })
  const ordersError = ref(null)
  const ordersQuery = reactive({ page: DEFAULT_PAGE, perPage: DEFAULT_PER_PAGE, status: null, userId: null })

  // ---- form state ----
  const dialogVisible = ref(false)
  const editingId = ref(null)
  const mutating = ref(false)
  const goodsForm = reactive({ name: '', type: 'vip', points: 0, stock: 0, sort: 0, status: GOODS_STATUS_ON, ext: {} })
  const formErrors = reactive({ name: '', type: '', points: '', stock: '' })

  const goodsErrorTitle = computed(() => formatErrorTitle(goodsError.value))
  const ordersErrorTitle = computed(() => formatErrorTitle(ordersError.value))

  async function loadGoods() {
    const built = buildGoodsQuery(goodsQuery)
    if (!built.ok) {
      goodsState.value = 'error'
      goodsError.value = { message: built.errors[0].message }
      return
    }
    goodsState.value = 'loading'
    goodsError.value = null
    try {
      const res = await fetchGoodsList(built.query)
      if (res.ok) {
        goodsItems.value = res.items
        goodsPagination.value = res.pagination
        goodsState.value = 'success'
      } else {
        goodsItems.value = []
        goodsError.value = { message: res.message }
        goodsState.value = res.code === 'forbidden' ? 'forbidden' : 'error'
      }
    } catch (e) {
      goodsItems.value = []
      goodsError.value = { message: e.message || '请求失败' }
      goodsState.value = 'error'
    }
  }

  async function loadOrders() {
    const built = buildOrdersQuery(ordersQuery)
    if (!built.ok) {
      ordersState.value = 'error'
      ordersError.value = { message: built.errors[0].message }
      return
    }
    ordersState.value = 'loading'
    ordersError.value = null
    try {
      const res = await fetchOrdersList(built.query)
      if (res.ok) {
        orderItems.value = res.items
        ordersPagination.value = res.pagination
        ordersState.value = 'success'
      } else {
        orderItems.value = []
        ordersError.value = { message: res.message }
        ordersState.value = res.code === 'forbidden' ? 'forbidden' : 'error'
      }
    } catch (e) {
      orderItems.value = []
      ordersError.value = { message: e.message || '请求失败' }
      ordersState.value = 'error'
    }
  }

  const onGoodsPageChange = (p) => { goodsQuery.page = p; loadGoods() }
  const onGoodsSizeChange = (s) => { goodsQuery.page = DEFAULT_PAGE; goodsQuery.perPage = s; loadGoods() }
  const onOrdersPageChange = (p) => { ordersQuery.page = p; loadOrders() }
  const onOrdersSizeChange = (s) => { ordersQuery.page = DEFAULT_PAGE; ordersQuery.perPage = s; loadOrders() }

  const onGoodsSelection = (rows) => { selectedGoodsIds.value = rows.map((r) => r.id) }

  const openCreate = () => {
    editingId.value = null
    Object.assign(goodsForm, { name: '', type: 'vip', points: 0, stock: 0, sort: 0, status: GOODS_STATUS_ON, ext: {} })
    clearFormErrors()
    dialogVisible.value = true
  }

  const openEdit = (row) => {
    editingId.value = row.id
    Object.assign(goodsForm, { name: row.name, type: row.type, points: row.points, stock: row.stock, sort: row.sort, status: row.status, ext: row.ext || {} })
    clearFormErrors()
    dialogVisible.value = true
  }

  const clearFormErrors = () => {
    formErrors.name = ''
    formErrors.type = ''
    formErrors.points = ''
    formErrors.stock = ''
  }

  const onSubmit = async () => {
    const checked = validateGoods(goodsForm)
    if (!checked.ok) {
      clearFormErrors()
      for (const e of checked.errors) formErrors[e.field] = e.message
      return
    }
    mutating.value = true
    const result = editingId.value === null
      ? await createGoods(checked.body)
      : await updateGoods(editingId.value, checked.body)
    mutating.value = false
    if (!result.ok) {
      ElMessage.error(result.message)
      return
    }
    ElMessage.success(editingId.value === null ? '已创建商品' : '已更新商品')
    dialogVisible.value = false
    loadGoods()
  }

  const onDeleteOne = async (row) => {
    try {
      await ElMessageBox.confirm(`确认删除商品「${row.name}」？`, '删除商品', { type: 'warning', confirmButtonText: '删除', cancelButtonText: '取消' })
    } catch (e) { return }
    mutating.value = true
    const result = await deleteGoods(row.id)
    mutating.value = false
    if (!result.ok) { ElMessage.error(result.message); return }
    ElMessage.success('已删除商品')
    loadGoods()
  }

  const onBatchDelete = async () => {
    const checked = validateDeleteIds(selectedGoodsIds.value)
    if (!checked.ok) { ElMessage.error(checked.errors[0].message); return }
    try {
      await ElMessageBox.confirm(`确认删除选中的 ${checked.ids.length} 个商品？`, '批量删除', { type: 'warning', confirmButtonText: '删除', cancelButtonText: '取消' })
    } catch (e) { return }
    mutating.value = true
    const result = await deleteGoodsBatch(checked.ids)
    mutating.value = false
    if (!result.ok) { ElMessage.error(result.message); return }
    ElMessage.success('已删除商品')
    selectedGoodsIds.value = []
    loadGoods()
  }

  onMounted(() => {
    loadGoods()
  })
</script>

<style scoped>
  .cms-mall .gva-pagination {
    margin-top: 16px;
    display: flex;
    justify-content: flex-end;
  }
</style>
