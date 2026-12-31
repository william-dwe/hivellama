// The contract is docs/ADMIN.md.
export type ModelType = 'chat' | 'embedding' | 'systemone'

export type Worker = {
  name: string
  state: 'online' | 'draining' | 'offline' | 'never_seen'
  // Everything below is missing for a worker that is never_seen.
  last_seen: string
  address: string
  ollama_version: string
  ram_bytes: number
  free_disk_bytes: number
  limits: { max_memory_bytes: number; max_disk_bytes: number; max_parallel: number }
  installed: { name: string; size: number }[]
  loaded: string[]
}

export type ModelSpec = {
  name: string
  type: ModelType
  workers: string[]
  keep_loaded: boolean
  size_gb: number
}

export type Model = ModelSpec & {
  available: boolean
  assignments: { worker: string; state: string; detail: string }[]
}

export type Overview = {
  version: string
  revision: string
  differs_from_file: boolean
  workers: Worker[]
  models: Model[]
}

export type NewKey = { name: string; key: string }

export class ApiError extends Error {
  status: number
  constructor(message: string, status: number) {
    super(message)
    this.status = status
  }
}

export async function call<T>(key: string, method: string, path: string, body?: unknown, revision?: string): Promise<T> {
  const headers: Record<string, string> = { Authorization: `Bearer ${key}` }
  if (body) headers['Content-Type'] = 'application/json'
  if (revision) headers['If-Match'] = revision
  const res = await fetch(`/hive/api/v1${path}`, {
    method, headers, body: body ? JSON.stringify(body) : undefined, credentials: 'omit', cache: 'no-store',
  })
  if (res.status === 204) return undefined as T
  const reply = await res.json().catch(() => ({}))
  if (!res.ok) throw new ApiError(reply.error?.message ?? `HTTP ${res.status}`, res.status)
  return reply as T
}
