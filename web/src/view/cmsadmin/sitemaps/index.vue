<template>
  <div class="gva-table-box">
    <div class="gva-btn-list">
      <el-button @click="load">刷新清单</el-button>
      <el-button type="primary" :loading="submitting" @click="build">提交构建任务</el-button>
    </div>
    <el-alert v-if="error" type="error" :title="error" />
    <el-table v-else :data="items">
      <el-table-column prop="domain" label="域名" />
      <el-table-column prop="bind_type" label="绑定类型" />
      <el-table-column prop="url_count" label="地址数" />
      <el-table-column prop="shard_count" label="分片数" />
      <el-table-column prop="generated_at" label="生成时间" />
      <el-table-column label="分片">
        <template #default="{ row }"><div v-for="key in row.shards" :key="key">{{ key }}</div></template>
      </el-table-column>
    </el-table>
  </div>
</template>
<script setup>
  import { onMounted, ref } from 'vue'
  import { ElMessage } from 'element-plus'
  import { adminRequest } from '@/components/cmsadmin/operations.js'
  const items = ref([])
  const error = ref('')
  const submitting = ref(false)
  const load = async () => {
    try {
      const data = await adminRequest('sitemaps')
      if (!Array.isArray(data?.items)) throw new Error()
      items.value = data.items
      error.value = ''
    } catch {
      error.value = '清单不可用，请检查权限和对象存储'
    }
  }
  const build = async () => {
    submitting.value = true
    try {
      await adminRequest('sitemaps/build', 'post', {})
      ElMessage.success('任务已入队，完成后请刷新清单')
    } catch {
      ElMessage.error('提交构建任务失败')
    } finally {
      submitting.value = false
    }
  }
  onMounted(load)
</script>
