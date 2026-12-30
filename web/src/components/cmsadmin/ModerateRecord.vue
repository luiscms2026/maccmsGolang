<template>
  <el-button link type="primary" :loading="busy" @click="change">{{ row.status === 1 ? '屏蔽' : '审核通过' }}</el-button>
  <el-button v-if="resource === 'comments'" link @click="edit">编辑</el-button>
</template>

<script setup>
  import { ref } from 'vue'
  import { ElMessage, ElMessageBox } from 'element-plus'
  import { adminRequest } from './operations.js'
  const props = defineProps({ resource: { type: String, required: true }, row: { type: Object, required: true } })
  const emit = defineEmits(['changed'])
  const busy = ref(false)
  const change = async () => {
    busy.value = true
    try {
      await adminRequest(`${props.resource}/${props.row.status === 1 ? 'block' : 'audit'}`, 'post', { ids: [props.row.id] })
      emit('changed')
    } catch {
      ElMessage.error('审核操作失败')
    } finally {
      busy.value = false
    }
  }
  const edit = async () => {
    try {
      const { value } = await ElMessageBox.prompt('评论内容', '编辑评论', { inputValue: props.row.content, inputType: 'textarea' })
      await adminRequest(`comments/${props.row.id}`, 'put', { content: value })
      emit('changed')
    } catch (error) {
      if (!['cancel', 'close'].includes(error)) ElMessage.error('保存失败')
    }
  }
</script>
