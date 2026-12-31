import type { ModelType } from './api'
import type { IconName } from './icons'

export const TYPES: { type: ModelType; title: string; icon: IconName; about: string }[] = [
  { type: 'chat', title: 'Chat', icon: 'chat', about: 'Conversation and text generation' },
  { type: 'embedding', title: 'Embedding', icon: 'vector', about: 'Turns text into vectors for search' },
  { type: 'systemone', title: 'System One', icon: 'bolt', about: 'Fast decision models' },
]
