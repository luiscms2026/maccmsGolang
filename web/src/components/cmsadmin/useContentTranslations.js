import { ref } from 'vue'
import { changedI18n } from './contentI18n.js'

export function useContentTranslations(type) {
  const original = ref({})
  const translations = ref({})
  const resetTranslations = (source) => {
    original.value = source || {}
    translations.value = { ...original.value }
  }
  const withTranslations = (payload) => {
    const changes = changedI18n(type, original.value, translations.value)
    return Object.keys(changes).length ? { ...payload, i18n: changes } : payload
  }
  return { original, translations, resetTranslations, withTranslations }
}
