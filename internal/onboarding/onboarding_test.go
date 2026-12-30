package onboarding_test

import (
	"context"
	"errors"
	"testing"

	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/onboarding"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/testkit"
)

func personaHandles(t *testing.T, ps *posts.Service, ownerID string) []string {
	t.Helper()
	list, err := ps.Personas(context.Background(), ownerID, true)
	if err != nil {
		t.Fatalf("Personas: %v", err)
	}
	var out []string
	for _, p := range list {
		out = append(out, p.Handle)
	}
	return out
}

func TestSetupAndSignupGiveOneDefaultPersona(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	testkit.EachDeployed(t, func(t *testing.T, env *testkit.Env) {
		o := onboarding.New(env.Identity, env.Posts)

		admin, err := o.Setup(ctx, identity.SetupInput{Email: "ada@example.com", DisplayName: "Ada", Password: testkit.Password, SetupToken: env.SetupToken(t), TeamName: "Crew"})
		if err != nil {
			t.Fatalf("Setup: %v", err)
		}
		if admin.Role != identity.RoleAdmin {
			t.Errorf("admin role = %q, want admin", admin.Role)
		}
		if got := personaHandles(t, env.Posts, admin.ID); len(got) != 1 || got[0] != "ada" {
			t.Errorf("admin personas = %v, want [ada]", got)
		}

		invite := func(email string) string {
			t.Helper()
			_, token, err := env.Identity.InviteToTeam(ctx, admin.ID, env.InstallationTeam(t).ID, email, identity.TeamMember)
			if err != nil {
				t.Fatal(err)
			}
			return token
		}
		member, err := o.Signup(ctx, identity.SignupInput{TeamInvite: invite("bo@example.com"), Google: testkit.Google("bo@example.com", "Bo Li")})
		if err != nil {
			t.Fatalf("Signup: %v", err)
		}
		if got := personaHandles(t, env.Posts, member.ID); len(got) != 1 || got[0] != "bo-li" {
			t.Errorf("member personas = %v, want [bo-li]", got)
		}
		pw, err := o.PasswordSignup(ctx, identity.PasswordSignupInput{
			Email: "pat@example.com", DisplayName: "Pat Doe", Password: testkit.Password, TeamInvite: invite("pat@example.com"),
		})
		if err != nil {
			t.Fatalf("PasswordSignup: %v", err)
		}
		if pw.Role != identity.RoleMember {
			t.Errorf("password signup role = %q, want member", pw.Role)
		}
		if got := personaHandles(t, env.Posts, pw.ID); len(got) != 1 || got[0] != "pat-doe" {
			t.Errorf("password signup personas = %v, want [pat-doe]", got)
		}
	})
}

// Identity's errors pass through unwrapped and onboard nothing.
func TestIdentityErrorsPassThrough(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	testkit.EachDeployed(t, func(t *testing.T, env *testkit.Env) {
		o := onboarding.New(env.Identity, env.Posts)

		if _, err := o.Signup(ctx, identity.SignupInput{TeamInvite: "x", Google: testkit.Google("bo@example.com", "Bo")}); !errors.Is(err, identity.ErrSetupRequired) {
			t.Fatalf("Signup before setup = %v, want ErrSetupRequired", err)
		}
		admin := env.Admin(t, "ada@example.com", "Ada")
		if _, err := env.Identity.ReissueSetupToken(ctx); !errors.Is(err, identity.ErrSetupDone) {
			t.Fatalf("ReissueSetupToken after setup = %v, want ErrSetupDone", err)
		}
		if _, err := o.Setup(ctx, identity.SetupInput{Email: "eve@example.com", DisplayName: "Eve", Password: testkit.Password, TeamName: "Crew"}); !errors.Is(err, identity.ErrSetupDone) {
			t.Fatalf("second Setup = %v, want ErrSetupDone", err)
		}
		if got := personaHandles(t, env.Posts, admin.ID); len(got) != 0 {
			t.Errorf("personas after failed Setup = %v, want none", got)
		}
	})
}
