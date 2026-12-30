<template>
  <RecordTable resource="danmaku" :columns="columns">
    <template #default="{ row, reload }">
      <ModerateRecord resource="danmaku" :row="row" @changed="reload" />
    </template>
  </RecordTable>
</template>
<script setup>
  import RecordTable from '@/components/cmsadmin/RecordTable.vue'
  import ModerateRecord from '@/components/cmsadmin/ModerateRecord.vue'
  const columns = { id: 'ID', vod_id: '影片', user_name: '昵称', text: '弹幕', play_time: '时间点', report: '举报次数', status: '状态' }
</script>
