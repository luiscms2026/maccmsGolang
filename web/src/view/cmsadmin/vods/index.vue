<template>
  <div class="cms-vod-list">
    <div class="gva-search-box">
      <el-form :inline="true" :model="filters" @submit.prevent>
        <el-form-item label="关键词">
          <el-input
            v-model="filters.wd"
            placeholder="片名 / 演员"
            clearable
            @keyup.enter="onSearch"
          />
        </el-form-item>
        <el-form-item label="分类ID">
          <el-input
            v-model="filters.type_id"
            placeholder="type_id"
            clearable
            @keyup.enter="onSearch"
          />
        </el-form-item>
        <el-form-item label="状态">
          <el-select v-model="filters.status" placeholder="全部" clearable>
            <el-option
              v-for="s in STATUS_OPTIONS"
              :key="s.value"
              :label="s.label"
              :value="s.value"
            />
          </el-select>
        </el-form-item>
        <el-form-item label="推荐位">
          <el-select v-model="filters.level" placeholder="全部" clearable>
            <el-option
              v-for="n in 10"
              :key="n - 1"
              :label="String(n - 1)"
              :value="n - 1"
            />
            <el-option label="已推荐" value="recommended" />
            <el-option label="未推荐" value="not_recommended" />
          </el-select>
        </el-form-item>
        <el-form-item label="图片状态">
          <el-select v-model="filters.pic" placeholder="全部" clearable>
            <el-option
              v-for="p in PIC_OPTIONS"
              :key="p"
              :label="picLabel(p)"
              :value="p"
            />
          </el-select>
        </el-form-item>
        <el-form-item label="回收站">
          <el-switch v-model="filters.recycle" />
        </el-form-item>
        <el-form-item label="排序">
          <el-select v-model="order" style="width: 140px" @change="onSearch">
            <el-option
              v-for="o in ORDER_OPTIONS"
              :key="o"
              :label="o"
              :value="o"
            />
          </el-select>
        </el-form-item>
        <el-form-item label="只看重名">
          <el-switch v-model="repeat" @change="onSearch" />
        </el-form-item>
        <el-form-item>
          <el-button type="primary" icon="search" @click="onSearch">
            查询
          </el-button>
          <el-button icon="refresh" @click="onReset"> 重置 </el-button>
          <ContentSheet resource="vods" @saved="load" />
        </el-form-item>
      </el-form>
    </div>

    <el-alert
      v-if="state.phase === 'forbidden'"
      title="无权限：缺少 vod.read 权限，无法查看影片列表"
      type="warning"
      show-icon
      :closable="false"
      class="mb-3"
    />
    <el-alert
      v-else-if="state.phase === 'error'"
      :title="errorTitle"
      type="error"
      show-icon
      :closable="false"
      class="mb-3"
    />

    <div class="gva-table-box">
      <el-table
        v-loading="state.phase === 'loading'"
        :data="state.items"
        row-key="id"
        element-loading-text="加载中..."
        @sort-change="onSortChange"
      >
        <el-table-column align="left" label="ID" prop="id" width="70" sortable="custom" />
        <el-table-column align="left" label="封面" width="90">
          <template #default="scope">
            <el-image
              v-if="scope.row.pic"
              :src="scope.row.pic"
              fit="cover"
              style="width: 56px; height: 76px"
              :preview-src-list="[scope.row.pic]"
              :preview-teleported="true"
            />
            <span v-else class="text-gray-400">—</span>
          </template>
        </el-table-column>
        <el-table-column align="left" label="片名" prop="name" min-width="180" show-overflow-tooltip />
        <el-table-column align="left" label="拼音/英文" prop="en" min-width="140" show-overflow-tooltip />
        <el-table-column align="left" label="分类" prop="type_id" width="80" />
        <el-table-column align="left" label="状态" width="90">
          <template #default="scope">
            <el-tag :type="statusTagType(scope.row.status)" disable-transitions>
              {{ statusLabel(scope.row.status) }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column align="left" label="推荐位" prop="level" width="80" />
        <el-table-column align="left" label="锁定" width="70">
          <template #default="scope">
            <el-tag v-if="scope.row.is_locked" type="danger" disable-transitions>锁</el-tag>
            <span v-else>—</span>
          </template>
        </el-table-column>
        <el-table-column align="left" label="版权" width="70">
          <template #default="scope">
            <el-tag v-if="scope.row.copyright" type="warning" disable-transitions>版权</el-tag>
            <span v-else>—</span>
          </template>
        </el-table-column>
        <el-table-column align="left" label="点击数" prop="hits" width="90" sortable="custom" />
        <el-table-column align="left" label="评分" prop="score" width="80" />
        <el-table-column align="left" label="更新时间" prop="updated_at" min-width="160" />
        <el-table-column align="left" label="回收" width="80">
          <template #default="scope">
            <el-tag v-if="scope.row.recycled_at" type="info" disable-transitions>回收站</el-tag>
            <span v-else>—</span>
          </template>
        </el-table-column>
        <el-table-column label="剧情" width="100" fixed="right">
          <template #default="{ row }"><PlotEditor v-if="!row.recycled_at" :id="row.id" @saved="load" /></template>
        </el-table-column>

        <template #empty>
          <el-empty
            v-if="state.phase !== 'loading'"
            :description="state.phase === 'empty' ? '暂无数据' : '暂无数据'"
          />
        </template>
      </el-table>

      <div class="gva-pagination">
        <el-pagination
          :current-page="state.pagination.page"
          :page-size="state.pagination.per_page"
          :page-sizes="[10, 20, 50, 100]"
          :total="state.pagination.total"
          layout="total, sizes, prev, pager, next, jumper"
          @current-change="handleCurrentChange"
          @size-change="handleSizeChange"
        />
      </div>
    </div>
  </div>
</template>

<script setup>
  import { computed, onMounted, reactive, ref } from 'vue'
  import { fetchVodList } from './api.js'
  import PlotEditor from './PlotEditor.vue'
  import ContentSheet from '@/components/cmsadmin/ContentSheet.vue'
  import {
    createListModel,
    ORDER_OPTIONS,
    STATUS_OPTIONS,
    PIC_OPTIONS,
    DEFAULT_ORDER,
    statusLabel,
    picLabel,
    formatErrorTitle
  } from './listLogic.js'

  defineOptions({
    name: 'CmsVodList'
  })

  // 筛选表单（只暴露常用子集；完整字段集在 listLogic.js 的 vodFilterFields 中
  // 统一校验，保证按契约构建查询、不发非法键）。
  const filters = reactive({
    wd: '',
    type_id: '',
    status: '',
    level: '',
    pic: '',
    recycle: false
  })

  const order = ref(DEFAULT_ORDER)
  const repeat = ref(false)

  const state = reactive({
    phase: 'idle',
    items: [],
    pagination: { page: 1, per_page: 20, total: 0, total_pages: 0 },
    error: null,
    query: {
      page: 1,
      perPage: 20,
      order: DEFAULT_ORDER,
      repeat: false,
      filters: {}
    }
  })

  const model = createListModel({ fetchPage: fetchVodList, state })

  const currentFilters = () => ({ ...filters })

  const load = () => model.load()

  const onSearch = () => {
    model.setQuery({
      page: 1,
      order: order.value,
      repeat: repeat.value,
      filters: currentFilters()
    })
    load()
  }

  const onReset = () => {
    filters.wd = ''
    filters.type_id = ''
    filters.status = ''
    filters.level = ''
    filters.pic = ''
    filters.recycle = false
    order.value = DEFAULT_ORDER
    repeat.value = false
    onSearch()
  }

  const handleCurrentChange = (page) => {
    model.setQuery({ page })
    load()
  }

  const handleSizeChange = (perPage) => {
    model.setQuery({ page: 1, perPage })
    load()
  }

  // 仅映射到契约允许的 order 字段；点击 id/hits 列头可排序。
  const onSortChange = ({ prop, order: dir }) => {
    const orderKey =
      prop === 'hits'
        ? 'hits'
        : prop === 'id'
          ? 'id'
          : null
    if (!orderKey || !dir) {
      order.value = DEFAULT_ORDER
    } else {
      // 契约只接受 desc 排序（服务端 match(order) 统一 desc）；asc 时退回默认。
      order.value = dir === 'descending' ? orderKey : DEFAULT_ORDER
    }
    onSearch()
  }

  const statusTagType = (status) => {
    const map = { 1: 'success', 2: 'danger', 3: 'info', 4: 'warning', 0: 'info' }
    return map[Number(status)] || 'info'
  }

  // computed：模板 `:title="errorTitle"` 会自动解包为字符串，而不是把函数
  // 本身传给 el-alert。GVA 信封无 trace_id，仅展示 msg 文本。
  const errorTitle = computed(() => formatErrorTitle(state.error))

  onMounted(() => {
    model.setQuery({ order: order.value, repeat: repeat.value, filters: currentFilters() })
    load()
  })
</script>

<style scoped>
  .cms-vod-list .gva-pagination {
    margin-top: 16px;
    display: flex;
    justify-content: flex-end;
  }
</style>
