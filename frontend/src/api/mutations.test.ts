import { afterEach, expect, it, vi } from "vitest"
import { createNavigationClient } from "./navigation"
import { postForm } from "./client"

afterEach(() => vi.unstubAllGlobals())

it.each([401, 409, 422])("handles a %i write response without replay", async (status) => {
  const end = vi.fn()
  const client = createNavigationClient(end)
  const fields = new URLSearchParams({ version: "1", title: "A & B" })
  const fetch = vi.fn().mockResolvedValue(Response.json({ version: 2 }, { status }))
  vi.stubGlobal("fetch", fetch)
  const path = "/_/api/v1/artifacts/abc/metadata"
  const mutation = client.getMutationCache().build(client, {
    mutationFn: () => postForm(path, fields),
  })
  const result = mutation.execute(undefined)
  if (status === 401) {
    await expect(result).rejects.toMatchObject({ status })
    expect(end).toHaveBeenCalledOnce()
  } else {
    const response = await result
    expect(response.status).toBe(status)
    expect(await response.json()).toEqual({ version: 2 })
    expect(end).not.toHaveBeenCalled()
  }
  expect(fetch).toHaveBeenCalledOnce()
  expect(fetch).toHaveBeenCalledWith(
    path,
    expect.objectContaining({
      body: fields,
      method: "POST",
      credentials: "same-origin",
      mode: "same-origin",
      cache: "no-store",
      redirect: "error",
    }),
  )
  client.clear()
})
