import { z } from "zod"
import { useSession } from "@/api/client"
import type { components } from "@/api/generated"
import { Load } from "@/components/common"
import { SectionSkeleton } from "@/components/skeletons"
import { Alert, refused } from "@/components/form-feedback"
import { Section } from "@/components/section"
import { Button } from "@/components/ui/button"
import { useFormResponse } from "@/form-response"
import { Field, Notice, Setting, SettingsData } from "./shared"

const profile = z.object({
  siteName: z.string(),
  email: z.string(),
  displayName: z.string(),
  notice: z.string(),
  hasPassword: z.boolean(),
  defaultVisibility: z.string(),
  visibilityOptions: z.array(z.object({ value: z.string(), label: z.string(), hint: z.string() })),
  privacyUrl: z.string(),
  termsUrl: z.string(),
}) satisfies z.ZodType<components["schemas"]["ProfileSettings"]>

export function ProfilePage() {
  return (
    <Load query={useSession()} fallback={<SectionSkeleton />}>
      {(session) =>
        session.local ? (
          <Section session={session} area="settings" title="Appearance">
            <Setting id="theme" title="Color theme">
              <div
                className="theme-switch theme-switch--labels"
                role="group"
                aria-label="Color theme"
                data-theme-switch=""
              >
                {["System", "Light", "Dark"].map((label) => (
                  <Button
                    key={label}
                    variant="plain"
                    className="theme-switch__btn"
                    data-theme-set={label.toLowerCase()}
                    aria-pressed={
                      (document.documentElement.dataset.theme ?? "system") === label.toLowerCase()
                    }
                  >
                    {label}
                  </Button>
                ))}
              </div>
            </Setting>
          </Section>
        ) : (
          <SettingsData session={session} path="" schema={profile} title="Profile">
            {(data) => <Profile data={data} />}
          </SettingsData>
        )
      }
    </Load>
  )
}

export function Profile({ data }: { data: z.infer<typeof profile> }) {
  const saved = useFormResponse("profile")
  const password = useFormResponse("password")
  return (
    <>
      <Notice text={data.notice} />
      <Setting
        id="account"
        title="Account"
        description={
          <p id="account-email-hint">
            You can change your display name. Your email address stays the same.
          </p>
        }
      >
        <form method="post" className="settings-stack" action="/settings/profile">
          <Alert text={saved.alert} />
          <Field id="account-email" label="Email">
            <input
              className="input"
              id="account-email"
              type="email"
              value={data.email}
              autoComplete="username"
              readOnly
              aria-describedby="account-email-hint"
            />
          </Field>
          <Field id="display_name" label="Display name" error={saved.errors.display_name}>
            <input
              className="input"
              id="display_name"
              name="display_name"
              defaultValue={saved.values.display_name ?? data.displayName}
              {...refused("display_name", saved.errors.display_name)}
              autoComplete="name"
              required
              maxLength={64}
            />
          </Field>
          <Button type="submit" variant="primary">
            Save profile
          </Button>
        </form>
      </Setting>
      {data.visibilityOptions.length > 0 && (
        <Setting
          id="posts"
          title="Artifacts"
          description={
            <p id="default_visibility-hint">
              This default applies to new artifacts. You can change any artifact’s visibility from
              its page.
            </p>
          }
        >
          <form method="post" className="settings-stack" action="/settings/posts">
            <Field id="default_visibility" label="Default visibility">
              <select
                className="select"
                id="default_visibility"
                name="default_visibility"
                defaultValue={data.defaultVisibility}
                aria-describedby="default_visibility-hint"
              >
                {data.visibilityOptions.map((o) => (
                  <option key={o.value} value={o.value}>
                    {o.label} ({o.hint})
                  </option>
                ))}
              </select>
            </Field>
            <Button type="submit">Save artifact settings</Button>
          </form>
        </Setting>
      )}
      {data.hasPassword && (
        <Setting
          id="password"
          title="Password"
          description={
            <p id="new_password-hint">
              At least 8 characters. A long phrase is easiest to remember.
            </p>
          }
        >
          <form className="settings-stack" method="post" action="/settings/password">
            <Alert text={password.alert} />
            <input type="email" value={data.email} autoComplete="username" readOnly hidden />
            <Field
              id="current_password"
              label="Current password"
              error={password.errors.current_password}
            >
              <input
                className="input"
                type="password"
                id="current_password"
                name="current_password"
                autoComplete="current-password"
                required
                {...refused("current_password", password.errors.current_password)}
              />
            </Field>
            <Field id="new_password" label="New password" error={password.errors.new_password}>
              <input
                className="input"
                type="password"
                id="new_password"
                name="new_password"
                autoComplete="new-password"
                required
                minLength={8}
                maxLength={256}
                {...refused("new_password", password.errors.new_password, "new_password-hint")}
              />
            </Field>
            <Button type="submit">Change password</Button>
          </form>
        </Setting>
      )}
      {(data.privacyUrl || data.termsUrl) && (
        <Setting id="legal" title="Privacy and terms">
          <div className="settings-stack">
            {data.privacyUrl && (
              <p>
                <a href={data.privacyUrl} target="_blank" rel="noreferrer">
                  Privacy policy
                </a>
              </p>
            )}
            {data.termsUrl && (
              <p>
                <a href={data.termsUrl} target="_blank" rel="noreferrer">
                  Terms
                </a>
              </p>
            )}
          </div>
        </Setting>
      )}
    </>
  )
}
