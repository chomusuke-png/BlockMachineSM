import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { api, type AuditEntry, type AuditFilter } from '../api'
import { ErrorAlert } from '../components/ui'

const kinds = ['server', 'player', 'addon', 'file', 'world', 'backup', 'task', 'user', 'account', 'program']

const everything: AuditFilter = { user: '', instance: '', kind: '', failed: false }

export function AuditPage() {
  const { t } = useTranslation()
  const [filter, setFilter] = useState(everything)
  const [options, setOptions] = useState<{ users: string[]; instances: string[] }>({ users: [], instances: [] })
  // con que filtro se pidieron, para no mostrar los del anterior
  const [shown, setShown] = useState<{ filter: AuditFilter; entries: AuditEntry[]; more: boolean } | null>(null)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState<unknown>(null)

  useEffect(() => {
    let current = true
    api.audit(filter).then(
      ({ entries, more, users = [], instances = [] }) => {
        if (!current) return
        setShown({ filter, entries, more })
        setOptions({ users, instances })
        setError(null)
      },
      (err) => current && setError(err),
    )
    return () => {
      current = false
    }
  }, [filter])

  async function loadMore(from: NonNullable<typeof shown>) {
    setLoading(true)
    try {
      const { entries, more } = await api.audit(from.filter, from.entries.at(-1)?.id)
      setShown((now) => (now === from ? { ...from, entries: [...from.entries, ...entries], more } : now))
    } catch (err) {
      setError(err)
    } finally {
      setLoading(false)
    }
  }

  const change = (part: Partial<AuditFilter>) => setFilter((now) => ({ ...now, ...part }))
  const ready = shown?.filter === filter ? shown : null

  return (
    <>
      <header className="page-header">
        <div>
          <h1 className="page-title">{t('audit.title')}</h1>
          <p className="muted shadow" style={{ margin: '4px 0 0' }}>
            {t('audit.subtitle')}
          </p>
        </div>
      </header>
      <ErrorAlert error={error} />
      <section className="panel">
        <div className="grass-edge" />
        <div className="section">
          <div className="audit-filters">
            <Choice id="audit-user" label={t('audit.user')} value={filter.user} onChange={(user) => change({ user })} all={t('audit.all')} options={options.users.map((name) => [name, name])} />
            <Choice id="audit-server" label={t('audit.server')} value={filter.instance} onChange={(instance) => change({ instance })} all={t('audit.all')} options={options.instances.map((name) => [name, name])} />
            <Choice id="audit-kind" label={t('audit.kind')} value={filter.kind} onChange={(kind) => change({ kind })} all={t('audit.allKinds')} options={kinds.map((kind) => [kind, t(`audit.kind.${kind}`)])} />
            <Choice id="audit-result" label={t('audit.result')} value={filter.failed ? 'failed' : ''} onChange={(value) => change({ failed: value !== '' })} all={t('audit.allKinds')} options={[['failed', t('audit.failedOnly')]]} />
          </div>
          {!ready && !error && <p className="muted" style={{ margin: 0 }}>{t('common.loading')}</p>}
          {ready?.entries.length === 0 && (
            <p className="muted" style={{ margin: 0 }}>
              {t(Object.values(filter).some(Boolean) ? 'audit.emptyFilter' : 'audit.empty')}
            </p>
          )}
          <div className="file-list">
            {ready?.entries.map((entry) => <Row key={entry.id} entry={entry} />)}
          </div>
          {ready?.more && (
            <button type="button" className="btn btn-small" style={{ alignSelf: 'center' }} disabled={loading} onClick={() => void loadMore(ready)}>
              {t(loading ? 'common.loading' : 'common.more')}
            </button>
          )}
        </div>
      </section>
    </>
  )
}

interface ChoiceProps {
  id: string
  label: string
  value: string
  onChange: (value: string) => void
  all: string
  options: string[][]
}

function Choice({ id, label, value, onChange, all, options }: ChoiceProps) {
  return (
    <div className="form-row">
      <label htmlFor={id}>{label}</label>
      <select id={id} className="field" value={value} onChange={(event) => onChange(event.target.value)}>
        <option value="">{all}</option>
        {options.map(([key, text]) => (
          <option key={key} value={key}>
            {text}
          </option>
        ))}
      </select>
    </div>
  )
}

function Row({ entry }: { entry: AuditEntry }) {
  const { t, i18n } = useTranslation()
  const dateTime = new Intl.DateTimeFormat(i18n.language, { dateStyle: 'short', timeStyle: 'medium' })
  const who = entry.username || t(entry.ip ? 'audit.unknown' : 'audit.console')
  // de un rol se guarda el nombre interno de cada permiso
  const detail = entry.action.startsWith('user.role_')
    ? entry.detail?.split(', ').map((id) => t(`perm.${id}`)).join(', ')
    : entry.detail
  const about = [entry.target, detail, entry.changes?.map((change) => t(`audit.change.${change}`, { defaultValue: change })).join(', ')].filter(Boolean).join(' · ')

  return (
    <div className="slot audit-row">
      <span className="muted small audit-when">
        <time dateTime={entry.time}>{dateTime.format(new Date(entry.time))}</time>
        {entry.ip && <span>{entry.ip}</span>}
      </span>
      <span className="audit-what">
        <span>
          <strong className={entry.username ? undefined : 'muted'}>{who}</strong> {t(`audit.action.${entry.action}`)}
          {entry.instance && <span className="mono-aqua"> {entry.instance}</span>}
        </span>
        {about && <span className="muted small">{about}</span>}
        {entry.error && <span className="small audit-failed">{t('audit.failed', { error: entry.error })}</span>}
      </span>
    </div>
  )
}
