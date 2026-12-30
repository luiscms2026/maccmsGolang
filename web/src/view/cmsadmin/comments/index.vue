<template>
  <div class="cms-comments-list">
    <div class="gva-search-box">
      <el-form :inline="true" @submit.prevent>
        <el-form-item label="关键词">
          <el-input
            v-model="state.query.keyword"
            placeholder="正文 / 署名"
            clearable
            :maxlength="KEYWORD_MAX_LEN"
            style="width: 180px"
            @keyup.enter="onSearch"
            @clear="onSearch"
          />
        </el-form-item>
        <el-form-item label="模块">
          <el-select
            v-model="state.query.mid"
            placeholder="全部"
            clearable
            style="width: 120px"
            @change="onSearch"
          >
            <el-option
              v-for="opt in MID_FILTER_OPTIONS"
              :key="opt.value"
              :label="opt.label"
              :value="opt.value"
            />
          </el-select>
        </el-form-item>
        <el-form-item label="内容ID">
          <el-input
            v-model="state.query.rid"
            placeholder="rid"
            clearable
            style="width: 120px"
            @keyup.enter="onSearch"
            @clear="onSearch"
          />
        </el-form-item>
        <el-form-item label="状态">
          <el-select
            v-model="state.query.status"
            placeholder="全部"
            clearable
            style="width: 120px"
            @change="onSearch"
          >
            <el-option
              v-for="s in STATUS_OPTIONS"
              :key="s.value"
              :label="s.label"
              :value="s.value"
            />
          </el-select>
        </el-form-item>
        <el-form-item label="举报">
          <el-select
            v-model="state.query.report"
            placeholder="全部"
            clearable
            style="width: 120px"
            @change="onSearch"
          >
            <el-option
              v-for="r in REPORT_FILTER_OPTIONS"
              :key="r.value"
              :label="r.label"
              :value="r.value"
            />
          </el-select>
        </el-form-item>
        <el-form-item label="用户ID">
          <el-input
            v-model="state.query.userId"
            placeholder="user_id"
            clearable
            style="width: 120px"
            @keyup.enter="onSearch"
            @clear="onSearch"
          />
        </el-form-item>
        <el-form-item>
          <el-button type="primary" icon="search" @click="onSearch">查询</el-button>
          <el-button icon="refresh" @click="onReset">重置</el-button>
        </el-form-item>
      </el-form>
    </div>

    <div class="gva-table-box">
      <el-alert
        v-if="state.phase === 'forbidden'"
        title="无权限：缺少 comment.read 权限，无法查看评论列表"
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
      >
        <template #default>
          <el-button size="small" type="danger" plain @click="load">重试</el-button>
        </template>
      </el-alert>

      <el-table
        v-loading="state.phase === 'loading'"
        :data="state.items"
        row-key="id"
        element-loading-text="加载中..."
      >
        <el-table-column align="left" label="ID" prop="id" width="80" />
        <el-table-column label="操作" fixed="right" width="210">
          <template #default="{ row }">
            <ModerateRecord resource="comments" :row="row" @changed="load" />
            <el-popconfirm title="确定删除评论？" @confirm="removeComment(row.id)">
              <template #reference>
                <el-button type="danger" link>删除</el-button>
              </template>
            </el-popconfirm>
          </template>
        </el-table-column>
        <el-table-column align="left" label="内容" prop="content" min-width="240" show-overflow-tooltip />
        <el-table-column align="left" label="模块" width="90">
          <template #default="scope">
            {{ scope.row.midLabel }}
          </template>
        </el-table-column>
        <el-table-column align="left" label="所属内容" min-width="140">
          <template #default="scope">
            <el-link
              v-if="scope.row.target"
              :href="scope.row.target.url"
              target="_blank"
              type="primary"
            >
              {{ scope.row.target.name }}
            </el-link>
            <span v-else class="text-gray-400">数据已删除</span>
          </template>
        </el-table-column>
        <el-table-column align="left" label="内容ID" prop="rid" width="90" />
        <el-table-column align="left" label="用户" min-width="120" show-overflow-tooltip>
          <template #default="scope">
            {{ displayName(scope.row) }}
          </template>
        </el-table-column>
        <el-table-column align="left" label="状态" width="110">
          <template #default="scope">
            <el-tag :type="statusTagType(scope.row.status)" disable-transitions>
              {{ scope.row.statusLabel }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column align="left" label="顶" prop="up" width="70" />
        <el-table-column align="left" label="踩" prop="down" width="70" />
        <el-table-column align="left" label="回复" prop="replyCount" width="80" />
        <el-table-column align="left" label="举报" prop="report" width="80" />
        <el-table-column align="left" label="时间" width="180">
          <template #default="scope">
            {{ scope.row.createdAt || '-' }}
          </template>
        </el-table-column>

        <template #empty>
          <el-empty
            v-if="state.phase !== 'loading'"
            description="暂无评论数据"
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
  import { computed, onMounted, reactive } from 'vue'
  import { ElMessage } from 'element-plus'
  import ModerateRecord from '@/components/cmsadmin/ModerateRecord.vue'
  import { adminRequest } from '@/components/cmsadmin/operations.js'
  import { fetchCommentList } from './api.js'
  import {
    createListModel,
    DEFAULT_PAGE,
    DEFAULT_PER_PAGE,
    KEYWORD_MAX_LEN,
    MID_FILTER_OPTIONS,
    STATUS_OPTIONS,
    STATUS_APPROVED,
    REPORT_FILTER_OPTIONS,
    displayName,
    formatErrorTitle
  } from './listLogic.js'

  defineOptions({
    name: 'CmsCommentsList'
  })

  const state = reactive({
    phase: 'idle',
    items: [],
    pagination: { page: DEFAULT_PAGE, per_page: DEFAULT_PER_PAGE, total: 0, total_pages: 0 },
    error: null,
    query: {
      page: DEFAULT_PAGE,
      perPage: DEFAULT_PER_PAGE,
      keyword: '',
      mid: null,
      rid: '',
      status: null,
      report: null,
      userId: ''
    }
  })

  const model = createListModel({ fetchPage: fetchCommentList, state })

  const load = () => model.load()
  const removeComment = async (id) => {
    try {
      await adminRequest('comments', 'delete', { ids: [id] })
      await load()
    } catch {
      ElMessage.error('删除失败')
    }
  }

  const handleCurrentChange = (page) => {
    model.setQuery({ page })
    load()
  }

  const handleSizeChange = (perPage) => {
    model.setQuery({ page: DEFAULT_PAGE, perPage })
    load()
  }

  const onSearch = () => {
    model.setQuery({ page: DEFAULT_PAGE })
    load()
  }

  const onReset = () => {
    model.setQuery({
      page: DEFAULT_PAGE,
      perPage: DEFAULT_PER_PAGE,
      keyword: '',
      mid: null,
      rid: '',
      status: null,
      report: null,
      userId: ''
    })
    load()
  }

  const statusTagType = (status) => {
    return Number(status) === STATUS_APPROVED ? 'success' : 'info'
  }

  const errorTitle = computed(() => formatErrorTitle(state.error))

  onMounted(() => {
    load()
  })
</script>

<style scoped>
  .cms-comments-list .gva-pagination {
    margin-top: 16px;
    display: flex;
    justify-content: flex-end;
  }
</style>
