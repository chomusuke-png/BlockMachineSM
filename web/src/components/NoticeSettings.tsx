import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { noticeGroups, noticeOn, setNoticeOn } from '../notices'
import { useSession } from '../session'

export function NoticeSettings() {
  const { t } = useTranslation()
  const { admin } = useSession()
  const groups = noticeGroups.filter((group) => admin || !group.admin)
  const read = () => groups.flatMap(({ kinds }) => kinds).map(({ kind }) => kind).filter(noticeOn)
  const [on, setOn] = useState<string[]>(read)

  function toggle(kind: string, value: boolean) {
    setNoticeOn(kind, value)
    setOn(read())
  }

  return (
    <section className="panel">
      <div className="grass-edge" />
      <div className="section">
        <h2>{t('notices.title')}</h2>
        <p className="muted" style={{ margin: 0 }}>
          {t('notices.intro')}
        </p>
        <div className="notice-groups">
          {groups.map(({ title, kinds }) => (
            <div key={title} className="file-list" role="group" aria-label={t(title)}>
              <h3 className="shadow">{t(title)}</h3>
              {kinds.map(({ kind, label, integration }) => (
                <label key={kind} className="slot check integration-row">
                  <input type="checkbox" checked={on.includes(kind)} onChange={(event) => toggle(kind, event.target.checked)} />
                  <span className="connection-name">
                    <strong>{t(label)}</strong>
                    <span className="muted small">{integration ? t('notices.about.integration', { name: t(`${kind}.title`) }) : t(`notices.about.${kind}`)}</span>
                  </span>
                </label>
              ))}
            </div>
          ))}
        </div>
      </div>
    </section>
  )
}
