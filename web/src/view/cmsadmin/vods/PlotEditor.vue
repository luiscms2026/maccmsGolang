<template>
  <el-button link type="primary" @click="open">分集剧情</el-button>
  <el-dialog v-model="visible" title="分集剧情" append-to-body>
    <el-card v-for="(plot, index) in plots" :key="index">
      第 {{ index + 1 }} 集
      <el-button type="danger" link @click="plots.splice(index, 1)">移除</el-button>
      <el-input v-model="plot.name" placeholder="分集标题" />
      <el-input v-model="plot.detail" type="textarea" :rows="4" placeholder="剧情正文" />
    </el-card>
    <el-button @click="plots.push({ name: '', detail: '' })">添加一集</el-button>
    <template #footer><el-button type="primary" :loading="saving" @click="save">保存剧情</el-button></template>
  </el-dialog>
</template>
<script setup>
  import { ref } from 'vue'
  import { ElMessage } from 'element-plus'
  import { adminRequest } from '@/components/cmsadmin/operations.js'
  const props = defineProps({ id: { type: Number, required: true } })
  const emit = defineEmits(['saved'])
  const visible = ref(false)
  const saving = ref(false)
  const plots = ref([])
  const open = async () => {
    try {
      const data = await adminRequest(`vods/${props.id}`)
      if (!Array.isArray(data?.plots)) throw new Error()
      plots.value = data.plots.map(({ name, detail }) => ({ name, detail }))
      visible.value = true
    } catch {
      ElMessage.error('加载分集剧情失败')
    }
  }
  const save = async () => {
    saving.value = true
    try {
      await adminRequest(`vods/${props.id}/plots`, 'put', { plots: plots.value })
      visible.value = false
      emit('saved')
    } catch {
      ElMessage.error('保存剧情失败')
    } finally {
      saving.value = false
    }
  }
</script>
