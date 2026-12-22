import type en from './locales/en';

export type MessageKey = keyof typeof en;
export type MessageCatalog = Record<MessageKey, string>;

export interface LocaleMeta {
  /** BCP-47 tag, e.g. 'en', 'zh-CN', 'ja', 'ko', 'de' */
  code: string;
  /** Native display name shown in language selector, e.g. 'English', '简体中文', '日本語' */
  nativeLabel: string;
  /** Optional lazy/eager loader so additional language packs never bloat the initial bundle */
  load: () => Promise<MessageCatalog> | MessageCatalog;
}

export type TemplateVars = Record<string, string | number>;
