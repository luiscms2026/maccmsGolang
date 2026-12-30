<template>
  <div class="gva-table-box">
    <div class="gva-btn-list">
      <el-radio-group v-model="mode" @change="reset">
        <el-radio-button value="invites">邀请统计</el-radio-button>
        <el-radio-button value="oauth-bindings">OAuth 绑定</el-radio-button>
      </el-radio-group>
      <el-input v-model.trim="keyword" placeholder="会员账号" style="width: 220px" clearable @keyup.enter="search" />
      <el-button @click="search">查询</el-button>
      <el-button v-if="parent" @click="reset">返回邀请人列表</el-button>
      <el-popconfirm v-if="mode === 'invites' && !parent" title="为全部缺少邀请码的会员生成邀请码？" @confirm="generate">
        <template #reference><el-button :loading="generating">补齐邀请码</el-button></template>
      </el-popconfirm>
    </div>
    <el-alert v-if="error" type="error" :title="error" />
    <template v-else>
      <div v-if="parent">
        会员 #{{ parent }} 的下级会员
        <el-select v-model="level" style="width: 230px" @change="search">
          <el-option label="全部层级" :value="0" />
          <el-option v-for="(key, index) in ['pid', 'pid_2', 'pid_3']" :key="key" :value="index + 1" :label="`${index + 1}级：${summary[key + '_count']} 人，${summary[key + '_points']} 积分`" />
        </el-select>
      </div>
      <p v-else-if="mode === 'invites'">邀请人 {{ summary.total_invite_users }} 人，累计邀请 {{ summary.total_invite_count }} 人</p>
      <el-table v-loading="loading" :data="rows" row-key="id">
        <el-table-column label="会员 ID" :prop="mode === 'invites' ? 'id' : 'uid'" />
        <el-table-column prop="name" label="会员账号" />
        <el-table-column v-if="mode === 'oauth-bindings'" prop="provider" label="绑定平台" />
        <el-table-column v-else-if="parent" prop="level" label="层级" />
        <template v-else>
          <el-table-column prop="invite_code" label="邀请码" />
          <el-table-column prop="invite_count" label="邀请人数" />
          <el-table-column label="操作">
            <template #default="{ row }"><el-button link type="primary" @click="open(row.id)">下级与分佣</el-button></template>
          </el-table-column>
        </template>
        <el-table-column prop="created_at" label="创建时间" />
      </el-table>
      <el-pagination v-model:current-page="page" :page-size="20" :total="total" layout="total, prev, pager, next" @current-change="load" />
    </template>
  </div>
</template>
<script setup>
  import { onMounted, ref } from 'vue'
  import { ElMessage } from 'element-plus'
  import { adminRequest } from '@/components/cmsadmin/operations.js'
  const mode = ref('invites')
  const keyword = ref('')
  const parent = ref(0)
  const level = ref(0)
  const loading = ref(false)
  const generating = ref(false)
  const rows = ref([])
  const summary = ref({})
  const page = ref(1)
  const total = ref(0)
  const error = ref('')
  let sequence = 0
  const load = async () => {
    const current = ++sequence
    loading.value = true
    error.value = ''
    try {
      const resource = parent.value ? `${parent.value}/reward` : mode.value
      const params = { page: page.value, per_page: 20, wd: keyword.value }
      if (level.value) params.level = level.value
      const data = await adminRequest(`users/${resource}`, 'get', undefined, params)
      if (sequence !== current) return
      rows.value = data.items
      total.value = data.pagination.total
      summary.value = data.summary || {}
    } catch {
      if (sequence === current) error.value = '无法读取会员记录'
    } finally {
      if (sequence === current) loading.value = false
    }
  }
  const search = () => {
    page.value = 1
    load()
  }
  const open = (id) => {
    parent.value = id
    level.value = 0
    keyword.value = ''
    search()
  }
  const reset = () => open(0)
  const generate = async () => {
    generating.value = true
    try {
      const result = await adminRequest('users/invite-codes', 'post')
      ElMessage.success(`已处理 ${result.generated} 个会员`)
      await load()
    } catch {
      ElMessage.error('生成邀请码失败')
    } finally {
      generating.value = false
    }
  }
  onMounted(load)
</script>
