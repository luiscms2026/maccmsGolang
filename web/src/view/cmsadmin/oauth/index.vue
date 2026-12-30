<template>
  <div class="gva-table-box" v-loading="busy">
    <el-alert v-if="error" :title="error" type="error" />
    <el-form v-else-if="form" label-width="120px" @submit.prevent="save">
      <p>密钥留空或保留掩码不会覆盖已保存的值。保存设置不会请求第三方。</p>
      <el-card v-for="(title, key) in providers" :key="key" :header="title" class="mb-3">
        <el-form-item label="应用 ID">
          <el-input v-model.trim="form[`${key}_client_id`]" maxlength="100" autocomplete="off" />
        </el-form-item>
        <el-form-item label="应用密钥">
          <el-input v-model="form[`${key}_client_secret`]" type="password" maxlength="200" autocomplete="new-password" />
        </el-form-item>
        <el-form-item v-if="key === 'qq' || key === 'weixin'" label="展示登录入口">
          <el-switch v-model="form[`${key}_status`]" />
        </el-form-item>
      </el-card>
      <el-button native-type="submit" type="primary" :disabled="busy">保存设置</el-button>
    </el-form>
    <el-button v-if="error" @click="load">重试</el-button>
  </div>
</template>
<script setup>
  import { ref, onMounted } from 'vue'
  import { ElMessage } from 'element-plus'
  import { adminRequest } from '@/components/cmsadmin/operations.js'
  const providers = { github: 'GitHub', gitee: 'Gitee', qq: 'QQ', weixin: '微信' }
  const form = ref(null)
  const busy = ref(false)
  const error = ref('')
  let original = {}
  const setValues = (values) => {
    original = { ...values }
    form.value = { ...values }
  }
  const load = async () => {
    busy.value = true
    try {
      setValues(await adminRequest('config/oauth'))
      error.value = ''
    } catch {
      error.value = '无法读取第三方登录设置'
    } finally {
      busy.value = false
    }
  }
  const save = async () => {
    const changes = Object.entries(form.value).filter(([key, value]) => value !== original[key])
    if (!changes.length || busy.value) return
    busy.value = true
    try {
      setValues(await adminRequest('config/oauth', 'put', Object.fromEntries(changes)))
      ElMessage.success('第三方登录设置已保存')
    } catch {
      ElMessage.error('保存失败，请检查权限与字段长度')
    } finally {
      busy.value = false
    }
  }
  onMounted(load)
</script>
