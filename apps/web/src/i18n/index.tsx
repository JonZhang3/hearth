import { getRouteApi } from "@tanstack/react-router";
import { Fragment, type ReactNode } from "react";
import type { Messages } from "./en";
import type { Locale } from "./locales";

/** Each language is a chunk of its own, so a page only loads the one it shows. */
const catalogs: Record<Locale, () => Promise<{ default: Messages }>> = {
  en: () => import("./en"),
  "zh-CN": () => import("./zh-CN"),
  "zh-TW": () => import("./zh-TW"),
  "zh-HK": () => import("./zh-HK"),
  ja: () => import("./ja"),
};

/** The page for a wrong address has no catalog. */
export const notFoundMessages: Record<Locale, { title: string; home: string }> = {
  en: { title: "Page not found", home: "Go to the home page" },
  "zh-CN": { title: "找不到这个页面", home: "返回首页" },
  "zh-TW": { title: "找不到這個頁面", home: "返回首頁" },
  "zh-HK": { title: "找不到這個頁面", home: "返回首頁" },
  ja: { title: "ページが見つかりません", home: "ホームに戻る" },
};

/** The last page of a sign-in from the app. */
export const returnMessages: Record<Locale, { title: string; text: string }> = {
  en: { title: "Return to Hearth", text: "You can close this page." },
  "zh-CN": { title: "请回到 Hearth", text: "可以关闭这个页面了。" },
  "zh-TW": { title: "請回到 Hearth", text: "可以關閉這個頁面了。" },
  "zh-HK": { title: "請回到 Hearth", text: "可以關閉這個頁面了。" },
  ja: { title: "Hearth に戻ってください", text: "このページは閉じてかまいません。" },
};

export async function loadMessages(locale: Locale) {
  return (await catalogs[locale]()).default;
}

const page = getRouteApi("/$locale");
/** useMessages returns the texts of the page's language. */
export const useMessages = (): Messages => page.useLoaderData();

/** fill puts values in the places of a text that are named in braces. */
export function fill(text: string, values: Record<string, string>) {
  return text.replace(/\{(\w+)\}/g, (_, name) => values[name]);
}

/** fillNodes does the same as fill with elements. */
export function fillNodes(text: string, nodes: Record<string, ReactNode>) {
  // The split leaves the names at the odd places.
  return text
    .split(/\{(\w+)\}/)
    .map((part, place) => <Fragment key={place}>{place % 2 ? nodes[part] : part}</Fragment>);
}

/** Lines shows each line of a text in an element of its own, so that the CSS can join them on some screens. */
export function Lines({ text }: { text: string }) {
  return text.split("\n").map((line) => (
    <span key={line} className="line">
      {line}
    </span>
  ));
}
