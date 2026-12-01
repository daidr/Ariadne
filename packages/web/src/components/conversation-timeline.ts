import { t } from '../i18n'

const MINUTE = 60_000
const DAY = 24 * 60 * MINUTE

type TimedItem = { at: number; message: { id: string } | null }

export interface MessageTimesSnapshot {
  firstId: string | null
  seen: ReadonlySet<string>
  times: ReadonlySet<string>
}

/** Group messages by the time since the last label and the gap since the last message. */
export function messageTimes(items: readonly TimedItem[]) {
  return stableMessageTimes(items).times
}

/**
 * Like `messageTimes`, while preserving labels already assigned to previously loaded
 * messages so prepending earlier pages never pops timestamps in or out of view.
 */
export function stableMessageTimes(
  items: readonly TimedItem[],
  previous?: MessageTimesSnapshot,
): MessageTimesSnapshot {
  const times = new Set<string>()
  const seen = new Set<string>()
  let firstId: string | null = null
  const firstPreservedIndex = previous?.firstId
    ? items.findIndex((item) => item.message?.id === previous.firstId)
    : -1
  let firstPreservedAt = Infinity
  if (firstPreservedIndex !== -1 && previous) {
    for (let i = firstPreservedIndex; i < items.length; i++) {
      const item = items[i]!
      if (item.message && previous.times.has(item.message.id)) {
        firstPreservedAt = item.at
        break
      }
    }
  }

  let label = -Infinity
  let previousAt = -Infinity
  for (let i = 0; i < items.length; i++) {
    const { at, message } = items[i]!
    if (!message) continue
    if (firstId === null) firstId = message.id
    seen.add(message.id)

    if (
      firstPreservedIndex !== -1 &&
      previous &&
      i >= firstPreservedIndex &&
      previous.seen.has(message.id)
    ) {
      if (previous.times.has(message.id)) {
        times.add(message.id)
        label = at
      }
      previousAt = at
      continue
    }

    const gap = at - previousAt > 5 * MINUTE
    const wants = at - label >= 10 * MINUTE || gap
    const crowdedBeforeSeam =
      firstPreservedIndex !== -1 &&
      i < firstPreservedIndex &&
      label !== -Infinity &&
      !gap &&
      firstPreservedAt - at < 5 * MINUTE
    if (wants && !crowdedBeforeSeam) {
      times.add(message.id)
      label = at
    }
    previousAt = at
  }
  return { firstId, seen, times }
}

const calendarDay = (date: Date) => Date.UTC(date.getFullYear(), date.getMonth(), date.getDate())
const two = (value: number) => String(value).padStart(2, '0')

export function messageTime(at: number, now: number) {
  const date = new Date(at)
  const today = new Date(now)
  const days = (calendarDay(today) - calendarDay(date)) / DAY
  const time = `${two(date.getHours())}:${two(date.getMinutes())}`
  if (days === 0) return time
  if (days === 1) return t('message.yesterday', { time })
  if (days === 2) return t('message.dayBeforeYesterday', { time })
  const day = `${two(date.getMonth() + 1)}-${two(date.getDate())}`
  return date.getFullYear() === today.getFullYear()
    ? `${day} ${time}`
    : `${date.getFullYear()}-${day} ${time}`
}
