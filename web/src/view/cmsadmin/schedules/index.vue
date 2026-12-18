<template>
  <div class="cms-schedules-list">
    <el-alert
      v-if="state.phase === 'forbidden'"
      title="无权限：缺少 schedule.read 权限，无法查看定时任务列表"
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
        <el-button size="small" type="danger" plain @click="load"> 重试 </el-button>
      </template>
    </el-alert>

    <div class="gva-table-box">
      <el-table
        v-loading="state.phase === 'loading'"
        :data="state.items"
        row-key="key"
        element-loading-text="加载中..."
      >
        <el-table-column align="left" label="任务" prop="description" min-width="200" show-overflow-tooltip />
        <el-table-column align="left" label="标识" prop="key" min-width="140" show-overflow-tooltip />
        <el-table-column align="left" label="命令" prop="command" min-width="150" show-overflow-tooltip />
        <el-table-column align="left" label="频率" min-width="150">
          <template #default="scope">
            {{ formatFrequency(scope.row.frequency) }}
          </template>
        </el-table-column>
        <el-table-column align="left" label="下次预计时间" min-width="160">
          <template #default="scope">
            <span v-if="nextRunAt(scope.row.frequency)">{{ nextRunAt(scope.row.frequency) }}</span>
            <el-tag v-else type="info" effect="plain" disable-transitions>每轮执行</el-tag>
          </template>
        </el-table-column>
        <el-table-column align="left" label="最近手动触发" min-width="200">
          <template #default="scope">
            <template v-if="scope.row.last_run">
              <el-tag :type="runStatusTagType(scope.row.last_run.status)" disable-transitions>
                {{ runStatusLabel(scope.row.last_run.status) }}
              </el-tag>
              <span class="cms-schedules-run-time">{{ scope.row.last_run.started_at }}</span>
            </template>
            <span v-else class="cms-schedules-muted">从未手动触发</span>
          </template>
        </el-table-column>
        <el-table-column align="left" label="状态" width="90">
          <template #default="scope">
            <el-tag :type="scope.row.enabled ? 'success' : 'info'" disable-transitions>
              {{ scope.row.enabled ? '启用' : '停用' }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column align="left" label="可停用" width="90">
          <template #default="scope">
            <el-tag v-if="scope.row.toggleable" type="warning" effect="plain" disable-transitions>可停用</el-tag>
            <span v-else class="cms-schedules-muted">—</span>
          </template>
        </el-table-column>

        <template #empty>
          <el-empty
            v-if="state.phase !== 'loading'"
            description="暂无定时任务"
          />
        </template>
      </el-table>
    </div>
  </div>
</template>

<script setup>
  import { computed, onMounted, reactive } from 'vue'
  import { fetchScheduleList } from './api.js'
  import {
    createListModel,
    formatFrequency,
    nextRunAt,
    runStatusLabel,
    runStatusTagType,
    formatErrorTitle
  } from './listLogic.js'

  defineOptions({
    name: 'CmsSchedulesList'
  })

  const state = reactive({
    phase: 'idle',
    items: [],
    error: null
  })

  const model = createListModel({ fetchList: fetchScheduleList, state })

  const load = () => model.load()

  const errorTitle = computed(() => formatErrorTitle(state.error))

  onMounted(() => {
    load()
  })
</script>

<style scoped>
  .cms-schedules-list .cms-schedules-run-time {
    margin-left: 8px;
    color: var(--el-text-color-secondary);
    font-size: 12px;
  }

  .cms-schedules-list .cms-schedules-muted {
    color: var(--el-text-color-secondary);
  }
</style>
