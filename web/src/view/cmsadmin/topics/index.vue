<template>
  <div class="cms-topics-page">
    <!-- 筛选栏 -->
    <div class="filter-bar">
      <el-input
        v-model="filters.wd"
        class="filter-wd"
        placeholder="关键词（名称/副标题/英文标识）"
        clearable
        :maxlength="MAX_WD_LENGTH"
        @keyup.enter="onSearch"
      />
      <el-select
        v-model="filters.status"
        class="filter-status"
        placeholder="状态"
        clearable
      >
        <el-option :label="statusLabel(TOPIC_STATUS.VISIBLE)" :value="TOPIC_STATUS.VISIBLE" />
        <el-option :label="statusLabel(TOPIC_STATUS.HIDDEN)" :value="TOPIC_STATUS.HIDDEN" />
      </el-select>
      <el-switch
        v-model="filters.recycle"
        class="filter-recycle"
        active-text="回收站"
        inactive-text="正常"
      />
      <el-button type="primary" @click="onSearch">查询</el-button>
      <el-button @click="onReset">重置</el-button>
    </div>

    <!-- 权限 / 未登录 / 错误状态 -->
    <el-result
      v-if="status === 'forbidden'"
      icon="warning"
      title="无权限"
      :sub-title="message || '当前账号没有 topic.read 权限，无法查看专题列表'"
    >
      <template #extra>
        <el-button type="primary" @click="load">重试</el-button>
      </template>
    </el-result>

    <el-result
      v-else-if="status === 'unauthenticated'"
      icon="error"
      title="未登录"
      :sub-title="message || '登录已过期，请重新登录'"
    />

    <el-result
      v-else-if="status === 'error'"
      icon="error"
      title="加载失败"
      :sub-title="message || '请求失败，请稍后重试'"
    >
      <template #extra>
        <el-button type="primary" @click="load">重试</el-button>
      </template>
    </el-result>

    <!-- 列表 -->
    <template v-else>
      <div class="mb-3">
        <el-button type="primary" icon="plus" @click="openCreate">新建专题</el-button>
        <ContentBatch resource="topics" :selection="selection" @saved="load" />
        <el-button type="success" icon="refresh-left" :disabled="selection.length === 0" @click="onRestore()">恢复</el-button>
        <el-button type="warning" icon="delete" :disabled="selection.length === 0" @click="onRecycle()">放入回收站</el-button>
        <el-button type="danger" icon="delete" :disabled="selection.length === 0" @click="onDelete()">物理删除</el-button>
      </div>
      <el-table
        v-loading="status === 'loading'"
        :data="rows"
        border
        stripe
        row-key="id"
        class="topics-table"
        :empty-text="status === 'empty' ? '暂无专题数据' : ''"
        @selection-change="onSelectionChange"
      >
        <el-table-column type="selection" width="46" />
        <el-table-column prop="id" label="ID" width="80" />
        <el-table-column label="封面" width="100">
          <template #default="{ row }">
            <el-image
              v-if="row.pic"
              :src="row.pic"
              fit="cover"
              class="topic-cover"
              :preview-src-list="[row.pic]"
              preview-teleported
            >
              <template #error>
                <span class="cover-fallback">无图</span>
              </template>
            </el-image>
            <span v-else class="cover-fallback">—</span>
          </template>
        </el-table-column>
        <el-table-column prop="name" label="名称" min-width="140" show-overflow-tooltip />
        <el-table-column prop="en" label="英文标识" min-width="120" show-overflow-tooltip />
        <el-table-column label="状态" width="90">
          <template #default="{ row }">
            <el-tag :type="statusTagType(row.status)" disable-transitions>
              {{ statusLabel(row.status) }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column prop="sort" label="排序" width="80" />
        <el-table-column prop="level" label="等级" width="80" />
        <el-table-column prop="hits" label="总点击" width="100" />
        <el-table-column prop="hits_day" label="今日" width="90" />
        <el-table-column prop="hits_week" label="本周" width="90" />
        <el-table-column prop="hits_month" label="本月" width="90" />
        <el-table-column prop="updated_at" label="更新时间" width="170" />
        <el-table-column label="回收" width="90">
          <template #default="{ row }">
            <el-tag v-if="row.recycled_at" type="warning" disable-transitions>已回收</el-tag>
            <el-tag v-else type="success" disable-transitions>正常</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="操作" width="180" fixed="right">
          <template #default="{ row }">
            <el-button link type="primary" icon="edit" @click="openEdit(row)">编辑</el-button>
            <el-button v-if="!row.recycled_at" link type="warning" icon="delete" @click="onRecycle([row.id])">回收</el-button>
            <el-button v-else link type="success" icon="refresh-left" @click="onRestore([row.id])">恢复</el-button>
            <el-button v-if="row.recycled_at" link type="danger" icon="delete" @click="onDelete([row.id])">删除</el-button>
          </template>
        </el-table-column>
      </el-table>

      <!-- 分页 -->
      <div class="pagination-bar">
        <el-pagination
          v-model:current-page="currentPage"
          v-model:page-size="pageSize"
          :page-sizes="[20, 50, 100]"
          :total="pagination.total"
          layout="total, sizes, prev, pager, next, jumper"
          :disabled="status === 'loading'"
          @current-change="load"
          @size-change="onPageSizeChange"
        />
      </div>
    </template>

    <el-dialog v-model="dialogVisible" :title="editingId ? '编辑专题' : '新建专题'" width="720px" destroy-on-close @closed="onDialogClosed">
      <el-form ref="formRef" :model="form" :rules="formRules" label-width="90px">
        <el-row :gutter="12">
          <el-col :span="12">
            <el-form-item label="专题名" prop="name">
              <el-input v-model="form.name" placeholder="必填" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="英文标识">
              <el-input v-model="form.en" placeholder="留空自动转写" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="副标题">
              <el-input v-model="form.sub" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="首字母">
              <el-input v-model="form.letter" maxlength="1" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="封面图">
              <el-input v-model="form.pic" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="模块范围">
              <el-input v-model="form.mid_scope" placeholder="如 动作,喜剧" clearable />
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
                <el-option label="显示" :value="1" />
                <el-option label="隐藏" :value="0" />
              </el-select>
            </el-form-item>
          </el-col>
          <el-col :span="24">
            <el-form-item label="简介">
              <el-input v-model="form.blurb" type="textarea" :rows="2" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="24">
            <el-form-item label="SEO 关键词">
              <el-input v-model="form.seo_key" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="24">
            <el-form-item label="SEO 描述">
              <el-input v-model="form.seo_des" type="textarea" :rows="2" clearable />
            </el-form-item>
          </el-col>
          <el-col :span="24">
            <el-form-item label="SEO 标题">
              <el-input v-model="form.seo_title" clearable />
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
          <ContentI18nPane v-model="translations" type="topicText" :original="original" />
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
  import { onMounted, reactive, ref } from 'vue'
  import ContentBatch from '@/components/cmsadmin/ContentBatch.vue'
  import ContentI18nPane from '@/components/cmsadmin/ContentI18nPane.vue'
  import { useContentTranslations } from '@/components/cmsadmin/useContentTranslations.js'
  import { ElMessage, ElMessageBox } from 'element-plus'
  import { fetchTopicPage, fetchTopicDetail, saveTopic, recycleTopics, restoreTopics, deleteTopics, classifyCrudError } from './api.js'
  import {
    MAX_WD_LENGTH,
    TOPIC_STATUS,
    buildQuery,
    statusLabel,
    statusTagType
  } from './listLogic.js'
  import { emptyForm, fromDetail, validateForm, buildPayload } from './formLogic.js'

  defineOptions({
    name: 'CmsTopicList'
  })

  const filters = reactive({
    wd: '',
    status: '',
    recycle: false
  })

  const currentPage = ref(1)
  const pageSize = ref(20)
  const rows = ref([])
  const pagination = reactive({
    page: 1,
    per_page: 20,
    total: 0,
    total_pages: 0
  })

  // status: idle | loading | ready | empty | forbidden | unauthenticated | error
  const status = ref('idle')
  const message = ref('')

  // load 组装查询参数 → 本地请求适配 → 归一化结果 → 驱动 加载/空/错误/权限 状态。
  const load = async () => {
    const { params, errors } = buildQuery({
      page: currentPage.value,
      perPage: pageSize.value,
      status: filters.status,
      wd: filters.wd,
      recycle: filters.recycle
    })
    if (errors.length) {
      status.value = 'error'
      message.value = errors[0].message
      return
    }

    status.value = 'loading'
    message.value = ''
    const result = await fetchTopicPage(params)
    if (!result.ok) {
      if (result.kind === 'forbidden' || result.kind === 'unauthenticated') {
        status.value = result.kind
      } else {
        status.value = 'error'
      }
      message.value = result.message || ''
      return
    }

    rows.value = result.items
    Object.assign(pagination, result.pagination)
    status.value = result.items.length === 0 ? 'empty' : 'ready'
  }

  const onSearch = () => {
    currentPage.value = 1
    load()
  }

  const onReset = () => {
    filters.wd = ''
    filters.status = ''
    filters.recycle = false
    currentPage.value = 1
    pageSize.value = 20
    load()
  }

  const onPageSizeChange = () => {
    currentPage.value = 1
    load()
  }

  const selection = ref([])
  const onSelectionChange = (rows) => {
    selection.value = rows
  }

  // ——— 新建 / 编辑表单 ———
  const dialogVisible = ref(false)
  const saving = ref(false)
  const editingId = ref(null)
  const { original, translations, resetTranslations, withTranslations } = useContentTranslations('topicText')
  const form = reactive(emptyForm())
  const formRef = ref(null)

  const formRules = {
    name: [{ required: true, message: '专题名不能为空', trigger: 'blur' }]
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
      const detail = await fetchTopicDetail(row.id)
      resetTranslations(detail.i18n)
      Object.assign(form, fromDetail(detail))
      dialogVisible.value = true
    } catch (e) {
      ElMessage.error(classifyCrudError(e).message || '加载专题详情失败')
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
      await saveTopic(editingId.value, withTranslations(buildPayload(form)))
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
    ElMessageBox.confirm(`确定将 ${target.length} 个专题放入回收站？`, '回收确认', { type: 'warning', confirmButtonText: '放入回收站', cancelButtonText: '取消' })
      .then(async () => {
        try {
          await recycleTopics(target)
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
    ElMessageBox.confirm(`确定恢复 ${target.length} 个专题？`, '恢复确认', { type: 'info', confirmButtonText: '恢复', cancelButtonText: '取消' })
      .then(async () => {
        try {
          await restoreTopics(target)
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
    ElMessageBox.confirm(`确定永久删除 ${target.length} 个专题？仅回收站内的专题可删除。`, '永久删除确认', { type: 'error', confirmButtonText: '永久删除', cancelButtonText: '取消' })
      .then(async () => {
        try {
          await deleteTopics(target)
          ElMessage.success('已删除')
          load()
        } catch (e) {
          const c = classifyCrudError(e)
          ElMessage.error(c.code === 'topic_not_in_recycle' ? '仅回收站内的专题可删除' : c.message || '删除失败')
        }
      })
      .catch(() => {})
  }

  onMounted(load)
</script>

<style scoped>
  .cms-topics-page {
    padding: 8px 0;
  }

  .filter-bar {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    margin-bottom: 16px;
  }

  .filter-wd {
    width: 260px;
  }

  .filter-status {
    width: 120px;
  }

  .filter-recycle {
    margin: 0 4px;
  }

  .topics-table {
    width: 100%;
  }

  .topic-cover {
    width: 60px;
    height: 40px;
    border-radius: 4px;
    display: block;
  }

  .cover-fallback {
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

  .pagination-bar {
    display: flex;
    justify-content: flex-end;
    margin-top: 16px;
  }
</style>
