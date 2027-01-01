import { test } from 'node:test'
import assert from 'node:assert'
import { ago, fullSeen } from './format.ts'

const MIN = 60_000
const HOUR = 60 * MIN
const DAY = 24 * HOUR

// ago(iso, now): under a minute is "just now"; minutes up to 59; hours up to 47; then days.
test('under a minute reads just now', () => {
  const now = Date.parse('2027-01-02T09:00:00Z')
  assert.equal(ago(new Date(now - 1).toISOString(), now), 'just now')
})

test('a last_seen slightly in the future (clock ahead) reads just now', () => {
  const now = Date.parse('2027-01-02T09:00:00Z')
  assert.equal(ago(new Date(now + 5 * MIN).toISOString(), now), 'just now')
})

test('minutes count only whole minutes: 45 seconds is still just now', () => {
  const now = Date.parse('2027-01-02T09:00:00Z')
  assert.equal(ago(new Date(now - 45_000).toISOString(), now), 'just now')
  assert.equal(ago(new Date(now - 59_999).toISOString(), now), 'just now')
  assert.equal(ago(new Date(now - MIN).toISOString(), now), '1 min ago')
  assert.equal(ago(new Date(now - 5 * MIN - 59_000).toISOString(), now), '5 min ago')
  assert.equal(ago(new Date(now - 59 * MIN - 59_000).toISOString(), now), '59 min ago')
})

test('hours take over from minutes and run up to 47', () => {
  const now = Date.parse('2027-01-02T09:00:00Z')
  assert.equal(ago(new Date(now - 60 * MIN).toISOString(), now), '1 hour ago')
  assert.equal(ago(new Date(now - 90 * MIN).toISOString(), now), '1 hour ago')
  assert.equal(ago(new Date(now - 27 * HOUR).toISOString(), now), '27 hours ago')
  assert.equal(ago(new Date(now - 47 * HOUR).toISOString(), now), '47 hours ago')
  assert.equal(ago(new Date(now - 47 * HOUR - 30 * MIN).toISOString(), now), '47 hours ago')
})

test('days take over after 47 hours (a whole day stays in hours)', () => {
  const now = Date.parse('2027-01-02T09:00:00Z')
  assert.equal(ago(new Date(now - 48 * HOUR).toISOString(), now), '2 days ago')
  assert.equal(ago(new Date(now - 72 * HOUR).toISOString(), now), '3 days ago')
  assert.equal(ago(new Date(now - 72 * HOUR + MIN).toISOString(), now), '2 days ago')
  assert.equal(ago(new Date(now - 7 * DAY).toISOString(), now), '7 days ago')
})

test('singular words for one minute and one hour', () => {
  const now = Date.parse('2027-01-02T09:00:00Z')
  assert.equal(ago(new Date(now - MIN).toISOString(), now), '1 min ago')
  assert.equal(ago(new Date(now - HOUR).toISOString(), now), '1 hour ago')
})

test('hover text is a fixed local date-time shape', () => {
  const iso = new Date(Date.parse('2027-01-02T09:00:00Z')).toISOString()
  // en-GB style: "2 Jan 2027, 09:00"
  const d = new Date(iso)
  const months = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec']
  const pad = (n: number) => String(n).padStart(2, '0')
  const expect = `${d.getDate()} ${months[d.getMonth()]} ${d.getFullYear()}, ${pad(d.getHours())}:${pad(d.getMinutes())}`
  assert.equal(fullSeen(iso), expect)
})
