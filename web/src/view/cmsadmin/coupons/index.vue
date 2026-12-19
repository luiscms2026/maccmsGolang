<template>
  <div class="cms-coupons">
    <div class="gva-table-box">
      <!-- 工具栏 -->
      <div class="gva-table-box__toolbar">
        <el-button type="primary" icon="plus" @click="openCreate">
          新建优惠券
        </el-button>
        <el-button
          type="danger"
          icon="delete"
          :disabled="selectedIds.length === 0"
          :loading="batchDeleting"
          @click="onBatchDelete"
        >
          批量删除
        </el-button>
        <el-button icon="refresh" :loading="state === VIEW_STATE.LOADING" @click="load">
          刷新
        </el-button>
      </div>

      <!-- 筛选区 -->
      <el-form inline class="cms-coupons__filters" @submit.prevent>
        <el-form-item label="状态">
          <el-select
            v-model="filters.status"
            placeholder="全部"
            clearable
            style="width: 110px"
            @change="onFilterChange"
          >
            <el-option label="启用" :value="COUPON_STATUS.ENABLED" />
            <el-option label="停用" :value="COUPON_STATUS.DISABLED" />
          </el-select>
        </el-form-item>
        <el-form-item label="场景">
          <el-select
            v-model="filters.scene"
            placeholder="全部"
            clearable
            style="width: 110px"
            @change="onFilterChange"
          >
            <el-option label="全场" :value="COUPON_SCENE.ALL" />
            <el-option label="充值" :value="COUPON_SCENE.RECHARGE" />
            <el-option label="会员" :value="COUPON_SCENE.VIP" />
          </el-select>
        </el-form-item>
        <el-form-item label="类型">
          <el-select
            v-model="filters.type"
            placeholder="全部"
            clearable
            style="width: 110px"
            @change="onFilterChange"
          >
            <el-option label="满减" :value="COUPON_TYPE.AMOUNT" />
            <el-option label="折扣" :value="COUPON_TYPE.DISCOUNT" />
          </el-select>
        </el-form-item>
        <el-form-item label="有效期">
          <el-select
            v-model="filters.validity"
            placeholder="全部"
            clearable
            style="width: 110px"
            @change="onFilterChange"
          >
            <el-option label="进行中" :value="COUPON_VALIDITY.ACTIVE" />
            <el-option label="已过期" :value="COUPON_VALIDITY.EXPIRED" />
          </el-select>
        </el-form-item>
        <el-form-item label="关键词">
          <el-input
            v-model="filters.wd"
            :maxlength="WD_MAX"
            placeholder="按券名搜索"
            clearable
            style="width: 180px"
            @keyup.enter="onSearch"
            @clear="onSearch"
          />
        </el-form-item>
        <el-form-item>
          <el-button type="primary" icon="search" @click="onSearch">查询</el-button>
          <el-button icon="refresh-left" @click="onReset">重置</el-button>
        </el-form-item>
      </el-form>

      <!-- 无权限：401 / 403 -->
      <el-result
        v-if="state === VIEW_STATE.PERMISSION"
        icon="warning"
        title="无访问权限"
        :sub-title="`当前账号无权查看优惠券（${errorCode || 'forbidden'}）`"
      />

      <!-- 出错：网络 / 服务端错误，可重试 -->
      <el-result
        v-else-if="state === VIEW_STATE.ERROR"
        icon="error"
        title="加载失败"
        :sub-title="errorMessage"
      >
        <template #extra>
          <el-button type="primary" @click="load">重试</el-button>
        </template>
      </el-result>

      <!-- 列表 + 空态 -->
      <template v-else>
        <el-table
          v-loading="state === VIEW_STATE.LOADING"
          :data="items"
          row-key="id"
          style="width: 100%"
          @selection-change="onSelectionChange"
        >
          <el-table-column type="selection" width="46" />
          <el-table-column label="ID" prop="id" width="70" />
          <el-table-column label="名称" prop="name" min-width="160" show-overflow-tooltip />
          <el-table-column label="类型" width="80">
            <template #default="scope">
              <el-tag :type="scope.row.type === COUPON_TYPE.AMOUNT ? 'primary' : 'warning'" disable-transitions>
                {{ typeLabel(scope.row.type) }}
              </el-tag>
            </template>
          </el-table-column>
          <el-table-column label="面值/折扣" prop="value" width="100" />
          <el-table-column label="满减门槛" prop="min_price" width="100" />
          <el-table-column label="场景" width="80">
            <template #default="scope">
              <el-tag :type="scope.row.scene === COUPON_SCENE.ALL ? 'info' : 'success'" disable-transitions>
                {{ sceneLabel(scope.row.scene) }}
              </el-tag>
            </template>
          </el-table-column>
          <el-table-column label="适用目标" min-width="120">
            <template #default="scope">
              <span :title="targetSummary(scope.row.target)">{{ targetSummary(scope.row.target) }}</span>
            </template>
          </el-table-column>
          <el-table-column label="总量" prop="total" width="80" />
          <el-table-column label="已领" prop="received" width="70" />
          <el-table-column label="已用" prop="used" width="70" />
          <el-table-column label="每人限领" prop="per_user" width="88" />
          <el-table-column label="开始时间" prop="start_at" min-width="150" show-overflow-tooltip>
            <template #default="scope">{{ scope.row.start_at || '不限' }}</template>
          </el-table-column>
          <el-table-column label="结束时间" prop="end_at" min-width="150" show-overflow-tooltip>
            <template #default="scope">{{ scope.row.end_at || '不限' }}</template>
          </el-table-column>
          <el-table-column label="状态" width="76">
            <template #default="scope">
              <el-tag :type="statusTagType(scope.row.status)" disable-transitions>
                {{ statusLabel(scope.row.status) }}
              </el-tag>
            </template>
          </el-table-column>
          <el-table-column label="创建时间" prop="created_at" min-width="150" show-overflow-tooltip />
          <el-table-column label="操作" width="140" fixed="right">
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
            <el-empty v-if="state !== VIEW_STATE.LOADING" description="暂无优惠券数据" />
          </template>
        </el-table>

        <!-- 分页：READY 与 EMPTY 都渲染，避免「删空最后一页/翻到越界页」时分页器
             消失而无法回第 1 页（P2 修复）。 -->
        <div v-if="state !== VIEW_STATE.LOADING" class="gva-pagination">
          <el-pagination
            layout="total, sizes, prev, pager, next, jumper"
            :current-page="page"
            :page-size="perPage"
            :page-sizes="[10, 20, 50, 100]"
            :total="total"
            @current-change="handleCurrentChange"
            @size-change="handleSizeChange"
          />
        </div>
      </template>
    </div>

    <!-- 新建 / 编辑表单对话框 -->
    <el-dialog
      v-model="dialog.visible"
      :title="dialog.mode === 'create' ? '新建优惠券' : '编辑优惠券'"
      width="560px"
      :close-on-click-modal="false"
      @closed="onDialogClosed"
    >
      <el-form ref="formRef" :model="form" :rules="formRules" label-width="90px">
        <el-form-item label="名称" prop="name">
          <el-input
            v-model="form.name"
            :maxlength="NAME_MAX"
            show-word-limit
            placeholder="请输入优惠券名称（必填）"
          />
        </el-form-item>
        <el-form-item label="类型" prop="type">
          <el-select v-model="form.type" placeholder="请选择类型" style="width: 100%">
            <el-option label="满减" :value="COUPON_TYPE.AMOUNT" />
            <el-option label="折扣" :value="COUPON_TYPE.DISCOUNT" />
          </el-select>
        </el-form-item>
        <el-form-item :label="form.type === COUPON_TYPE.DISCOUNT ? '折扣比例' : '面值金额'" prop="value">
          <el-input
            v-model="form.value"
            :placeholder="form.type === COUPON_TYPE.DISCOUNT ? '0 < 比例 < 1，如 0.9' : '金额，如 10.00'"
          />
        </el-form-item>
        <el-form-item label="满减门槛" prop="min_price">
          <el-input v-model="form.min_price" placeholder="0 或留空（默认 0.00）" />
        </el-form-item>
        <el-form-item label="场景" prop="scene">
          <el-select v-model="form.scene" style="width: 100%">
            <el-option label="全场" :value="COUPON_SCENE.ALL" />
            <el-option label="充值" :value="COUPON_SCENE.RECHARGE" />
            <el-option label="会员" :value="COUPON_SCENE.VIP" />
          </el-select>
        </el-form-item>
        <el-form-item label="适用目标" prop="target">
          <el-input
            v-model="form.target"
            type="textarea"
            :rows="3"
            :placeholder="targetPlaceholder"
          />
          <div class="cms-coupons__hint">{{ targetHint }}</div>
        </el-form-item>
        <el-form-item label="发行总量" prop="total">
          <el-input-number
            v-model="form.total"
            :min="0"
            :step="1"
            step-strictly
            controls-position="right"
            style="width: 100%"
          />
          <div class="cms-coupons__hint">0 表示不限量</div>
        </el-form-item>
        <el-form-item label="开始时间" prop="start_at">
          <el-date-picker
            v-model="form.start_at"
            type="datetime"
            value-format="YYYY-MM-DD HH:mm:ss"
            placeholder="留空表示不限"
            style="width: 100%"
          />
        </el-form-item>
        <el-form-item label="结束时间" prop="end_at">
          <el-date-picker
            v-model="form.end_at"
            type="datetime"
            value-format="YYYY-MM-DD HH:mm:ss"
            placeholder="留空表示不限"
            style="width: 100%"
          />
        </el-form-item>
        <el-form-item label="状态" prop="status">
          <el-switch
            v-model="form.status"
            :active-value="COUPON_STATUS.ENABLED"
            :inactive-value="COUPON_STATUS.DISABLED"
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
    fetchCouponList,
    createCoupon,
    updateCoupon,
    deleteCoupon,
    deleteManyCoupons
  } from './api.js'
  import {
    NAME_MAX,
    WD_MAX,
    COUPON_TYPE,
    COUPON_SCENE,
    COUPON_STATUS,
    COUPON_VALIDITY,
    VIEW_STATE,
    buildCouponPayload,
    buildDeleteManyPayload,
    validateCouponField,
    targetToText,
    statusLabel,
    statusTagType,
    typeLabel,
    sceneLabel,
    targetSummary,
    deriveViewState
  } from './couponsLogic.js'

  defineOptions({
    name: 'CmsCouponList'
  })

  // ---- 列表状态 ----
  const page = ref(1)
  const perPage = ref(20)
  const total = ref(0)
  const items = ref([])

  const loading = ref(true)
  const failed = ref(false)
  const errorKind = ref('')
  const errorMessage = ref('')
  const errorCode = ref('')

  const filters = reactive({
    status: '',
    scene: '',
    type: '',
    validity: '',
    wd: ''
  })

  const selectedIds = ref([])
  const batchDeleting = ref(false)

  const state = computed(() =>
    deriveViewState({
      loading: loading.value,
      ok: !failed.value,
      kind: errorKind.value,
      items: items.value
    })
  )

  const load = async () => {
    loading.value = true
    failed.value = false
    errorKind.value = ''
    errorMessage.value = ''
    errorCode.value = ''
    const res = await fetchCouponList({
      page: page.value,
      perPage: perPage.value,
      status: filters.status,
      scene: filters.scene,
      type: filters.type,
      validity: filters.validity,
      wd: filters.wd
    })
    loading.value = false

    if (res.ok) {
      items.value = res.items
      total.value = res.total
      page.value = res.page
      perPage.value = res.perPage
      selectedIds.value = []
      return
    }

    failed.value = true
    errorKind.value = res.kind
    errorMessage.value = res.message || '加载失败'
    errorCode.value = res.code || ''
  }

  const onSearch = () => {
    page.value = 1
    load()
  }

  const onFilterChange = () => onSearch()

  const onReset = () => {
    filters.status = ''
    filters.scene = ''
    filters.type = ''
    filters.validity = ''
    filters.wd = ''
    onSearch()
  }

  const handleCurrentChange = (val) => {
    page.value = val
    load()
  }

  const handleSizeChange = (val) => {
    perPage.value = val
    page.value = 1
    load()
  }

  const onSelectionChange = (rows) => {
    selectedIds.value = rows.map((r) => r.id)
  }

  // ---- 表单对话框 ----
  const formRef = ref(null)
  const dialog = reactive({
    visible: false,
    mode: 'create', // create | edit
    saving: false,
    id: null
  })

  const emptyForm = () => ({
    name: '',
    type: COUPON_TYPE.AMOUNT,
    value: '',
    min_price: '0.00',
    scene: COUPON_SCENE.ALL,
    target: '',
    total: 0,
    start_at: '',
    end_at: '',
    status: COUPON_STATUS.ENABLED
  })
  const form = reactive(emptyForm())

  const targetPlaceholder = computed(() => {
    switch (form.scene) {
      case COUPON_SCENE.VIP:
        return '如 {"groups":[3,4],"longs":["month"]}'
      case COUPON_SCENE.RECHARGE:
        return '如 ["alipay","wechat"]'
      default:
        return '留空表示不限制；或填 null / 数组 / 对象'
    }
  })

  const targetHint = computed(() => {
    switch (form.scene) {
      case COUPON_SCENE.VIP:
        return '会员场景：{groups:[≥3 整数], longs:[day/week/month/year]}'
      case COUPON_SCENE.RECHARGE:
        return '充值场景：支付渠道 JSON 数组'
      default:
        return '全场场景：留空或 null / 数组 / 对象（不接受标量）'
    }
  })

  // 复用 couponsLogic 的逐字段校验，规则描述符不在此重复（服务端仍为最终裁决）。
  const fieldValidator = (field) => (_rule, value, callback) => {
    const res = validateCouponField(field, value, { ...form })
    res.ok ? callback() : callback(new Error(res.message))
  }

  const formRules = {
    name: [{ validator: fieldValidator('name'), trigger: 'blur' }],
    type: [{ validator: fieldValidator('type'), trigger: 'change' }],
    value: [{ validator: fieldValidator('value'), trigger: 'blur' }],
    min_price: [{ validator: fieldValidator('min_price'), trigger: 'blur' }],
    scene: [{ validator: fieldValidator('scene'), trigger: 'change' }],
    target: [{ validator: fieldValidator('target'), trigger: 'blur' }],
    total: [{ validator: fieldValidator('total'), trigger: 'change' }],
    start_at: [{ validator: fieldValidator('start_at'), trigger: 'change' }],
    end_at: [{ validator: fieldValidator('end_at'), trigger: 'change' }],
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
      type: row.type,
      value: row.value,
      min_price: row.min_price,
      scene: row.scene,
      target: targetToText(row.target),
      total: row.total,
      start_at: row.start_at || '',
      end_at: row.end_at || '',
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
    const { ok, payload, errors } = buildCouponPayload({ ...form })
    if (!ok) {
      ElMessage.error(errors[0].message)
      return
    }
    dialog.saving = true
    try {
      const res =
        dialog.mode === 'create'
          ? await createCoupon({ payload })
          : await updateCoupon({ id: dialog.id, payload })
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
        `确定删除优惠券「${row.name}」吗？删除后不可恢复。`,
        '删除确认',
        { type: 'warning', confirmButtonText: '删除', cancelButtonText: '取消' }
      )
    } catch {
      return
    }
    const res = await deleteCoupon({ id: row.id })
    if (!res.ok) {
      ElMessage.error(res.message || '删除失败')
      return
    }
    ElMessage.success('删除成功')
    load()
  }

  const onBatchDelete = async () => {
    const { ok, ids, message } = buildDeleteManyPayload(selectedIds.value)
    if (!ok) {
      ElMessage.warning(message)
      return
    }
    try {
      await ElMessageBox.confirm(
        `确定删除选中的 ${ids.length} 张优惠券吗？已被领取记录引用的将自动跳过。`,
        '批量删除确认',
        { type: 'warning', confirmButtonText: '删除', cancelButtonText: '取消' }
      )
    } catch {
      return
    }
    batchDeleting.value = true
    try {
      const res = await deleteManyCoupons({ ids })
      if (!res.ok) {
        ElMessage.error(res.message || '批量删除失败')
        return
      }
      ElMessage.success(`已删除 ${res.deleted} 张优惠券`)
      load()
    } finally {
      batchDeleting.value = false
    }
  }

  onMounted(load)
</script>

<style scoped>
  .cms-coupons .gva-table-box__toolbar {
    margin-bottom: 12px;
    display: flex;
    gap: 8px;
  }
  .cms-coupons .cms-coupons__filters {
    margin-bottom: 12px;
  }
  .cms-coupons .cms-coupons__hint {
    font-size: 12px;
    color: #909399;
    line-height: 1.4;
    width: 100%;
  }
  .cms-coupons .gva-pagination {
    margin-top: 16px;
    display: flex;
    justify-content: flex-end;
  }
</style>
