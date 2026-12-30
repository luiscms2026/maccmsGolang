<template>
  <el-button :disabled="!selection.length" @click="open">批量编辑</el-button>
  <el-dialog v-model="visible" :title="`批量编辑 ${ids.length} 条内容`" width="420px" append-to-body>
    <el-form label-width="100px" @submit.prevent="save">
      <el-form-item label="字段">
        <el-select v-model="field" @change="value = 0">
          <el-option label="状态" value="status" />
          <el-option label="推荐级别" value="level" />
          <el-option v-if="resource !== 'topics'" label="锁定" value="is_locked" />
        </el-select>
      </el-form-item>
      <el-form-item label="新值">
        <el-input-number v-if="field === 'level'" v-model="value" :min="0" :max="9" :precision="0" />
        <el-switch v-else v-model="value" :active-value="1" :inactive-value="0" :active-text="field === 'status' ? '启用' : '锁定'" />
      </el-form-item>
    </el-form>
    <template #footer>
      <el-button @click="visible = false">取消</el-button>
      <el-button type="primary" :loading="saving" @click="save">确认修改</el-button>
    </template>
  </el-dialog>
</template>

<script setup>
  import { ref } from 'vue'
  import { ElMessage } from 'element-plus'
  import service from '@/utils/request'

  const props = defineProps({ resource: { type: String, required: true }, selection: { type: Array, required: true } })
  const emit = defineEmits(['saved'])
  const ids = ref([])
  const field = ref('status')
  const value = ref(0)
  const visible = ref(false)
  const saving = ref(false)
  const open = () => {
    ids.value = props.selection.map(row => row.id)
    field.value = 'status'
    value.value = 0
    visible.value = true
  }
  const save = async () => {
    if (saving.value || !Number.isInteger(value.value)) return
    saving.value = true
    try {
      const result = await service({
        url: `/admin/${props.resource}/batch`, method: 'post',
        data: { ids: ids.value, set: { [field.value]: value.value } }
      })
      if (result?.code !== 0 || !result.data) throw new Error('batch failed')
      ElMessage.success(`已更新 ${result.data.updated} 条，跳过 ${result.data.skipped} 条`)
      visible.value = false
      emit('saved')
    } catch {
      ElMessage.error('批量修改失败，请检查权限和输入')
    } finally {
      saving.value = false
    }
  }
</script>
