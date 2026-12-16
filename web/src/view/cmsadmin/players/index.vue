<template>
  <div class="cms-players">
    <div class="gva-table-box">
      <!-- 加载中：表格骨架 + loading 遮罩 -->
      <el-table
        v-if="state === VIEW_STATE.LOADING || state === VIEW_STATE.READY"
        v-loading="state === VIEW_STATE.LOADING"
        :data="items"
        row-key="code"
        style="width: 100%"
      >
        <el-table-column label="编码" prop="code" min-width="140" show-overflow-tooltip />
        <el-table-column label="名称" prop="name" min-width="140" show-overflow-tooltip />
        <el-table-column label="展示名" prop="show_name" min-width="140" show-overflow-tooltip />
        <el-table-column label="状态" width="88">
          <template #default="scope">
            <el-tag :type="scope.row.status === 1 ? 'success' : 'info'" disable-transitions>
              {{ scope.row.status === 1 ? '启用' : '停用' }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column label="排序" prop="sort" width="80" />
        <el-table-column label="解析" width="80">
          <template #default="scope">
            {{ scope.row.is_parse === 1 ? '是' : '否' }}
          </template>
        </el-table-column>
        <el-table-column label="解析地址" prop="parse_url" min-width="180" show-overflow-tooltip />
        <el-table-column label="提示" prop="tip" min-width="140" show-overflow-tooltip />
      </el-table>

      <!-- 空态：成功但无数据 -->
      <el-empty v-else-if="state === VIEW_STATE.EMPTY" description="暂无播放器数据" />

      <!-- 无权限：401 / 403 -->
      <el-result
        v-else-if="state === VIEW_STATE.PERMISSION"
        icon="warning"
        title="无访问权限"
        :sub-title="`当前账号无权查看播放器字典（${errorCode || 'forbidden'}）`"
      />

      <!-- 出错：网络 / 服务端错误，可重试 -->
      <el-result v-else-if="state === VIEW_STATE.ERROR" icon="error" title="加载失败" :sub-title="errorMessage">
        <template #extra>
          <el-button type="primary" @click="load">重试</el-button>
        </template>
      </el-result>

      <!-- 就绪时分页（按 v11 契约 page/per_page） -->
      <div v-if="state === VIEW_STATE.READY" class="gva-pagination">
        <el-pagination
          layout="total, sizes, prev, pager, next, jumper"
          :current-page="page"
          :page-size="perPage"
          :page-sizes="[10, 20, 50, 100]"
          :total="total"
          @current-change="handleCurrentChange"
          @size-change="handleSizeChange"
        />
      </div>
    </div>
  </div>
</template>

<script setup>
  import { ref, computed } from 'vue'
  import { listPlayers } from './playerApi.js'
  import { deriveViewState, VIEW_STATE, PAGE_DEFAULT, PER_PAGE_DEFAULT } from './playersLogic.js'

  defineOptions({
    name: 'CmsPlayerList'
  })

  // 分页与结果
  const page = ref(PAGE_DEFAULT)
  const perPage = ref(PER_PAGE_DEFAULT)
  const total = ref(0)
  const items = ref([])

  // 状态：loading / permission / error / empty / ready
  const loading = ref(true)
  const failed = ref(false)
  const errorKind = ref('')
  const errorMessage = ref('')
  const errorCode = ref('')

  const state = computed(() =>
    deriveViewState({
      loading: loading.value,
      ok: !failed.value,
      kind: errorKind.value,
      items: items.value
    })
  )

  const load = async () => {
    loading.value = true
    failed.value = false
    errorKind.value = ''
    errorMessage.value = ''
    errorCode.value = ''
    const res = await listPlayers({ page: page.value, perPage: perPage.value })
    loading.value = false

    if (res.ok) {
      items.value = res.items
      total.value = res.total
      page.value = res.page
      perPage.value = res.perPage
      return
    }

    failed.value = true
    errorKind.value = res.kind
    errorMessage.value = res.message || '加载失败'
    errorCode.value = res.code || ''
  }

  const handleCurrentChange = (val) => {
    page.value = val
    load()
  }

  const handleSizeChange = (val) => {
    perPage.value = val
    page.value = 1
    load()
  }

  load()
</script>

<style scoped>
  .cms-players {
    padding: 8px;
  }
</style>
