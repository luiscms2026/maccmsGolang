<template>
  <RecordTable resource="sign/milestones" :columns="columns" single-delete>
    <template #toolbar="{ reload }">
      <el-button type="primary" @click="open(null, reload)">新建里程碑</el-button>
    </template>
    <template #default="{ row, reload }">
      <el-button type="primary" link @click="open(row, reload)">编辑</el-button>
    </template>
  </RecordTable>
  <el-dialog v-model="visible" title="签到里程碑" width="480px">
    <el-form label-width="90px">
      <el-form-item label="名称"><el-input v-model="form.name" /></el-form-item>
      <el-form-item label="签到天数"><el-input-number v-model="form.days" :min="1" :precision="0" /></el-form-item>
      <el-form-item label="赠送积分"><el-input-number v-model="form.points" :min="0" :precision="0" /></el-form-item>
      <el-form-item label="图标"><el-input v-model="form.icon" /></el-form-item>
      <el-form-item label="说明"><el-input v-model="form.description" /></el-form-item>
      <el-form-item label="排序"><el-input-number v-model="form.sort" :min="0" :precision="0" /></el-form-item>
      <el-form-item label="启用"><el-switch v-model="form.status" :active-value="1" :inactive-value="0" /></el-form-item>
    </el-form>
    <template #footer><el-button :loading="saving" type="primary" @click="save">保存</el-button></template>
  </el-dialog>
</template>
<script setup>
  import { ref } from 'vue'
  import { ElMessage } from 'element-plus'
  import RecordTable from '@/components/cmsadmin/RecordTable.vue'
  import { adminRequest } from '@/components/cmsadmin/operations.js'
  const columns = { name: '名称', days: '签到天数', points: '积分', sort: '排序', status: '状态' }
  const visible = ref(false)
  const saving = ref(false)
  const form = ref({})
  let editingId, refresh
  const open = (row, reload) => {
    editingId = row?.id
    refresh = reload
    const defaults = { name: '', days: 1, points: 1, icon: '', description: '', sort: 0, status: 1 }
    form.value = Object.fromEntries(Object.entries(defaults).map(([key, value]) => [key, row?.[key] ?? value]))
    visible.value = true
  }
  const save = async () => {
    if (saving.value) return
    saving.value = true
    try {
      await adminRequest(editingId ? `sign/milestones/${editingId}` : 'sign/milestones', editingId ? 'put' : 'post', form.value)
      visible.value = false
      await refresh()
    } catch {
      ElMessage.error('保存失败，请检查权限和输入')
    } finally {
      saving.value = false
    }
  }
</script>
