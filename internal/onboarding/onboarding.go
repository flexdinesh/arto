// Package onboarding creates accounts together with what a new account gets:
// a default persona. It is the one definition used by setup (admin), signup
// (account) and the dev seed.
//
// Account creation and onboarding are separate writes in separate services.
// If onboarding fails the account still works: a missing persona can be
// created in Settings (MCP create_artifact says so).
package onboarding

import (
	"context"
	"fmt"

	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/posts"
)

// Service creates and onboards accounts. It is safe for concurrent use.
type Service struct {
	identity *identity.Service
	posts    *posts.Service
}

func New(ids *identity.Service, ps *posts.Service) *Service {
	return &Service{identity: ids, posts: ps}
}

// Setup creates the first account (identity.Service.Setup) with a default
// persona. Errors from Setup are returned unwrapped so callers can match
// identity's errors.
func (s *Service) Setup(ctx context.Context, in identity.SetupInput) (identity.User, error) {
	u, err := s.identity.Setup(ctx, in)
	if err != nil {
		return identity.User{}, err
	}
	if err := s.defaultPersona(ctx, u); err != nil {
		return identity.User{}, fmt.Errorf("onboarding: first admin: %w", err)
	}
	return u, nil
}

// Signup creates a member from a team invitation and a Google account
// (identity.Service.Signup) with a default persona.
// Errors from Signup are returned unwrapped.
func (s *Service) Signup(ctx context.Context, in identity.SignupInput) (identity.User, error) {
	u, err := s.identity.Signup(ctx, in)
	if err != nil {
		return identity.User{}, err
	}
	if err := s.defaultPersona(ctx, u); err != nil {
		return identity.User{}, fmt.Errorf("onboarding: new member: %w", err)
	}
	return u, nil
}

// PasswordSignup creates an account with a password from a team invitation
// (identity.Service.PasswordSignup) with a default persona. Errors from
// PasswordSignup are returned unwrapped.
func (s *Service) PasswordSignup(ctx context.Context, in identity.PasswordSignupInput) (identity.User, error) {
	u, err := s.identity.PasswordSignup(ctx, in)
	if err != nil {
		return identity.User{}, err
	}
	if err := s.defaultPersona(ctx, u); err != nil {
		return identity.User{}, fmt.Errorf("onboarding: new account: %w", err)
	}
	return u, nil
}

func (s *Service) defaultPersona(ctx context.Context, u identity.User) error {
	if _, err := s.posts.EnsureDefaultPersona(ctx, u.ID, u.DisplayName); err != nil {
		return fmt.Errorf("default persona for %s: %w", u.ID, err)
	}
	return nil
}
