import { clsx } from "clsx";
import { twMerge } from "tailwind-merge";

/**
 * cn merges conditional class names (clsx) and resolves conflicting
 * Tailwind utility classes (tailwind-merge) — the standard shadcn/ui
 * utility, reused as-is here since every component in this dashboard
 * follows the same composition pattern.
 */
export function cn(...inputs) {
  return twMerge(clsx(inputs));
}
