<template>
  <div class="cms-settings-form">
    <el-form
      ref="formRef"
      :model="form"
      :rules="rules"
      label-position="top"
      label-width="120px"
    >
      <el-form-item
        v-for="field in fields"
        :key="field.name"
        :label="fieldLabel(field)"
        :prop="field.name"
      >
        <!-- 敏感字段：固定掩码回显；回写掩码或空值不覆盖存储值 -->
        <el-input
          v-if="field.secret && isMultiline(field)"
          v-model="form[field.name]"
          type="textarea"
          :rows="4"
          :maxlength="field.maxLen"
          show-word-limit
          :placeholder="secretPlaceholder(field)"
        />
        <el-input
          v-else-if="field.secret"
          v-model="form[field.name]"
          :maxlength="field.maxLen"
          show-word-limit
          :placeholder="secretPlaceholder(field)"
        />

        <!-- 枚举 -->
        <el-select
          v-else-if="field.type === FIELD_TYPE.ENUM"
          v-model="form[field.name]"
          :placeholder="`请选择${field.label}`"
          clearable
        >
          <el-option
            v-for="opt in field.enum"
            :key="opt"
            :label="opt"
            :value="opt"
          />
        </el-select>

        <!-- 布尔 -->
        <el-switch
          v-else-if="field.type === FIELD_TYPE.BOOL"
          v-model="form[field.name]"
        />

        <!-- 整数 -->
        <el-input-number
          v-else-if="field.type === FIELD_TYPE.INT"
          v-model="form[field.name]"
          :min="field.min"
          :max="field.max"
          :step="1"
          step-strictly
          controls-position="right"
        />

        <!-- 小数 -->
        <el-input-number
          v-else-if="field.type === FIELD_TYPE.DECIMAL"
          v-model="form[field.name]"
          :min="field.min"
          :max="field.max"
          :precision="2"
          controls-position="right"
        />

        <!-- 多行字符串 -->
        <el-input
          v-else-if="field.type === FIELD_TYPE.MULTILINE"
          v-model="form[field.name]"
          type="textarea"
          :rows="4"
          :maxlength="field.maxLen"
          show-word-limit
          :placeholder="`请输入${field.label}`"
        />

        <!-- 默认：字符串 / URL -->
        <el-input
          v-else
          v-model="form[field.name]"
          :maxlength="field.maxLen"
          show-word-limit
          :placeholder="`请输入${field.label}`"
        />
      </el-form-item>
    </el-form>

    <div class="cms-settings-actions">
      <el-button type="primary" :loading="saving" @click="onSubmit">
        保存
      </el-button>
      <el-button @click="onReset">重置</el-button>
    </div>
  </div>
</template>

<script setup>
  import { computed, reactive, ref, onMounted } from 'vue'
  import { ElMessage } from 'element-plus'
  import {
    FIELD_TYPE,
    SECRET_MASK,
    maskForAdmin,
    buildPatch,
    validateValue
  } from './formLogic.js'
  import { payFields, defaultsFor } from './payFields.js'

  defineOptions({
    name: 'CmsSettingsForm'
  })

  const props = defineProps({
    // 注入字段白名单；默认支付 scope（可替换为任意 scope）
    fields: {
      type: Array,
      default: () => payFields
    },
    // 注入初始值（管理员视图或真实值均可；敏感字段会被掩码保护）
    initialValues: {
      type: Object,
      default: () => ({})
    },
    // 注入提交函数：只提交 buildPatch 产出的补丁，不在此组件内发请求。
    // 返回 Promise<{ok:boolean, msg?:string}> 时按结果提示，未提供则仅校验。
    submit: {
      type: Function,
      default: null
    },
    // 是否展示敏感字段提示占位
    revealSecretHint: {
      type: Boolean,
      default: false
    }
  })

  const formRef = ref(null)
  const saving = ref(false)

  // 合并默认值 + 注入值后做掩码回写，形成可编辑草稿
  const buildDraft = () =>
    maskForAdmin(
      { ...defaultsFor(props.fields), ...props.initialValues },
      props.fields
    )

  const form = reactive(buildDraft())

  // 掩码/空值的敏感字段视作“未变更”，不参与校验
  const validateValueForForm = (field, value) => {
    if (field.secret && (value === '' || value === SECRET_MASK)) return null
    return validateValue(field, value)
  }

  // 由字段描述符生成校验规则，复用 formLogic.validateValue
  const rules = computed(() => {
    const out = {}
    for (const field of props.fields) {
      out[field.name] = [
        {
          validator: (_rule, value, callback) => {
            const err = validateValueForForm(field, value)
            err ? callback(new Error(err)) : callback()
          },
          trigger: field.type === FIELD_TYPE.BOOL ? 'change' : 'blur'
        }
      ]
    }
    return out
  })

  const fieldLabel = (field) =>
    field.secret && props.revealSecretHint ? `${field.label} (掩码)` : field.label

  const isMultiline = (field) => field.type === FIELD_TYPE.MULTILINE

  const secretPlaceholder = (field) =>
    field.secret
      ? '保持掩码或留空则保留原值；输入新值才会覆盖'
      : `请输入${field.label}`

  const onReset = () => {
    Object.assign(form, buildDraft())
    formRef.value?.clearValidate()
  }

  const onSubmit = async () => {
    try {
      await formRef.value?.validate()
    } catch {
      return
    }
    const { patch, errors } = buildPatch({ ...form }, props.fields)
    if (errors.length) {
      ElMessage.error(errors[0].message)
      return
    }
    if (!Object.keys(patch).length) {
      ElMessage.info('没有需要保存的变更')
      return
    }
    if (typeof props.submit !== 'function') {
      // 未注入提交函数：仅校验 + 计算补丁，不发任何请求
      ElMessage.info(`校验通过，待提交 ${Object.keys(patch).length} 项`)
      return
    }
    saving.value = true
    try {
      const res = await props.submit(patch)
      if (res && res.ok === false) {
        ElMessage.error(res.msg || '保存失败')
      } else {
        ElMessage.success(res && res.msg ? res.msg : '保存成功')
        Object.assign(form, buildDraft())
      }
    } finally {
      saving.value = false
    }
  }

  onMounted(() => {
    Object.assign(form, buildDraft())
  })
</script>

<style scoped>
  .cms-settings-actions {
    margin-top: 16px;
    display: flex;
    gap: 8px;
  }
</style>
