import type { ModelType, Worker } from '../../shared/api/api'
import type { IconName } from '../../shared/ui/icons'

export const TYPES: { type: ModelType; title: string; icon: IconName; about: string }[] = [
  { type: 'chat', title: 'Chat', icon: 'chat', about: 'Conversation and text generation' },
  { type: 'embedding', title: 'Embedding', icon: 'vector', about: 'Turns text into vectors for search' },
  { type: 'systemone', title: 'System One', icon: 'bolt', about: 'Fast decision models' },
]

export const deletes = (workers: string[]) =>
  'These workers delete their downloaded copy of this model after their ' +
  `--keep-unused time (10 minutes unless changed): ${workers.join(', ')}.`

// Ollama's implicit tag: "x" and "x:latest" are the same model.
export const canonical = (name: string) => (name.slice(name.lastIndexOf('/') + 1).includes(':') ? name : `${name}:latest`)

export const sameModel = (a: string, b: string) => canonical(a) === canonical(b)

// The copy a worker has on disk, or had when last seen.
export const copyOn = (w: Worker | undefined, model: string) => w?.installed?.find(i => sameModel(i.name, model))

// A name may hold ":" and "/", so it is encoded in the address.
export const modelAddress = (name: string) => `#/model/${encodeURIComponent(name)}`

// Names with a slash come from elsewhere than Ollama's library.
export const benchmarks = (name: string) =>
  name.includes('/') ? '' : `https://ollama.com/library/${encodeURIComponent(name.split(':')[0])}`

export const context = (tokens: number) => `${Math.round(tokens / 1024)}k`
