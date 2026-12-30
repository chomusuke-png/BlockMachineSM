import type { TFunction } from 'i18next'
import { ApiError, api } from '../api'

// si queda poca memoria pregunta antes. devuelve false si se prefirio no iniciarlo
export async function startServer(t: TFunction, name: string, ignoreJavaMismatch = false): Promise<boolean> {
  try {
    await api.start(name, { ignoreJavaMismatch })
  } catch (err) {
    if (!(err instanceof ApiError) || err.code !== 'memory.low') throw err
    if (!window.confirm(`${err.message}\n\n${t('detail.lowMemory')}`)) return false
    await api.start(name, { ignoreJavaMismatch, ignoreLowMemory: true })
  }
  return true
}
