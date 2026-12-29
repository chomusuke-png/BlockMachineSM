import { useEffect, useState } from 'react'
import { api } from '../api'

// no cambia mientras el panel esta abierto: se pide una vez para todas las tarjetas
let known: Promise<number> | null = null

export function useMachineMemory(): number {
  const [total, setTotal] = useState(0)
  useEffect(() => {
    let current = true
    known ??= api.machine().then((machine) => machine.memoryTotal)
    known.then(
      (bytes) => current && setTotal(bytes),
      () => (known = null),
    )
    return () => {
      current = false
    }
  }, [])
  return total
}
