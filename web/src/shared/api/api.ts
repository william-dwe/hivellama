// The contract is docs/ADMIN.md.
export type ModelType = 'chat' | 'embedding' | 'systemone'

export type Worker = {
  name: string
  state: 'online' | 'draining' | 'offline' | 'never_seen'
  // Everything below is missing for a worker that is never_seen.
  last_seen: string
  address: string
  version?: string // missing from an older worker
  ollama_version: string
  ram_bytes: number
  free_disk_bytes: number
  free_disk_unknown?: boolean
  downloading: boolean // free disk already lacks a partial model that is not in installed
  // Missing from an older worker. seconds is what the average covers, at most 300.
  // models_percent is the part of it that loaded models take; older workers do not say.
  memory_use?: { average_percent: number; seconds: number; models_percent?: number }
  limits: { max_memory_bytes: number; max_disk_bytes: number; max_parallel: number }
  installed: { name: string; size: number }[]
  loaded: string[]
  in_flight: number // requests the hub has with it now
}

export type ModelSpec = {
  name: string
  type: ModelType
  workers: string[]
  keep_loaded: boolean
  size_gb: number
}

export type ModelDetails = {
  family: string
  parameter_size: string
  quantization: string
  context_length: number
  capabilities: string[] | null
}

export type Strategy = 'fallback' | 'round_robin'
export type Routing = { mode: Strategy; workers: string[] }

export type Model = ModelSpec & {
  details?: ModelDetails
  available: boolean
  assignments: { worker: string; state: string; detail: string }[]
  routing: Routing | null // null: the default
}

export type Overview = {
  version: string
  revision: string
  differs_from_file: boolean
  routing_damaged: boolean
  workers: Worker[]
  models: Model[]
}

// A device waiting to become a worker.
export type Join = { code: string; name: string; address: string; expires_at: string; replaces: boolean; approved: boolean }
export type NewKey = { name: string; key: string }
export type Session = { signed_in: boolean; password_set: boolean }
export type Access = 'inference' | 'viewer'
export type Key = { name: string; key: string; access: Access; enabled: boolean; built_in: boolean }
export type Settings = { session_hours: number; usage_days: number; count_stream_tokens: boolean }

export type Combo = { name: string; models: string[]; strategy: Strategy }
export type Adapters = { combos: Combo[]; vision: { enabled: boolean; models: string[] } }

export type UsageTotal = {
  day: string
  model: string
  worker: string
  key: string
  requests: number
  errors: number
  prompt_tokens: number
  completion_tokens: number
  speed_tokens: number
  speed_ms: number
}
export type UsageRequest = {
  time: string
  model: string
  worker: string
  key: string
  status: number
  duration_ms: number
  generate_ms: number
  prompt_tokens: number
  completion_tokens: number
}
export type Usage = { totals: UsageTotal[]; recent: UsageRequest[] }

export class ApiError extends Error {
  status: number
  constructor(message: string, status: number) {
    super(message)
    this.status = status
  }
}

// The sign-in cookie carries the authority. X-Hive marks a request as ours:
// another site cannot send it.
export async function call<T>(method: string, path: string, body?: unknown, revision?: string): Promise<T> {
  const headers: Record<string, string> = { 'X-Hive': '1' }
  if (body) headers['Content-Type'] = 'application/json'
  if (revision) headers['If-Match'] = revision
  const res = await fetch(`/hive/api/v1${path}`, {
    method, headers, body: body ? JSON.stringify(body) : undefined, credentials: 'same-origin', cache: 'no-store',
  })
  if (res.status === 204) return undefined as T
  const reply = await res.json().catch(() => ({}))
  if (!res.ok) throw new ApiError(reply.error?.message ?? `HTTP ${res.status}`, res.status)
  return reply as T
}
