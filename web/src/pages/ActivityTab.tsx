import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { api, type ServerEvent } from '../api'
import { ErrorAlert } from '../components/ui'
import { useStream } from '../stream'

export function ActivityTab({ name }: { name: string }) {
  const { t, i18n } = useTranslation()
  const [events, setEvents] = useState<ServerEvent[] | null>(null)
  const [more, setMore] = useState(false)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState<unknown>(null)
  const dateTime = new Intl.DateTimeFormat(i18n.language, { dateStyle: 'short', timeStyle: 'medium' })

  const load = useCallback(
    () =>
      api.events(name).then((page) => {
        setEvents(page.events)
        setMore(page.more)
        setError(null)
      }, setError),
    [name],
  )
  useEffect(() => {
    void load()
  }, [load])

  useStream(name, {
    // uno que llega mientras se pide la lista puede venir tambien en ella
    onEvent: (event) => setEvents((now) => now && (event.id !== 0 && now.some(({ id }) => id === event.id) ? now : [event, ...now])),
    onReconnect: () => void load(),
  })

  async function loadMore(from: ServerEvent[]) {
    setLoading(true)
    try {
      const page = await api.events(name, from.findLast(({ id }) => id !== 0)?.id)
      setEvents((now) => now && [...now, ...page.events.filter((event) => !now.some(({ id }) => id === event.id))])
      setMore(page.more)
    } catch (err) {
      setError(err)
    } finally {
      setLoading(false)
    }
  }

  return (
    <section className="panel">
      <div className="grass-edge" />
      <div className="section">
        <h2>{t('detail.tab.activity')}</h2>
        <p className="muted small" style={{ margin: 0 }}>
          {t('activity.hint')}
        </p>
        <ErrorAlert error={error} />
        {!events && !error && <p className="muted" style={{ margin: 0 }}>{t('common.loading')}</p>}
        {events?.length === 0 && <p className="muted" style={{ margin: 0 }}>{t('activity.empty')}</p>}
        <div className="file-list">
          {events?.map((event) => (
            <div key={event.id || event.time + event.code} className="slot activity-row">
              <time className="muted small" dateTime={event.time}>
                {dateTime.format(new Date(event.time))}
              </time>
              <span>{event.message}</span>
            </div>
          ))}
        </div>
        {events && more && (
          <button type="button" className="btn btn-small" style={{ alignSelf: 'center' }} disabled={loading} onClick={() => void loadMore(events)}>
            {t(loading ? 'common.loading' : 'common.more')}
          </button>
        )}
      </div>
    </section>
  )
}
