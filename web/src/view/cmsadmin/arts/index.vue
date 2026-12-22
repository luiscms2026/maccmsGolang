<template>
  <div>
    <div class="gva-search-box">
      <el-form :inline="true" :model="searchInfo" label-width="auto">
        <el-form-item label="关键词">
          <el-input v-model="searchInfo.wd" clearable placeholder="标题/副标题/作者" @keyup.enter="onSubmit" />
        </el-form-item>
        <el-form-item label="分类ID">
          <el-input-number v-model="searchInfo.typeId" :min="1" :controls="false" placeholder="分类ID" />
        </el-form-item>
        <el-form-item label="等级">
          <el-select v-model="searchInfo.level" clearable placeholder="全部">
            <el-option v-for="n in 10" :key="n - 1" :label="String(n - 1)" :value="n - 1" />
          </el-select>
        </el-form-item>
        <el-form-item label="状态">
          <el-select v-model="searchInfo.status" clearable placeholder="全部">
            <el-option label="启用" :value="1" />
            <el-option label="禁用" :value="0" />
          </el-select>
        </el-form-item>
        <el-form-item label="锁定">
          <el-select v-model="searchInfo.isLocked" clearable placeholder="全部">
            <el-option label="已锁定" :value="1" />
            <el-option label="未锁定" :value="0" />
          </el-select>
        </el-form-item>
        <el-form-item label="需积分">
          <el-select v-model="searchInfo.hasPoints" clearable placeholder="全部">
            <el-option label="是" :value="1" />
            <el-option label="否" :value="0" />
          </el-select>
        </el-form-item>
        <el-form-item label="图片">
          <el-select v-model="searchInfo.pic" clearable placeholder="全部">
            <el-option label="无图片" value="empty" />
            <el-option label="外链图片" value="external" />
            <el-option label="同步失败" value="sync_failed" />
          </el-select>
        </el-form-item>
        <el-form-item label="排序">
          <el-select v-model="searchInfo.order" placeholder="排序">
            <el-option v-for="o in ORDER_VALUES" :key="o" :label="orderLabel(o)" :value="o" />
          </el-select>
        </el-form-item>
        <el-form-item label="重复">
          <el-checkbox v-model="searchInfo.repeat">只看重名</el-checkbox>
        </el-form-item>
        <el-form-item label="回收站">
          <el-checkbox v-model="searchInfo.recycle">已回收</el-checkbox>
        </el-form-item>
        <el-form-item>
          <el-button type="primary" icon="search" @click="onSubmit">查询</el-button>
          <el-button icon="refresh" @click="onReset">重置</el-button>
        </el-form-item>
      </el-form>
    </div>

    <div class="gva-table-box" v-loading="loading">
      <el-alert v-if="viewState === 'permission'" title="没有文章列表的访问权限（art.read）" type="warning" :closable="false" show-icon />
      <el-alert v-else-if="viewState === 'auth'" title="未登录或登录已失效" type="warning" :closable="false" show-icon />
      <el-alert v-else-if="viewState === 'error'" :title="errorMessage || '文章列表加载失败'" type="error" :closable="false" show-icon>
        <template #default>
          <el-button link type="primary" @click="fetchList">重试</el-button>
        </template>
      </el-alert>

      <el-empty v-else-if="viewState === 'empty'" description="暂无文章数据" />

      <template v-else>
        <div class="mb-3">
          <el-button type="primary" icon="plus" @click="openCreate">新建文章</el-button>
          <el-button type="success" icon="refresh-left" :disabled="selection.length === 0" @click="onRestore()">恢复</el-button>
          <el-button type="warning" icon="delete" :disabled="selection.length === 0" @click="onRecycle()">放入回收站</el-button>
          <el-button type="danger" icon="delete" :disabled="selection.length === 0" @click="onDelete()">物理删除</el-button>
        </div>

        <el-table :data="items" style="width: 100%" tooltip-effect="dark" row-key="id" @selection-change="onSelectionChange">
          <el-table-column type="selection" width="46" />
          <el-table-column align="left" label="ID" prop="id" width="70" />
          <el-table-column align="left" label="标题" min-width="200" show-overflow-tooltip>
            <template #default="scope">
              <div>{{ scope.row.name }}</div>
              <div v-if="scope.row.sub" class="art-sub">{{ scope.row.sub }}</div>
            </template>
          </el-table-column>
          <el-table-column align="left" label="分类" prop="type_id" width="70" />
          <el-table-column align="left" label="作者" prop="author" min-width="100" show-overflow-tooltip />
          <el-table-column align="left" label="状态" width="80">
            <template #default="scope">
              <el-tag v-if="scope.row.recycled_at" type="info">已回收</el-tag>
              <el-tag v-else :type="scope.row.status ? 'success' : 'danger'">{{ scope.row.status ? '启用' : '禁用' }}</el-tag>
            </template>
          </el-table-column>
          <el-table-column align="left" label="锁定" width="80">
            <template #default="scope">
              <el-tag v-if="scope.row.is_locked" type="warning">已锁定</el-tag>
              <span v-else>-</span>
            </template>
          </el-table-column>
          <el-table-column align="left" label="等级" prop="level" width="70" />
          <el-table-column align="left" label="页数" prop="page_count" width="70" />
          <el-table-column align="left" label="点击" prop="hits" width="90" />
          <el-table-column align="left" label="评分" prop="score" width="80" />
          <el-table-column align="left" label="更新时间" width="170">
            <template #default="scope">{{ formatDate(scope.row.updated_at) }}</template>
          </el-table-column>
          <el-table-column align="left" label="操作" width="180" fixed="right">
            <template #default="scope">
              <el-button link type="primary" icon="edit" @click="openEdit(scope.row)">编辑</el-button>
              <el-button v-if="!scope.row.recycled_at" link type="warning" icon="delete" @click="onRecycle([scope.row.id])">回收</el-button>
              <el-button v-else link type="success" icon="refresh-left" @click="onRestore([scope.row.id])">恢复</el-button>
              <el-button v-if="scope.row.recycled_at" link type="danger" icon="delete" @click="onDelete([scope.row.id])">删除</el-button>
            </template>
          </el-table-column>
        </el-table>

        <div class="gva-pagination">
          <el-pagination
            :current-page="page"
            :page-size="pageSize"
            :page-sizes="[10, 20, 50, 100]"
            :total="total"
            layout="total, sizes, prev, pager, next, jumper"
            @current-change="handleCurrentChange"
            @size-change="handleSizeChange"
          />
        </div>
      </template>
    </div>

    <el-dialog v-model="dialogVisible" :title="editingId ? '编辑文章' : '新建文章'" width="760px" destroy-on-close @closed="onDialogClosed">
      <el-form ref="formRef" :model="form" :rules="formRules" label-width="90px">
        <el-row :gutter="12">
          <el-col :span="12">
            <el-form-item label="分类 ID" prop="type_id">
              <el-input v-model="form.type_id" placeholder="必填" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="分组 ID">
              <el-input v-model="form.group_id" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="标题" prop="name">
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
            <el-form-item label="来源">
              <el-input v-model="form.source_name" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="封面图">
              <el-input v-model="form.pic" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="缩略图">
              <el-input v-model="form.pic_thumb" clearable />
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
          <el-col :span="12">
            <el-form-item label="密码">
              <el-input v-model="form.pwd" maxlength="10" show-word-limit placeholder="留空无密码墙" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="密码链接">
              <el-input v-model="form.pwd_url" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="整篇积分">
              <el-input-number v-model="form.points" :min="0" :max="65535" />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="按页积分">
              <el-input-number v-model="form.points_detail" :min="0" :max="65535" />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="字母">
              <el-input v-model="form.letter" maxlength="1" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="颜色">
              <el-input v-model="form.color" maxlength="6" placeholder="RRGGBB" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="模板">
              <el-input v-model="form.tpl" maxlength="30" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="跳转链接">
              <el-input v-model="form.jump_url" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="幻灯图">
              <el-input v-model="form.pic_slide" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="24">
            <el-form-item label="备注">
              <el-input v-model="form.remarks" type="textarea" :rows="2" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="24">
            <el-form-item label="截图集 (JSON)">
              <el-input v-model="form.pic_screenshot" type="textarea" :rows="2" placeholder='["/upload/x.jpg", "/upload/y.jpg"]' clearable />
            </el-form-item>
          </el-col>
          <el-col :span="24">
            <el-form-item label="关联内容 (JSON)">
              <el-input v-model="form.relations" type="textarea" :rows="2" placeholder='[{"dst_mid": 2, "dst_id": 3}]' clearable />
            </el-form-item>
          </el-col>
          <el-col :span="24">
            <el-form-item label="简介">
              <el-input v-model="form.blurb" type="textarea" :rows="2" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="24">
            <el-form-item label="标签">
              <el-select v-model="form.tags" multiple filterable allow-create default-first-option placeholder="回车创建标签" style="width: 100%">
                <el-option v-for="t in form.tags" :key="t" :label="t" :value="t" />
              </el-select>
            </el-form-item>
          </el-col>
          <el-col :span="24">
            <el-form-item label="扩展分类">
              <el-select v-model="form.classes" multiple filterable allow-create default-first-option placeholder="回车创建分类" style="width: 100%">
                <el-option v-for="c in form.classes" :key="c" :label="c" :value="c" />
              </el-select>
            </el-form-item>
          </el-col>
        </el-row>

        <el-divider content-position="left">正文分页</el-divider>
        <div v-for="(p, i) in form.pages" :key="i" class="page-row">
          <el-row :gutter="8">
            <el-col :span="8">
              <el-input v-model="p.title" placeholder="分页标题" />
            </el-col>
            <el-col :span="8">
              <el-input v-model="p.note" placeholder="编者按" />
            </el-col>
            <el-col :span="6">
              <el-button v-if="form.pages.length > 1" link type="danger" icon="delete" @click="form.pages.splice(i, 1)">删除</el-button>
            </el-col>
          </el-row>
          <el-input v-model="p.content" type="textarea" :rows="3" placeholder="正文内容" class="mt-2" />
        </div>
        <el-button link type="primary" icon="plus" @click="form.pages.push({ title: '', note: '', content: '' })">添加分页</el-button>
        <el-form-item label="译文 (i18n)">
          <el-input v-model="i18nText" type="textarea" :rows="4" placeholder='{"en": {"name": "Article", "tag": "news", "class": "world"}}' />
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
  import { computed, reactive, ref, onMounted } from 'vue'
  import { ElMessage, ElMessageBox } from 'element-plus'
  import { formatDate } from '@/utils/format'
  import {
    ORDER_VALUES,
    DEFAULT_ORDER,
    DEFAULT_PER_PAGE,
    CHECK_STATE,
    SEO_AI_STATUS,
    buildQuery,
    normalizePage,
    classifyError,
    classifyState
  } from './listLogic.js'
  import { getArtList } from './request.js'
  import { fetchArtDetail, saveArt, recycleArts, restoreArts, deleteArts, classifyError as classifyCrudError } from './api.js'
  import { emptyForm, fromDetail, validateForm, buildPayload } from './formLogic.js'

  defineOptions({
    name: 'CmsAdminArtsList'
  })

  const CHECK_STATE_LABEL = {
    [CHECK_STATE.UNCHECKED]: '未审核',
    [CHECK_STATE.OK]: '通过',
    [CHECK_STATE.FAILING]: '失败中',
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
  const SEO_AI_LABEL = {
    [SEO_AI_STATUS.NONE]: '无',
    [SEO_AI_STATUS.OPTIMIZED]: '已优化',
    [SEO_AI_STATUS.FALLBACK]: '降级'
  }
  const ORDER_LABEL = {
    updated_at: '更新时间',
    id: 'ID',
    hits: '总点击',
    hits_day: '今日点击',
    hits_week: '本周点击',
    hits_month: '本月点击'
  }

  const searchInfo = reactive({
    wd: '',
    typeId: null,
    level: null,
    status: '',
    isLocked: '',
    hasPoints: '',
    check: null,
    pic: '',
    order: DEFAULT_ORDER,
    repeat: false,
    recycle: false
  })

  const page = ref(1)
  const pageSize = ref(DEFAULT_PER_PAGE)
  const total = ref(0)
  const items = ref(null)
  const loading = ref(false)
  const errorKind = ref(null)
  const errorMessage = ref('')
  const selection = ref([])

  const viewState = computed(() =>
    classifyState({ loading: loading.value, errorKind: errorKind.value, items: items.value })
  )

  const orderLabel = (o) => ORDER_LABEL[o] || o
  const checkStateTag = (v) => CHECK_STATE_TAG[v] ?? 'info'

  const onSelectionChange = (rows) => {
    selection.value = rows
  }

  const fetchList = async () => {
    const { params, errors } = buildQuery({
      page: page.value,
      perPage: pageSize.value,
      order: searchInfo.order,
      repeat: searchInfo.repeat,
      recycle: searchInfo.recycle,
      typeId: searchInfo.typeId,
      level: searchInfo.level,
      status: searchInfo.status,
      isLocked: searchInfo.isLocked,
      hasPoints: searchInfo.hasPoints,
      check: searchInfo.check,
      pic: searchInfo.pic,
      wd: searchInfo.wd
    })
    if (errors.length) {
      ElMessage.error(errors[0].message)
      return
    }
    loading.value = true
    errorKind.value = null
    errorMessage.value = ''
    try {
      const res = await getArtList(params)
      if (res && res.code === 0) {
        const p = normalizePage(res.data)
        items.value = p.items
        total.value = p.total
        page.value = p.page
        pageSize.value = p.perPage
      } else {
        errorKind.value = 'error'
        errorMessage.value = res?.msg || '文章列表加载失败'
      }
    } catch (e) {
      const c = classifyError(e)
      errorKind.value = c.kind === 'permission' ? 'permission' : c.kind === 'auth' ? 'auth' : 'error'
      errorMessage.value = c.message
    } finally {
      loading.value = false
    }
  }

  const onSubmit = () => {
    page.value = 1
    fetchList()
  }

  const onReset = () => {
    Object.assign(searchInfo, {
      wd: '',
      typeId: null,
      level: null,
      status: '',
      isLocked: '',
      hasPoints: '',
      check: null,
      pic: '',
      order: DEFAULT_ORDER,
      repeat: false,
      recycle: false
    })
    page.value = 1
    pageSize.value = DEFAULT_PER_PAGE
    fetchList()
  }

  const handleCurrentChange = (val) => {
    page.value = val
    fetchList()
  }

  const handleSizeChange = (val) => {
    pageSize.value = val
    page.value = 1
    fetchList()
  }

  // ——— 新建 / 编辑表单 ———

  const dialogVisible = ref(false)
  const saving = ref(false)
  const editingId = ref(null)
  const form = reactive(emptyForm())
  const formRef = ref(null)
  const i18nText = ref('{}')

  const formRules = {
    name: [{ required: true, message: '标题不能为空', trigger: 'blur' }],
    type_id: [{ required: true, message: '必须选择分类', trigger: 'blur' }]
  }

  const openCreate = () => {
    editingId.value = null
    Object.assign(form, emptyForm())
    i18nText.value = '{}'
    dialogVisible.value = true
  }

  const openEdit = async (row) => {
    editingId.value = row.id
    Object.assign(form, emptyForm())
    try {
      const detail = await fetchArtDetail(row.id)
      Object.assign(form, fromDetail(detail))
      i18nText.value = JSON.stringify(form.i18n || {}, null, 2)
      dialogVisible.value = true
    } catch (e) {
      const c = classifyCrudError(e)
      ElMessage.error(c.message || '加载文章详情失败')
    }
  }

  const onDialogClosed = () => {
    editingId.value = null
    Object.assign(form, emptyForm())
    i18nText.value = '{}'
    formRef.value?.clearValidate()
  }

  const onSubmitForm = async () => {
    const isCreate = !editingId.value
    let i18n = {}
    const rawI18n = i18nText.value.trim()
    if (rawI18n !== '' && rawI18n !== '{}') {
      try {
        const parsed = JSON.parse(rawI18n)
        if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
          i18n = parsed
        } else {
          ElMessage.error('译文 (i18n) 必须是 JSON 对象')
          return
        }
      } catch {
        ElMessage.error('译文 (i18n) 不是合法 JSON')
        return
      }
    }
    form.i18n = i18n
    const check = validateForm(form, { isCreate })
    if (!check.ok) {
      ElMessage.error(check.errors[0].message)
      return
    }
    saving.value = true
    try {
      const payload = buildPayload(form)
      await saveArt(editingId.value, payload)
      ElMessage.success('保存成功')
      dialogVisible.value = false
      fetchList()
    } catch (e) {
      const c = classifyCrudError(e)
      ElMessage.error(c.message || '保存失败')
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
    ElMessageBox.confirm(`确定将 ${target.length} 篇文章放入回收站？`, '回收确认', { type: 'warning', confirmButtonText: '放入回收站', cancelButtonText: '取消' })
      .then(async () => {
        try {
          await recycleArts(target)
          ElMessage.success('已放入回收站')
          fetchList()
        } catch (e) {
          ElMessage.error(classifyCrudError(e).message || '回收失败')
        }
      })
      .catch(() => {})
  }

  const onRestore = (ids) => {
    const target = collectIds(ids)
    if (!target.length) return
    ElMessageBox.confirm(`确定恢复 ${target.length} 篇文章？`, '恢复确认', { type: 'info', confirmButtonText: '恢复', cancelButtonText: '取消' })
      .then(async () => {
        try {
          await restoreArts(target)
          ElMessage.success('已恢复')
          fetchList()
        } catch (e) {
          ElMessage.error(classifyCrudError(e).message || '恢复失败')
        }
      })
      .catch(() => {})
  }

  const onDelete = (ids) => {
    const target = collectIds(ids)
    if (!target.length) return
    ElMessageBox.confirm(`确定永久删除 ${target.length} 篇文章？仅回收站内的文章可删除。`, '永久删除确认', { type: 'error', confirmButtonText: '永久删除', cancelButtonText: '取消' })
      .then(async () => {
        try {
          await deleteArts(target)
          ElMessage.success('已删除')
          fetchList()
        } catch (e) {
          const c = classifyCrudError(e)
          ElMessage.error(c.code === 'art_not_in_recycle' ? '仅回收站内的文章可删除' : c.message || '删除失败')
        }
      })
      .catch(() => {})
  }

  onMounted(() => {
    fetchList()
  })
</script>

<style scoped>
  .art-sub {
    font-size: 12px;
    color: var(--el-text-color-secondary);
  }
  .page-row {
    margin-bottom: 12px;
    padding: 8px;
    border: 1px solid var(--el-border-color);
    border-radius: 4px;
  }
  .mt-2 {
    margin-top: 8px;
  }
</style>
