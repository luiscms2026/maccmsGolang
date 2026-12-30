<template>
  <section class="w-full" aria-label="多语言译文">
    <p>默认语言在主表单编辑。保存时只提交改动的语种，不会启用前台语言。</p>
    <el-tabs v-if="langs.length" v-model="active" type="card">
      <el-tab-pane v-for="lang in langs" :key="lang" :name="lang" :label="languages[lang] + status(lang)" />
    </el-tabs>
    <el-empty v-else description="暂无可编辑的其他语种" />
    <template v-if="active">
      <el-button @click="replace(translation(type))">清空本语种</el-button>
      <el-button type="danger" plain @click="replace(null)">删除本语种译文</el-button>
      <el-button @click="reset">还原</el-button>
      <p v-if="modelValue[active] === null">保存后删除该语种译文。</p>
      <div v-else :key="active" class="mt-3">
        <el-form-item v-for="key in fieldKeys(type)" :key="key" :label="fieldLabels[key]" label-width="110px">
          <el-input
            :model-value="entry[key]"
            :type="['content', 'blurb', 'seo_des'].includes(key) ? 'textarea' : 'text'"
            :rows="key === 'content' ? 6 : 3"
            clearable
            @update:model-value="setField(key, $event)"
          />
        </el-form-item>
        <template v-if="type === 'art'">
          <el-button :disabled="entry.pages.length >= 500" @click="addPage">添加分页</el-button>
          <el-card v-for="(page, index) in entry.pages" :key="index" class="mt-3">
            第 {{ index + 1 }} 页
            <el-button type="danger" link @click="removePage(index)">删除此页</el-button>
            <el-form-item v-for="key in pageKeys" :key="key" :label="fieldLabels[key]" label-width="110px">
              <el-input
                :model-value="page[key]"
                :type="key === 'content' ? 'textarea' : 'text'"
                :rows="6"
                @update:model-value="setPage(index, key, $event)"
              />
            </el-form-item>
          </el-card>
        </template>
      </div>
    </template>
  </section>
</template>

<script setup>
  import { computed, ref, watch } from 'vue'
  import { languages, fieldKeys, fieldLabels, pageKeys, translation } from './contentI18n.js'

  const props = defineProps({
    type: { type: String, required: true },
    modelValue: { type: Object, required: true },
    original: { type: Object, default: () => ({}) },
    defaultLang: { type: String, default: 'zh-Hans' },
    enabled: { type: Array, default: () => Object.keys(languages) }
  })
  const emit = defineEmits(['update:modelValue'])
  const langs = computed(() => Object.keys(languages).filter(lang => lang !== props.defaultLang && props.enabled.includes(lang)))
  const active = ref('')
  watch(langs, list => {
    if (!list.includes(active.value)) active.value = list[0] || ''
  }, { immediate: true })
  const entry = computed(() => translation(props.type, props.modelValue[active.value]))
  const status = (lang) => {
    const row = props.modelValue[lang]
    if (row === null) return ' · 待删除'
    return row?.name?.trim() ? ' · 已译' : ' · 未译'
  }
  const replace = (value) => emit('update:modelValue', { ...props.modelValue, [active.value]: value })
  const reset = () => replace(translation(props.type, props.original[active.value]))
  const setField = (key, value) => replace({ ...entry.value, [key]: value })
  const addPage = () => setField('pages', [...entry.value.pages, { title: '', note: '', content: '' }])
  const removePage = (index) => setField('pages', entry.value.pages.filter((_, i) => i !== index))
  const setPage = (index, key, value) => setField('pages', entry.value.pages.map((page, i) =>
    i === index ? { ...page, [key]: value } : page
  ))
</script>
