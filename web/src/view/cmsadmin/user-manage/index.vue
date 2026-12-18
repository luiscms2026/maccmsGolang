<template>
  <div class="cms-user-manage" v-loading="state.phase === 'loading'">
    <el-alert
      v-if="state.phase === 'forbidden'"
      title="无权限：缺少 user.read / user.manage 权限，无法查看或操作该会员"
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
    <el-empty
      v-else-if="state.phase === 'empty'"
      description="请从会员列表选择一名会员查看详情"
    />

    <div v-if="state.phase === 'success' && state.detail">
      <div class="mb-3 flex items-center gap-2">
        <el-button type="primary" icon="edit" @click="openEdit">编辑基础资料</el-button>
        <el-button type="warning" icon="switch" @click="openStatus">改状态</el-button>
        <el-button type="success" icon="user" @click="openGroups">分配会员组与 VIP 到期</el-button>
        <el-button type="info" icon="key" @click="openPassword">重置密码</el-button>
        <el-button type="danger" icon="delete" @click="onDelete">删除</el-button>
      </div>

      <el-descriptions :column="2" border>
        <el-descriptions-item label="ID">{{ state.detail.id }}</el-descriptions-item>
        <el-descriptions-item label="账号">{{ state.detail.name ?? '—' }}</el-descriptions-item>
        <el-descriptions-item label="昵称">{{ state.detail.nick_name || '—' }}</el-descriptions-item>
        <el-descriptions-item label="QQ">{{ state.detail.qq || '—' }}</el-descriptions-item>
        <el-descriptions-item label="邮箱">{{ state.detail.email || '—' }}</el-descriptions-item>
        <el-descriptions-item label="手机">{{ state.detail.phone || '—' }}</el-descriptions-item>
        <el-descriptions-item label="状态">
          <el-tag :type="statusTagType(state.detail.status)" disable-transitions>
            {{ statusLabel(state.detail.status) }}
          </el-tag>
        </el-descriptions-item>
        <el-descriptions-item label="VIP 到期">
          {{ vipEndLabel(state.detail.vip_end_at) }}
        </el-descriptions-item>
        <el-descriptions-item label="积分">{{ state.detail.points ?? 0 }}</el-descriptions-item>
        <el-descriptions-item label="冻结积分">{{ state.detail.points_froze ?? 0 }}</el-descriptions-item>
        <el-descriptions-item label="会员组">
          {{ groupIdsLabel(state.detail.group_ids) }}
        </el-descriptions-item>
        <el-descriptions-item label="主组">
          {{ state.detail.primary_group_id || '—' }}
        </el-descriptions-item>
        <el-descriptions-item label="有效组">
          {{ groupIdsLabel(state.detail.effective_group_ids) }}
        </el-descriptions-item>
        <el-descriptions-item label="邀请码">{{ state.detail.invite_code || '—' }}</el-descriptions-item>
        <el-descriptions-item label="邀请数">{{ state.detail.invite_count ?? 0 }}</el-descriptions-item>
        <el-descriptions-item label="登录次数">{{ state.detail.login_count ?? 0 }}</el-descriptions-item>
        <el-descriptions-item label="上级">
          {{ state.detail.pid ?? 0 }} / {{ state.detail.pid_2 ?? 0 }} / {{ state.detail.pid_3 ?? 0 }}
        </el-descriptions-item>
        <el-descriptions-item label="注册时间">{{ state.detail.created_at || '—' }}</el-descriptions-item>
        <el-descriptions-item label="更新时间">{{ state.detail.updated_at || '—' }}</el-descriptions-item>
      </el-descriptions>
    </div>

    <!-- 编辑基础资料 (V25551)。
         仅可编辑详情 DTO 实际返回的字段（name/nick_name/qq/email/phone）。
         portrait/question/answer 在后台读路径为 write-only（N087 User DTO /
         v11 AdminUserService::USER_FIELDS 均不含），不在此表单出现，避免把
         '' 提交上去清空既有头像/密保。 -->
    <el-dialog v-model="editVisible" title="编辑基础资料" width="620px" destroy-on-close>
      <el-form :model="editForm" label-width="100px">
        <el-form-item label="账号名" required>
          <el-input v-model="editForm.name" maxlength="30" />
        </el-form-item>
        <el-form-item label="昵称">
          <el-input v-model="editForm.nick_name" maxlength="30" />
        </el-form-item>
        <el-form-item label="QQ">
          <el-input v-model="editForm.qq" maxlength="15" placeholder="5-15 位数字，留空清空" />
        </el-form-item>
        <el-form-item label="邮箱">
          <el-input v-model="editForm.email" maxlength="120" placeholder="留空清空" />
        </el-form-item>
        <el-form-item label="手机">
          <el-input v-model="editForm.phone" maxlength="20" placeholder="5-20 位数字，留空清空" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="editVisible = false">取消</el-button>
        <el-button type="primary" :loading="submitting" @click="submitEdit">保存</el-button>
      </template>
    </el-dialog>

    <!-- 改状态 (V25600) -->
    <el-dialog v-model="statusVisible" title="改状态" width="420px" destroy-on-close>
      <el-form :model="statusForm" label-width="80px">
        <el-form-item label="状态" required>
          <el-select v-model="statusForm.status" style="width: 100%">
            <el-option
              v-for="s in STATUS_OPTIONS"
              :key="s.value"
              :label="s.label"
              :value="s.value"
            />
          </el-select>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="statusVisible = false">取消</el-button>
        <el-button type="primary" :loading="submitting" @click="submitStatus">确定</el-button>
      </template>
    </el-dialog>

    <!-- 分配会员组与 VIP 到期 (V25759) -->
    <el-dialog v-model="groupsVisible" title="分配会员组与 VIP 到期" width="520px" destroy-on-close>
      <el-form :model="groupsForm" label-width="100px">
        <el-form-item label="会员组" required>
          <el-select
            v-model="groupsForm.group_ids"
            multiple
            filterable
            allow-create
            default-first-option
            style="width: 100%"
            placeholder="输入会员组 ID（1=游客禁分配/2=默认/3=VIP，付费组 id>2）"
          />
        </el-form-item>
        <el-form-item label="主组 ID">
          <el-input v-model="groupsForm.primary_group_id" placeholder="留空=第一个会员组" />
        </el-form-item>
        <el-form-item label="VIP 到期">
          <el-input
            v-model="groupsForm.vip_end_at"
            placeholder="如 2027-01-01 00:00:00，留空保持原值"
          />
        </el-form-item>
        <el-form-item label="清空到期">
          <el-switch v-model="groupsForm.clearVipEnd" />
        </el-form-item>
        <el-form-item v-if="hasPaidGroup(groupsForm.group_ids)">
          <el-alert
            title="已选付费组：需提供未来 VIP 到期时间，否则服务端将返回 422 user_vip_end_at_must_future"
            type="warning"
            show-icon
            :closable="false"
          />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="groupsVisible = false">取消</el-button>
        <el-button type="primary" :loading="submitting" @click="submitGroups">确定</el-button>
      </template>
    </el-dialog>

    <!-- 重置密码 (V25838) -->
    <el-dialog v-model="passwordVisible" title="重置密码" width="420px" destroy-on-close>
      <el-form :model="passwordForm" label-width="100px">
        <el-form-item label="新密码" required>
          <el-input
            v-model="passwordForm.new_password"
            type="password"
            show-password
            maxlength="72"
            placeholder="8-72 位，须同时含字母和数字"
          />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="passwordVisible = false">取消</el-button>
        <el-button type="primary" :loading="submitting" @click="submitPassword">确定</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup>
  import { computed, reactive, ref } from 'vue'
  import { useRoute } from 'vue-router'
  import { ElMessage, ElMessageBox } from 'element-plus'
  import {
    fetchUserDetail,
    updateUserProfile,
    updateUserStatus,
    updateUserGroups,
    resetUserPassword,
    deleteUsers
  } from './api.js'
  import {
    createDetailModel,
    buildProfileDraft,
    buildProfilePayload,
    buildStatusPayload,
    buildGroupsPayload,
    buildResetPasswordPayload,
    buildDeletePayload,
    parseAffectedCount,
    statusLabel,
    statusTagType,
    groupIdsLabel,
    vipEndLabel,
    hasPaidGroup,
    formatErrorTitle,
    STATUS_OPTIONS
  } from './userManageLogic.js'

  defineOptions({
    name: 'CmsUserManage'
  })

  const route = useRoute()

  const state = reactive({
    phase: 'idle',
    detail: null,
    error: null,
    memberId: null
  })

  const model = createDetailModel({ fetchDetail: fetchUserDetail, state })

  const editVisible = ref(false)
  const statusVisible = ref(false)
  const groupsVisible = ref(false)
  const passwordVisible = ref(false)
  const submitting = ref(false)

  // 仅可编辑字段（详情 DTO 实际返回的 name/nick_name/qq/email/phone）。
  const editForm = reactive({
    name: '',
    nick_name: '',
    qq: '',
    email: '',
    phone: ''
  })

  const statusForm = reactive({ status: 1 })
  const groupsForm = reactive({
    group_ids: [],
    primary_group_id: '',
    vip_end_at: '',
    clearVipEnd: false
  })
  const passwordForm = reactive({ new_password: '' })

  const errorTitle = computed(() => formatErrorTitle(state.error))

  const memberId = () => {
    const raw = route.params.id ?? route.query.id
    return raw === undefined || raw === '' ? null : raw
  }

  const reload = () => model.load(memberId())

  const fillEditForm = () => {
    Object.assign(editForm, buildProfileDraft(state.detail || {}))
  }

  const openEdit = () => {
    fillEditForm()
    editVisible.value = true
  }

  const openStatus = () => {
    statusForm.status = Number(state.detail.status ?? 1)
    statusVisible.value = true
  }

  const openGroups = () => {
    groupsForm.group_ids = Array.isArray(state.detail.group_ids)
      ? [...state.detail.group_ids]
      : []
    groupsForm.primary_group_id = state.detail.primary_group_id
      ? String(state.detail.primary_group_id)
      : ''
    groupsForm.vip_end_at = ''
    groupsForm.clearVipEnd = false
    groupsVisible.value = true
  }

  const openPassword = () => {
    passwordForm.new_password = ''
    passwordVisible.value = true
  }

  const submitEdit = async () => {
    const built = buildProfilePayload(editForm)
    if (!built.ok) {
      ElMessage.error(built.errors[0].message)
      return
    }
    submitting.value = true
    try {
      const result = await updateUserProfile(state.memberId, built.payload)
      if (!result.ok) {
        ElMessage.error(result.message)
        return
      }
      ElMessage.success('保存成功')
      editVisible.value = false
      reload()
    } finally {
      submitting.value = false
    }
  }

  const submitStatus = async () => {
    const built = buildStatusPayload(statusForm.status)
    if (!built.ok) {
      ElMessage.error(built.errors[0].message)
      return
    }
    submitting.value = true
    try {
      const result = await updateUserStatus(state.memberId, built.payload.status)
      if (!result.ok) {
        ElMessage.error(result.message)
        return
      }
      ElMessage.success('状态已更新')
      statusVisible.value = false
      reload()
    } finally {
      submitting.value = false
    }
  }

  const submitGroups = async () => {
    const built = buildGroupsPayload(groupsForm)
    if (!built.ok) {
      ElMessage.error(built.errors[0].message)
      return
    }
    submitting.value = true
    try {
      const result = await updateUserGroups(state.memberId, built.payload)
      if (!result.ok) {
        // Positive example: a paid group without a future vip_end_at returns
        // 422 user_vip_end_at_must_future — surface it verbatim.
        ElMessage.error(result.message)
        return
      }
      ElMessage.success('会员组已更新')
      groupsVisible.value = false
      reload()
    } finally {
      submitting.value = false
    }
  }

  const submitPassword = async () => {
    const built = buildResetPasswordPayload(passwordForm)
    if (!built.ok) {
      ElMessage.error(built.errors[0].message)
      return
    }
    submitting.value = true
    try {
      const result = await resetUserPassword(state.memberId, built.payload.new_password)
      if (!result.ok) {
        ElMessage.error(result.message)
        return
      }
      ElMessage.success('密码已重置')
      passwordVisible.value = false
    } finally {
      submitting.value = false
    }
  }

  const onDelete = async () => {
    const name = state.detail?.name ?? state.memberId
    try {
      await ElMessageBox.confirm(`确定删除会员「${name}」吗？此操作不可撤销。`, '提示', {
        type: 'warning',
        confirmButtonText: '删除',
        cancelButtonText: '取消'
      })
    } catch {
      return
    }
    const built = buildDeletePayload([state.memberId])
    if (!built.ok) {
      ElMessage.error(built.errors[0].message)
      return
    }
    submitting.value = true
    try {
      const result = await deleteUsers(built.payload.ids)
      if (!result.ok) {
        ElMessage.error(result.message)
        return
      }
      const deleted = parseAffectedCount(result.data)
      ElMessage.success(`已删除 ${deleted ?? 0} 个会员`)
      state.phase = 'empty'
      state.detail = null
      state.error = null
      state.memberId = null
    } finally {
      submitting.value = false
    }
  }

  // Initial load. The route wiring (/admin/users/:id) is the integrator's job;
  // this page reads the id from either the path param or the query string.
  reload()
</script>

<style scoped>
  .cms-user-manage .gva-pagination {
    margin-top: 16px;
    display: flex;
    justify-content: flex-end;
  }
</style>
