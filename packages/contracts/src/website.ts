import { z } from 'zod';

const WebsiteOriginSchema = z
  .string()
  .max(4096)
  .refine((value) => {
    try {
      const url = new URL(value);
      return ['http:', 'https:'].includes(url.protocol) && url.origin === value;
    } catch {
      return false;
    }
  });

/** Only website origins and rejected icon addresses cross the bridge, never message URLs. */
export const WebsiteFaviconInputSchema = z.object({
  origin: WebsiteOriginSchema,
  rejectedUrls: z.array(z.string().url().max(4096)).max(5).optional(),
});

export const WebsiteFaviconImageSchema = z.object({
  url: z.string().url().max(4096),
  dataUrl: z
    .string()
    .max(350_000)
    .regex(/^data:image\/[a-z0-9.+-]+;base64,[A-Za-z0-9+/=]+$/),
});

/** Pending responses keep queued work alive without holding an IPC request past its deadline. */
export const WebsiteFaviconResultSchema = z.union([
  WebsiteFaviconImageSchema,
  z.object({ status: z.literal('pending') }),
  z.null(),
]);

export type WebsiteFaviconImage = z.infer<typeof WebsiteFaviconImageSchema>;
export type WebsiteFaviconResult = z.infer<typeof WebsiteFaviconResultSchema>;

/** Keeps the page path/query for metadata while rejecting credentials and non-web schemes. */
export const WebsiteTitleInputSchema = z.object({
  url: z
    .string()
    .max(4096)
    .refine((value) => {
      try {
        const url = new URL(value);
        return ['http:', 'https:'].includes(url.protocol) && !url.username && !url.password;
      } catch {
        return false;
      }
    }),
});

export const WebsiteTitleResultSchema = z.union([
  z.object({ title: z.string().min(1).max(300) }),
  z.object({ status: z.literal('pending') }),
  z.null(),
]);

export type WebsiteTitleResult = z.infer<typeof WebsiteTitleResultSchema>;
