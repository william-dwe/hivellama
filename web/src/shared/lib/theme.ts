// 'system' follows the device. The choice is remembered in this browser.
export type Theme = 'system' | 'light' | 'dark'

const STORE = 'hive-theme'

export const isDark = () => document.documentElement.classList.contains('dark')

export function savedTheme(): Theme {
  const saved = localStorage.getItem(STORE)
  return saved === 'light' || saved === 'dark' ? saved : 'system'
}

export function applyTheme() {
  const theme = savedTheme()
  const dark = theme === 'system' ? matchMedia('(prefers-color-scheme: dark)').matches : theme === 'dark'
  document.documentElement.classList.toggle('dark', dark)
}

export function setTheme(theme: Theme) {
  if (theme === 'system') localStorage.removeItem(STORE)
  else localStorage.setItem(STORE, theme)
  applyTheme()
}

export const toggleTheme = () => setTheme(isDark() ? 'light' : 'dark')
