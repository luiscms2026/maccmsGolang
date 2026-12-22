<template>
  <div class="cms-orders-list">
    <div class="gva-search-box">
      <el-form :inline="true" @submit.prevent>
        <el-form-item label="状态">
          <el-select
            v-model="state.query.status"
            placeholder="全部"
            clearable
            style="width: 120px"
          >
            <el-option
              v-for="opt in STATUS_FILTER_OPTIONS"
              :key="opt.value"
              :label="opt.label"
              :value="opt.value"
            />
          </el-select>
        </el-form-item>
        <el-form-item label="支付渠道">
          <el-select
            v-model="state.query.payType"
            placeholder="全部"
            clearable
            filterable
            style="width: 140px"
          >
            <el-option
              v-for="opt in PAY_TYPE_OPTIONS"
              :key="opt.value"
              :label="opt.label"
              :value="opt.value"
            />
          </el-select>
        </el-form-item>
        <el-form-item label="会员ID">
          <el-input
            v-model="state.query.userId"
            placeholder="会员ID"
            clearable
            style="width: 120px"
            @keyup.enter="onSearch"
          />
        </el-form-item>
        <el-form-item label="订单号">
          <el-input
            v-model="state.query.code"
            placeholder="订单号模糊匹配"
            clearable
            :maxlength="CODE_MAX_LEN"
            style="width: 200px"
            @keyup.enter="onSearch"
          />
        </el-form-item>
        <el-form-item label="下单时间">
          <el-date-picker
            v-model="state.query.startDate"
            type="date"
            value-format="YYYY-MM-DD"
            placeholder="开始日期"
            style="width: 150px"
          />
          <span class="cms-orders-list__date-sep">至</span>
          <el-date-picker
            v-model="state.query.endDate"
            type="date"
            value-format="YYYY-MM-DD"
            placeholder="结束日期"
            style="width: 150px"
          />
        </el-form-item>
        <el-form-item>
          <el-button type="primary" icon="search" @click="onSearch">查询</el-button>
          <el-button icon="refresh" @click="onReset">重置</el-button>
        </el-form-item>
      </el-form>
    </div>

    <div class="gva-table-box">
      <el-alert
        v-if="state.phase === 'forbidden'"
        title="无权限：缺少 order.read 权限点，无法查看储值订单"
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
      >
        <template #default>
          <el-button size="small" type="danger" plain @click="load">重试</el-button>
        </template>
      </el-alert>

      <div class="mb-3 cms-orders-list__toolbar">
        <el-button
          type="danger"
          :disabled="selectedIds.length === 0 || deleting"
          :loading="deleting"
          icon="delete"
          @click="onBatchDelete"
        >
          批量删除{{ selectedIds.length ? `（${selectedIds.length}）` : '' }}
        </el-button>
      </div>

      <el-table
        v-loading="state.phase === 'loading'"
        :data="state.items"
        row-key="id"
        border
        element-loading-text="加载中..."
        @selection-change="onSelectionChange"
      >
        <el-table-column type="selection" width="46" />
        <el-table-column align="left" label="ID" prop="id" width="90" />
        <el-table-column align="left" label="订单号" prop="code" min-width="210" show-overflow-tooltip />
        <el-table-column align="left" label="会员" min-width="140" show-overflow-tooltip>
          <template #default="scope">
            <span v-if="scope.row.userName">{{ scope.row.userName }}</span>
            <span v-else class="cms-orders-list__muted">ID {{ scope.row.userId }}</span>
          </template>
        </el-table-column>
        <el-table-column align="left" label="金额(元)" min-width="100">
          <template #default="scope">
            {{ scope.row.priceText }}
          </template>
        </el-table-column>
        <el-table-column align="left" label="积分" prop="points" min-width="90" />
        <el-table-column align="left" label="支付渠道" min-width="110">
          <template #default="scope">
            {{ scope.row.payTypeLabel }}
          </template>
        </el-table-column>
        <el-table-column align="left" label="状态" width="100">
          <template #default="scope">
            <el-tag
              :type="statusTagType(scope.row.status)"
            >
              {{ scope.row.statusLabel }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column align="left" label="支付时间" min-width="170">
          <template #default="scope">
            {{ scope.row.paidAt || '-' }}
          </template>
        </el-table-column>
        <el-table-column align="left" label="下单时间" min-width="170">
          <template #default="scope">
            {{ scope.row.createdAt || '-' }}
          </template>
        </el-table-column>

        <template #empty>
          <el-empty
            v-if="state.phase !== 'loading'"
            description="暂无储值订单数据"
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
  import { ElMessage, ElMessageBox } from 'element-plus'
  import { deleteOrders, fetchOrdersList } from './api.js'
  import {
    createListModel,
    DEFAULT_PAGE,
    DEFAULT_PER_PAGE,
    CODE_MAX_LEN,
    STATUS_FILTER_OPTIONS,
    STATUS_PAID,
    STATUS_PENDING,
    STATUS_CANCELED,
    PAY_TYPE_OPTIONS,
    formatErrorTitle,
    validateDeleteIds
  } from './listLogic.js'

  defineOptions({
    name: 'CmsOrdersList'
  })

  const state = reactive({
    phase: 'idle',
    items: [],
    pagination: { page: DEFAULT_PAGE, per_page: DEFAULT_PER_PAGE, total: 0, total_pages: 0 },
    error: null,
    query: {
      page: DEFAULT_PAGE,
      perPage: DEFAULT_PER_PAGE,
      status: null,
      payType: '',
      userId: null,
      code: '',
      startDate: '',
      endDate: ''
    }
  })

  const model = createListModel({ fetchPage: fetchOrdersList, state })

  const load = () => model.load()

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
    load()
  }

  const onReset = () => {
    model.setQuery({
      page: DEFAULT_PAGE,
      perPage: DEFAULT_PER_PAGE,
      status: null,
      payType: '',
      userId: null,
      code: '',
      startDate: '',
      endDate: ''
    })
    load()
  }

  const statusTagType = (status) => {
    if (status === STATUS_PAID) return 'success'
    if (status === STATUS_PENDING) return 'warning'
    if (status === STATUS_CANCELED) return 'info'
    return 'info'
  }

  const selectedIds = ref([])
  const deleting = ref(false)

  const onSelectionChange = (rows) => {
    selectedIds.value = rows.map((row) => row.id)
  }

  const onBatchDelete = async () => {
    const checked = validateDeleteIds(selectedIds.value)
    if (!checked.ok) {
      ElMessage.error(checked.errors[0].message)
      return
    }
    try {
      await ElMessageBox.confirm(
        `确认删除选中的 ${checked.ids.length} 笔订单？此操作不可撤销。`,
        '批量删除',
        { type: 'warning', confirmButtonText: '删除', cancelButtonText: '取消' }
      )
    } catch (e) {
      return
    }
    deleting.value = true
    const result = await deleteOrders(checked.ids)
    deleting.value = false
    if (!result.ok) {
      ElMessage.error(result.message)
      return
    }
    ElMessage.success(`已删除 ${result.data && result.data.deleted != null ? result.data.deleted : checked.ids.length} 笔订单`)
    selectedIds.value = []
    load()
  }

  const errorTitle = computed(() => formatErrorTitle(state.error))

  onMounted(() => {
    load()
  })
</script>

<style scoped>
  .cms-orders-list__date-sep {
    margin: 0 8px;
    color: #909399;
  }

  .cms-orders-list__toolbar {
    display: flex;
    justify-content: flex-end;
  }

  .cms-orders-list__muted {
    color: #909399;
  }

  .cms-orders-list .gva-pagination {
    margin-top: 16px;
    display: flex;
    justify-content: flex-end;
  }
</style>
