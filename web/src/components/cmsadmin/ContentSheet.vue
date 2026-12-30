<template>
  <el-button @click="visible = true">导入导出</el-button>
  <el-dialog v-model="visible" title="内容字段导入导出" append-to-body width="530px">
    <p>空编号新建，已有编号更新。先导出查看支持的列；不支持的列会列在导入结果中。</p>
    <el-button :disabled="busy" @click="download('csv')">导出 CSV</el-button>
    <el-button :disabled="busy" @click="download('xlsx')">导出 XLSX</el-button>
    <p>导入最多 2000 行，文件上限 20 MB。</p>
    <input type="file" accept=".csv,.txt,.xlsx" :disabled="busy" @change="selectFile" />
    <el-button type="primary" :disabled="!file" :loading="busy" @click="upload">确认导入</el-button>
    <el-alert v-if="report" :type="report.failed ? 'warning' : 'success'" :closable="false">
      新建 {{ report.created }}，更新 {{ report.updated }}，失败 {{ report.failed }}，忽略 {{ report.ignored_rows }} 行
      <div v-if="report.errors?.length">失败行号：{{ report.errors.join('、') }}</div>
      <div v-if="report.ignored_columns?.length">忽略列：{{ report.ignored_columns.join('、') }}</div>
    </el-alert>
  </el-dialog>
</template>
<script setup>
  import { ref } from 'vue'
  import { ElMessage } from 'element-plus'
  import service from '@/utils/request'
  const props = defineProps({ resource: { type: String, required: true } })
  const emit = defineEmits(['saved'])
  const busy = ref(false)
  const visible = ref(false)
  const file = ref(null)
  const report = ref(null)
  const selectFile = (event) => {
    file.value = event.target.files[0]
    event.target.value = ''
    report.value = null
  }
  const upload = async () => {
    if (!file.value || file.value.size > 20 * 1024 * 1024) return ElMessage.error('请选择 20 MB 以内的文件')
    busy.value = true
    try {
      const data = new FormData()
      data.append('file', file.value)
      const result = await service({ url: `/admin/${props.resource}/import`, method: 'post', headers: { 'Content-Type': 'multipart/form-data' }, data })
      if (result?.code !== 0 || !result.data) throw new Error()
      report.value = result.data
      file.value = null
      emit('saved')
    } catch {
      ElMessage.error('导入失败，请检查文件和权限')
    } finally {
      busy.value = false
    }
  }
  const download = async (format) => {
    busy.value = true
    try {
      const result = await service({ url: `/admin/${props.resource}/export`, method: 'get', params: { format }, responseType: 'blob' })
      if (!(result?.data instanceof Blob) || result.data.type.includes('json')) throw new Error()
      const link = document.createElement('a')
      link.href = URL.createObjectURL(result.data)
      link.download = `${props.resource}.${format}`
      link.click()
      setTimeout(() => URL.revokeObjectURL(link.href), 1000)
    } catch {
      ElMessage.error('导出失败，请检查权限')
    } finally {
      busy.value = false
    }
  }
</script>
