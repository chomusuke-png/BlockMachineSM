import { integrations } from './integrations'

export interface NoticeKind {
  kind: string
  label: string
  // si es de una integracion
  integration?: boolean
}

const own = (...kinds: string[]): NoticeKind[] => kinds.map((kind) => ({ kind, label: `notices.kind.${kind}` }))

export const noticeGroups: { title: string; kinds: NoticeKind[]; admin?: boolean }[] = [
  { title: 'notices.group.servers', kinds: own('started', 'crashed', 'install') },
  { title: 'notices.group.backups', kinds: own('backup', 'tasks') },
  {
    title: 'integrations.title',
    kinds: Object.entries(integrations).flatMap(([id, item]) => (item?.notice ? [{ kind: id, label: `${id}.notice.setting`, integration: true }] : [])),
  },
  { title: 'notices.group.program', kinds: own('update', 'disk'), admin: true },
]

const storageKey = 'msm.noticesOff'

function turnedOff(): string[] {
  try {
    const saved: unknown = JSON.parse(localStorage.getItem(storageKey) ?? '[]')
    return Array.isArray(saved) ? saved : []
  } catch {
    return []
  }
}

export function noticeOn(kind: string): boolean {
  return !turnedOff().includes(kind)
}

export function setNoticeOn(kind: string, on: boolean) {
  const others = turnedOff().filter((item) => item !== kind)
  localStorage.setItem(storageKey, JSON.stringify(on ? others : [...others, kind]))
}
