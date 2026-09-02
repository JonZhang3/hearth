import { z } from 'zod';

export const DesktopLocaleSchema = z.enum(['en', 'zh-CN', 'zh-TW', 'zh-HK', 'ja']);
export type DesktopLocale = z.infer<typeof DesktopLocaleSchema>;
