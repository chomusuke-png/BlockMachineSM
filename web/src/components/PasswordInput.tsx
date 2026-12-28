import { type ComponentProps, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { PixelIcon } from './PixelIcon'

export function PasswordInput(props: Omit<ComponentProps<'input'>, 'type' | 'className'>) {
  const { t } = useTranslation()
  const [shown, setShown] = useState(false)
  return (
    <span className="password-field">
      <input {...props} type={shown ? 'text' : 'password'} className="field" autoCapitalize="none" spellCheck={false} />
      <button type="button" className="copy-button" aria-label={t('password.show')} aria-pressed={shown} title={t(shown ? 'password.hide' : 'password.show')} onClick={() => setShown(!shown)}>
        <PixelIcon name={shown ? 'eye' : 'eye-closed'} />
      </button>
    </span>
  )
}
