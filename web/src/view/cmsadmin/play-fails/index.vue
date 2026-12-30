<template>
  <RecordTable resource="play-fails" :columns="columns">
    <template #default="{ row, reload }">
      <el-button type="primary" link @click="toggle(row, reload)">{{ row.status ? '标为待处理' : '标为已处理' }}</el-button>
    </template>
  </RecordTable>
</template>
<script setup>
  import { ElMessage } from 'element-plus'
  import RecordTable from '@/components/cmsadmin/RecordTable.vue'
  import { adminRequest } from '@/components/cmsadmin/operations.js'
  const columns = { id: 'ID', vod_name: '影片', flag: '线路', sid: '线路号', nid: '集号', fail_count: '失败', switch_count: '切换', last_fail_at: '最近失败' }
  const toggle = async (row, reload) => {
    try {
      await adminRequest(`play-fails/${row.id}/status`, 'put', { status: row.status ? 0 : 1 })
      await reload()
    } catch {
      ElMessage.error('状态更新失败')
    }
  }
</script>
