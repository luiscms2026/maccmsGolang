<template>
  <RecordTable resource="share-logs" :columns="columns" />
</template>
<script setup>
  import RecordTable from '@/components/cmsadmin/RecordTable.vue'
  const columns = { id: 'ID', user_id: '会员', mid: '模块', rid: '内容 ID', platform: '平台', share_date: '分享日期', created_at: '时间' }
</script>
