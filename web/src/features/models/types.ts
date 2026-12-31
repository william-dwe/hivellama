import type { ModelType } from '../../shared/api/api'
import type { IconName } from '../../shared/ui/icons'

export const TYPES: { type: ModelType; title: string; icon: IconName; about: string }[] = [
  { type: 'chat', title: 'Chat', icon: 'chat', about: 'Conversation and text generation' },
  { type: 'embedding', title: 'Embedding', icon: 'vector', about: 'Turns text into vectors for search' },
  { type: 'systemone', title: 'System One', icon: 'bolt', about: 'Fast decision models' },
]

export const deletes = (workers: string[]) =>
  'These workers delete their downloaded copy of this model after their ' +
  `--keep-unused time (10 minutes unless changed): ${workers.join(', ')}.`
