import type en from './locales/en';
import type adminEn from './locales/admin-en';

export type SharedMessageKey = keyof typeof en;
export type AdminMessageKey = keyof typeof adminEn;
export type MessageKey = SharedMessageKey | AdminMessageKey;
export type SharedMessageCatalog = Record<SharedMessageKey, string>;
export type AdminMessageCatalog = Record<AdminMessageKey, string>;
export type MessageCatalog = Record<MessageKey, string>;
export type PartialMessageCatalog = Partial<Record<MessageKey, string>>;

export interface LocaleMeta {
  /** BCP-47 tag, e.g. 'en', 'zh-CN', 'ja', 'ko', 'de' */
  code: string;
  /** Native display name shown in language selector, e.g. 'English', '简体中文', '日本語' */
  nativeLabel: string;
  /** Optional lazy/eager loader so additional language packs never bloat the initial bundle */
  load: () => Promise<PartialMessageCatalog> | PartialMessageCatalog;
}

export type TemplateVars = Record<string, string | number>;
