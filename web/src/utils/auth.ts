const KEY = 'stander_token'
export const getToken = () => {
  try { return localStorage.getItem(KEY) || '' } catch { return '' }
}
export const setToken = (t: string) => {
  try { localStorage.setItem(KEY, t) } catch { /* ignore */ }
}
export const clearToken = () => {
  try { localStorage.removeItem(KEY) } catch { /* ignore */ }
}
