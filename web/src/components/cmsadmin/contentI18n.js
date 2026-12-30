export const languages = {
  'zh-Hans': '简体中文', 'zh-Hant': '繁体中文', en: '英语', ja: '日语', ko: '韩语',
  de: '德语', es: '西班牙语', fr: '法语', pt: '葡萄牙语'
}

const fields = {
  artText: 'name sub remarks blurb content',
  mangaText: 'name sub remarks blurb content',
  topicText: 'name sub type blurb content seo_title seo_key seo_des',
  vod: 'name sub tag remarks class area language version state blurb content',
  art: 'name sub tag remarks class blurb',
  manga: 'name sub tag remarks class blurb content',
  actor: 'name alias area birth_area starsign school remarks works tag class blurb content',
  role: 'name remarks content',
  topic: 'name sub remarks type tag blurb content seo_title seo_key seo_des',
  website: 'name sub area language tag class remarks blurb content',
  live: 'name sub blurb content',
  link: 'name',
  type: 'name seo_title seo_key seo_des'
}

export const fieldLabels = {
  name: '名称', sub: '副标题', tag: '标签', remarks: '备注', class: '扩展分类',
  area: '地区', language: '语言', version: '版本', state: '状态', blurb: '简介',
  content: '正文（HTML）', alias: '别名', birth_area: '出生地', starsign: '星座',
  school: '学校', works: '作品', type: '类型', seo_title: 'SEO 标题',
  seo_key: 'SEO 关键词', seo_des: 'SEO 描述', title: '分页标题', note: '分页注释'
}

export const pageKeys = ['title', 'note', 'content']
export const fieldKeys = (type) => fields[type].split(' ')
const pick = (keys, row) => Object.fromEntries(keys.map(key => [key, String(row?.[key] ?? '')]))

export function translation(type, raw) {
  const entry = pick(fieldKeys(type), raw)
  if (type === 'art') {
    entry.pages = Array.isArray(raw?.pages) ? raw.pages.map(page => pick(pageKeys, page)) : []
  }
  return entry
}

export function changedI18n(type, original, current, defaultLang = 'zh-Hans') {
  const changed = {}
  for (const [lang, raw] of Object.entries(current)) {
    if (lang === defaultLang || !Object.hasOwn(languages, lang)) continue
    if (raw === null) {
      if (original[lang]) changed[lang] = null
      continue
    }
    const entry = translation(type, raw)
    if (JSON.stringify(entry) === JSON.stringify(translation(type, original[lang]))) continue
    if (entry.pages?.length === 0) delete entry.pages
    changed[lang] = entry
  }
  return changed
}
