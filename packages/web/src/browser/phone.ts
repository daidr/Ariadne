import { onScopeDispose, shallowRef } from 'vue'

// Use the host window, not the split pane. A narrow desktop split still has a mouse.
export function usePhoneLayout() {
  const query = window.matchMedia(
    '(max-width: 600px), (pointer: coarse) and (max-width: 960px) and (max-height: 520px)',
  )
  const phone = shallowRef(query.matches)
  const update = () => (phone.value = query.matches)
  query.addEventListener('change', update)
  onScopeDispose(() => query.removeEventListener('change', update))
  return phone
}

export function phoneViewport(width: number, height: number, density: number) {
  return {
    width: Math.max(320, Math.round(width)),
    height: Math.max(240, Math.round(height)),
    dpr: Math.min(4, Math.max(1, density)),
    touch: true,
    mobile: true,
  }
}

export function addressHost(url: string) {
  try {
    return new URL(url).host || url
  } catch {
    return url
  }
}
