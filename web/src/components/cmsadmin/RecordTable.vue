<template>
  <div class="gva-table-box">
    <div class="gva-btn-list">
      <el-button @click="load">刷新</el-button>
      <slot name="toolbar" :reload="load" />
    </div>
    <el-alert v-if="error" :title="error" type="error" :closable="false" />
    <el-table v-else v-loading="busy" row-key="id" :data="rows">
      <el-table-column v-for="(label, field) in columns" :key="field" :prop="field" :label="label" min-width="100" show-overflow-tooltip />
      <el-table-column label="操作" width="210" fixed="right">
        <template #default="{ row }">
          <slot :row="row" :reload="load" />
          <el-popconfirm title="确定删除这条记录？" @confirm="remove(row)">
            <template #reference><el-button type="danger" link>删除</el-button></template>
          </el-popconfirm>
        </template>
      </el-table-column>
    </el-table>
    <el-pagination v-model:current-page="page" :page-size="20" :total="total" layout="total, prev, pager, next" @current-change="load" />
  </div>
</template>

<script setup>
  import { ref, onMounted } from 'vue'
  import { ElMessage } from 'element-plus'
  import { adminRequest } from './operations.js'

  const props = defineProps({ resource: { type: String, required: true }, columns: { type: Object, required: true }, singleDelete: Boolean })
  const page = ref(1)
  const total = ref(0)
  const rows = ref([])
  const error = ref('')
  const busy = ref(false)
  let sequence = 0
  const load = async () => {
    const current = ++sequence
    busy.value = true
    error.value = ''
    try {
      const result = await adminRequest(props.resource, 'get', undefined, { page: page.value, per_page: 20 })
      if (current !== sequence) return
      if (!Array.isArray(result?.items) || !Number.isInteger(result.pagination?.total)) throw new Error('列表格式错误')
      rows.value = result.items
      total.value = result.pagination.total
    } catch {
      if (current === sequence) error.value = '加载失败，请检查权限或重试'
    } finally {
      if (current === sequence) busy.value = false
    }
  }
  const remove = async ({ id }) => {
    try {
      if (props.singleDelete) await adminRequest(`${props.resource}/${id}`, 'delete')
      else await adminRequest(props.resource, 'delete', { ids: [id] })
      if (rows.value.length === 1 && page.value > 1) page.value--
      await load()
    } catch {
      ElMessage.error('删除失败')
    }
  }
  onMounted(load)
</script>
