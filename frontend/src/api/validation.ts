import { z } from "zod"

// Initialize before importing any schema. Even a caught dynamic-code probe
// generates a securitypolicyviolation under Arto's script-src policy.
z.config({ jitless: true })
