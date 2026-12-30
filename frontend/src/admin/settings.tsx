import { Button } from "@/components/ui/button"
import { AdminPage } from "./page"
import { settings } from "./schema"

export function Settings() {
  return (
    <AdminPage title="Settings" path="/settings" schema={settings}>
      {({ passwordSignup }) => (
        <section className="settings-section" aria-labelledby="signup-h">
          <header>
            <h2 id="signup-h">Signup</h2>
            <p>
              New accounts are by invitation only. Every server picks up a change within about 15
              seconds.
            </p>
          </header>
          <form className="settings-stack" method="post" action="/admin/settings">
            <div className="field">
              <label className="check">
                <input
                  type="checkbox"
                  name="password_signup"
                  value="on"
                  defaultChecked={passwordSignup}
                  aria-describedby="signup-hint"
                />
                <span>Password signup</span>
              </label>
              <p className="field__hint" id="signup-hint">
                People with an invitation can create an account with an email and password. Existing
                passwords keep working.
              </p>
            </div>
            <Button type="submit" variant="primary">
              Save settings
            </Button>
          </form>
        </section>
      )}
    </AdminPage>
  )
}
