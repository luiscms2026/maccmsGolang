<template>
  <div class="gva-table-box">
    <div class="gva-btn-list">
      <el-select v-model="directory" placeholder="选择主题包" style="width: 220px" @change="load">
        <el-option v-for="name in names" :key="name" :value="name" />
      </el-select>
      <el-radio-group v-model="mode" @change="load">
        <el-radio-button value="files">文件</el-radio-button>
        <el-radio-button value="ads">广告</el-radio-button>
      </el-radio-group>
      <el-button :disabled="!directory" @click="load">刷新</el-button>
      <el-button v-if="mode === 'ads'" :disabled="!directory" @click="edit()">新建广告</el-button>
      <el-popconfirm v-if="directory" :title="builtin ? '清除全部站点改动并恢复内建主题？' : '永久删除此主题包的全部版本？'" @confirm="clearPack">
        <template #reference>
          <el-button type="danger" :loading="clearing">{{ builtin ? '恢复内建主题' : '删除主题包' }}</el-button>
        </template>
      </el-popconfirm>
    </div>
    <el-alert v-if="error" type="error" :title="error" />
    <el-table v-else :data="items">
      <el-table-column label="路径" prop="path" />
      <el-table-column label="大小" prop="size" />
      <el-table-column label="修改时间" prop="mtime" />
      <el-table-column label="操作">
        <template #default="{ row }">
          <el-button :disabled="row.editable === false" link type="primary" @click="edit(row)">编辑</el-button>
          <el-popconfirm title="确认删除？" @confirm="remove(row)">
            <template #reference><el-button link type="danger" :disabled="row.editable === false">删除</el-button></template>
          </el-popconfirm>
        </template>
      </el-table-column>
    </el-table>
    <el-dialog v-model="visible" :title="mode === 'ads' ? '广告脚本' : '文件编辑'">
      <el-input v-model="target" :disabled="!creating" placeholder="名称" />
      <el-input v-model="content" type="textarea" :rows="15" />
      <template #footer><el-button type="primary" :loading="saving" @click="save">保存新版本</el-button></template>
    </el-dialog>
  </div>
</template>
<script setup>
  import { computed, onMounted, ref } from 'vue'
  import { ElMessage } from 'element-plus'
  import { adminRequest } from '@/components/cmsadmin/operations.js'
  const names = ref([])
  const directory = ref('')
  const items = ref([])
  const mode = ref('files')
  const visible = ref(false)
  const creating = ref(false)
  const saving = ref(false)
  const target = ref('')
  const content = ref('')
  const error = ref('')
  const base = computed(() => `templates/${encodeURIComponent(directory.value)}/${mode.value}`)
  const path = (key) => `${base.value}/${key.split('/').map(encodeURIComponent).join('/')}`
  const load = async () => {
    items.value = []
    if (!directory.value) return
    const resource = base.value
    try {
      const data = await adminRequest(resource)
      if (!Array.isArray(data?.items)) throw new Error()
      if (resource !== base.value) return
      items.value = data.items
      error.value = ''
    } catch {
      if (resource === base.value) error.value = '读取失败，请检查权限和对象存储'
    }
  }
  const edit = async (row) => {
    const resource = base.value
    try {
      const key = mode.value === 'ads' ? row?.name || '' : row.path
      const text = mode.value === 'ads' ? row?.script || '' : (await adminRequest(path(key))).content
      if (base.value !== resource) return
      creating.value = !row
      target.value = key
      content.value = text
      visible.value = true
    } catch {
      ElMessage.error('读取内容失败')
    }
  }
  const save = async () => {
    if (creating.value && !/^[A-Za-z0-9_-]+$/.test(target.value)) return ElMessage.error('名称仅允许字母、数字、下划线和短横线')
    saving.value = true
    try {
      await adminRequest(path(target.value), 'put', { content: content.value })
      visible.value = false
      await load()
    } catch {
      ElMessage.error('保存失败')
    } finally {
      saving.value = false
    }
  }
  const remove = async (row) => {
    try {
      await adminRequest(path(mode.value === 'ads' ? row.name : row.path), 'delete')
      await load()
    } catch {
      ElMessage.error('删除失败')
    }
  }
  const builtin = computed(() => ['default', 'kanju', 'lulu'].includes(directory.value))
  const clearing = ref(false)
  const clearPack = async () => {
    if (clearing.value) return
    const selected = directory.value
    const restore = builtin.value
    clearing.value = true
    try {
      const resource = `templates/${encodeURIComponent(selected)}`
      await adminRequest(restore ? `${resource}/restore-builtin` : resource, restore ? 'post' : 'delete')
      names.value = await adminRequest('templates')
      if (!names.value.includes(directory.value)) directory.value = names.value[0] || ''
      await load()
      ElMessage.success(restore ? '已恢复内建主题' : '主题包已删除')
    } catch {
      ElMessage.error('操作失败，请检查主题引用、权限和存储状态')
    } finally {
      clearing.value = false
    }
  }
  onMounted(async () => {
    try {
      names.value = await adminRequest('templates')
      directory.value = names.value[0] || ''
      await load()
    } catch {
      error.value = '未能读取主题包，请检查权限和对象存储'
    }
  })
</script>
