import i18n from 'i18next'
import { initReactI18next } from 'react-i18next'
import zhCN from './locales/zh-CN/common.json'
import zhTW from './locales/zh-TW/common.json'
import en from './locales/en/common.json'
import zhCNAdmin from './locales/zh-CN/admin.json'
import zhTWAdmin from './locales/zh-TW/admin.json'
import enAdmin from './locales/en/admin.json'

const resources = {
  'zh-CN': { common: zhCN, admin: zhCNAdmin },
  'zh-TW': { common: zhTW, admin: zhTWAdmin },
  en: { common: en, admin: enAdmin },
}
export const locales = Object.keys(resources)
const stored = localStorage.getItem('locale')
const preferred =
  stored && locales.includes(stored)
    ? stored
    : /^zh-(tw|hk|hant|mo)/i.test(navigator.language)
      ? 'zh-TW'
      : navigator.language.startsWith('zh')
        ? 'zh-CN'
        : 'en'
void i18n.use(initReactI18next).init({
  resources,
  defaultNS: 'common',
  ns: ['common', 'admin'],
  lng: preferred,
  load: 'currentOnly',
  fallbackLng: 'zh-CN',
  interpolation: { escapeValue: false },
})
document.documentElement.lang = preferred
i18n.on('languageChanged', (lang) => {
  localStorage.setItem('locale', lang)
  document.documentElement.lang = lang
})
export default i18n
