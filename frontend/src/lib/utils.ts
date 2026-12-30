import { clsx, type ClassValue } from "clsx"
import { twMerge } from "tailwind-merge"
export function cn(...inputs: ClassValue[]) {
  return twMerge(clsx(inputs))
}

/** A file size rounded for reading, as Go's ui.FileSize. */
export function bytes(n: number) {
  if (n < 1024) return n + " B"
  const unit = n < 1024 ** 2 ? 1 : n < 1024 ** 3 ? 2 : 3
  const amount = n / 1024 ** unit
  return amount.toFixed(amount < 10 ? 1 : 0) + " " + ["B", "KB", "MB", "GB"][unit]
}
