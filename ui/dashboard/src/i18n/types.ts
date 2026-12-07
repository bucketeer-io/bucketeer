export enum Language {
  JAPANESE = 'ja',
  ENGLISH = 'en'
}

export type Namespace =
  | 'ai-chat'
  | 'common'
  | 'auth'
  | 'form'
  | 'holdout'
  | 'table'
  | 'message'
  | 'backend'
  | 'scheduled-changes';
