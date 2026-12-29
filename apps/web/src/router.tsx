import { createRouter } from "@tanstack/react-router";
import { routeTree } from "./routeTree.gen";

export function getRouter() {
  return createRouter({
    routeTree,
    // The pages of the documentation change without a reload, and each starts at its top.
    scrollRestoration: true,
    scrollRestorationBehavior: "instant",
  });
}
