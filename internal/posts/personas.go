package posts

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/flexdinesh/arto/internal/store"
)

// Personas lists the owner's personas, active first, then by name.
// Archived personas are included only if includeArchived.
func (s *Service) Personas(ctx context.Context, ownerID string, includeArchived bool) ([]Persona, error) {
	if err := requireOwner(ownerID); err != nil {
		return nil, err
	}
	query := personaSelect + ` WHERE a.user_id = $1`
	if !includeArchived {
		query += ` AND a.archived_at IS NULL`
	}
	rows, err := s.db.Read.QueryContext(ctx,
		query+` ORDER BY a.archived_at IS NOT NULL, lower(a.name), a.handle`, ownerID)
	if err != nil {
		return nil, fmt.Errorf("posts: query personas: %w", err)
	}
	defer rows.Close()
	var out []Persona
	for rows.Next() {
		a, err := scanPersona(rows)
		if err != nil {
			return nil, fmt.Errorf("posts: scan persona: %w", err)
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("posts: persona rows: %w", err)
	}
	return out, nil
}

// Persona returns the owner's persona by handle, archived or not.
func (s *Service) Persona(ctx context.Context, ownerID, handle string) (Persona, error) {
	if err := requireOwner(ownerID); err != nil {
		return Persona{}, err
	}
	return getPersona(ctx, s.db.Read, ownerID, normalizeHandle(handle))
}

// CreatePersona adds a persona for the owner. A handle the owner already
// uses is ErrConflict.
func (s *Service) CreatePersona(ctx context.Context, ownerID string, in PersonaInput) (Persona, error) {
	if err := requireOwner(ownerID); err != nil {
		return Persona{}, err
	}
	in, err := in.normalize()
	if err != nil {
		return Persona{}, err
	}
	var out Persona
	err = s.db.Tx(ctx, func(tx *store.WriteTx) error {
		if err := s.insertPersona(ctx, tx, ownerID, in, s.clock()); err != nil {
			return err
		}
		out, err = getPersona(ctx, tx, ownerID, in.Handle)
		return err
	})
	if err != nil {
		return Persona{}, err
	}
	return out, nil
}

// UpdatePersona replaces the editable fields of the owner's persona, which may
// rename its handle (ErrConflict if the owner already uses the new one). Posts
// are re-indexed for search when the handle or name changes.
func (s *Service) UpdatePersona(ctx context.Context, ownerID, handle string, in PersonaInput) (Persona, error) {
	if err := requireOwner(ownerID); err != nil {
		return Persona{}, err
	}
	in, err := in.normalize()
	if err != nil {
		return Persona{}, err
	}
	handle = normalizeHandle(handle)
	var out Persona
	err = s.db.Tx(ctx, func(tx *store.WriteTx) error {
		cur, err := getPersona(ctx, tx, ownerID, handle)
		if err != nil {
			return err
		}
		if cur.Handle == in.Handle && cur.Name == in.Name && cur.Brief == in.Brief {
			out = cur
			return nil
		}
		id, err := personaID(ctx, tx, ownerID, handle)
		if err != nil {
			return err
		}
		if in.Handle != cur.Handle {
			if err := handleFree(ctx, tx, ownerID, in.Handle); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, `UPDATE personas SET handle = $1, name = $2, brief = $3, updated_at = $4 WHERE id = $5`,
			in.Handle, in.Name, in.Brief, s.db.TimeArg(s.clock()), id)
		if err != nil {
			return handleTaken(err, in.Handle, "update persona")
		}
		if in.Handle != cur.Handle || in.Name != cur.Name {
			if err := s.index.IndexPersonaTx(ctx, tx, id); err != nil {
				return err
			}
		}
		out, err = getPersona(ctx, tx, ownerID, in.Handle)
		return err
	})
	if err != nil {
		return Persona{}, err
	}
	return out, nil
}

// SetPersonaArchived archives or restores the owner's persona. Archived
// personas keep their posts but cannot be picked for new or moved posts.
func (s *Service) SetPersonaArchived(ctx context.Context, ownerID, handle string, archived bool) (Persona, error) {
	if err := requireOwner(ownerID); err != nil {
		return Persona{}, err
	}
	handle = normalizeHandle(handle)
	var out Persona
	err := s.db.Tx(ctx, func(tx *store.WriteTx) error {
		cur, err := getPersona(ctx, tx, ownerID, handle)
		if err != nil {
			return err
		}
		if cur.Archived == archived {
			out = cur
			return nil
		}
		now := s.clock()
		var at time.Time
		if archived {
			at = now
		}
		_, err = tx.ExecContext(ctx, `UPDATE personas SET archived_at = $1, updated_at = $2 WHERE user_id = $3 AND handle = $4`,
			s.db.TimeArg(at), s.db.TimeArg(now), ownerID, handle)
		if err != nil {
			return fmt.Errorf("posts: archive persona: %w", err)
		}
		out, err = getPersona(ctx, tx, ownerID, handle)
		return err
	})
	if err != nil {
		return Persona{}, err
	}
	return out, nil
}

// DeletePersona removes the owner's persona. A persona with posts, of any
// status, is ErrConflict: archive it instead.
func (s *Service) DeletePersona(ctx context.Context, ownerID, handle string) error {
	if err := requireOwner(ownerID); err != nil {
		return err
	}
	handle = normalizeHandle(handle)
	return s.db.Tx(ctx, func(tx *store.WriteTx) error {
		cur, err := getPersona(ctx, tx, ownerID, handle)
		if err != nil {
			return err
		}
		if cur.PostCount > 0 {
			return fmt.Errorf("%w: persona %q has %d posts; archive it instead", ErrConflict, handle, cur.PostCount)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM personas WHERE user_id = $1 AND handle = $2`, ownerID, handle); err != nil {
			return fmt.Errorf("posts: delete persona: %w", err)
		}
		return nil
	})
}

// EnsureDefaultPersona gives an owner without any persona (archived or not)
// one named name, with a handle derived from it ("me" if nothing usable).
// Otherwise it changes nothing and returns the owner's first persona.
func (s *Service) EnsureDefaultPersona(ctx context.Context, ownerID, name string) (Persona, error) {
	in, err := prepareDefaultPersona(ownerID, name)
	if err != nil {
		return Persona{}, err
	}
	var out Persona
	err = s.db.Tx(ctx, func(tx *store.WriteTx) error {
		var err error
		out, err = s.ensureDefaultPersona(ctx, tx, ownerID, in)
		return err
	})
	if err != nil {
		return Persona{}, err
	}
	return out, nil
}

// EnsureDefaultPersonaTx ensures the default persona within the caller's
// write transaction on this service's database.
func (s *Service) EnsureDefaultPersonaTx(ctx context.Context, tx *store.WriteTx, ownerID, name string) (Persona, error) {
	in, err := prepareDefaultPersona(ownerID, name)
	if err != nil {
		return Persona{}, err
	}
	return s.ensureDefaultPersona(ctx, tx, ownerID, in)
}

func prepareDefaultPersona(ownerID, name string) (PersonaInput, error) {
	if err := requireOwner(ownerID); err != nil {
		return PersonaInput{}, err
	}
	return PersonaInput{Handle: handleFromName(name), Name: name}.normalize()
}

func (s *Service) ensureDefaultPersona(ctx context.Context, tx *store.WriteTx, ownerID string, in PersonaInput) (Persona, error) {
	var handle string
	err := tx.QueryRowContext(ctx, `
		SELECT handle FROM personas WHERE user_id = $1
		ORDER BY archived_at IS NOT NULL, lower(name), handle LIMIT 1`, ownerID).Scan(&handle)
	switch {
	case err == nil:
		return getPersona(ctx, tx, ownerID, handle)
	case !errors.Is(err, sql.ErrNoRows):
		return Persona{}, fmt.Errorf("posts: lookup personas: %w", err)
	}
	if in.Handle, err = freeHandle(ctx, tx, ownerID, in.Handle); err != nil {
		return Persona{}, err
	}
	if err := s.insertPersona(ctx, tx, ownerID, in, s.clock()); err != nil {
		return Persona{}, err
	}
	return getPersona(ctx, tx, ownerID, in.Handle)
}
