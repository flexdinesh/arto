package localinstall

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/flexdinesh/arto/internal/config"
	"github.com/flexdinesh/arto/internal/localservice"
	"github.com/flexdinesh/arto/internal/store"
)

func (i Installer) recover(ctx context.Context, s *state) error {
	p := s.Pending
	if p == nil {
		return nil
	}
	r := p.Next
	if r == nil {
		r = s.Current
	}
	l := installLayout(i.Home, i.Build.Identity, r.Desktop)
	reg, err := newDesktopRegistration(i.Home, i.Build.Identity, l.app)
	if err != nil && l.desktop {
		return err
	}
	return i.maintain(ctx, l, r, func(service *localservice.Maintenance) error {
		if p.Keep {
			skillErr := i.removeLegacySkills()
			return errors.Join(skillErr, finish(l, s, r))
		}
		if err := service.Stop(); err != nil {
			return err
		}
		if p.Next == nil {
			return i.remove(ctx, l, s, reg, service)
		}
		return i.failActivation(ctx, l, s, reg, service, nil)
	})
}

func (i Installer) failActivation(ctx context.Context, l layout, s *state, reg desktopRegistration, service *localservice.Maintenance, cause error) error {
	if !service.DataLocked() {
		if err := service.Stop(); err != nil {
			return errors.Join(cause, err)
		}
	}
	p := s.Pending
	r := p.Next
	var actual int
	db, inspectErr := localDatabase(r.Paths.DataDir)
	// A Postgres schema cannot be inspected or restored from a snapshot.
	postgres := inspectErr == nil && db == ""
	switch {
	case inspectErr != nil:
		db = filepath.Join(r.Paths.DataDir, config.DefaultSQLitePath)
	case !postgres:
		actual, inspectErr = store.InspectSQLiteSchema(ctx, db)
	}
	live, err := appDigest(l.app, false)
	if err != nil {
		return errors.Join(cause, err)
	}
	if live != recordDigest(s.Current) && live != r.AppDigest {
		return errors.Join(cause, fmt.Errorf("application at %s no longer matches the activation journal", l.app))
	}
	// A failed read cannot establish that the previous binary can open the
	// database. Keep the candidate if it was already placed on disk.
	keep := live == r.AppDigest && s.Current != nil && (postgres || inspectErr != nil || actual > s.Current.Schema)
	if keep {
		if cause == nil {
			// An interruption may have completed migration but not restarted
			// the previously running service.
			cause = i.activate(ctx, l, s, reg, service)
		}
		p.Keep = true
		if err := s.save(l.root); err != nil {
			return errors.Join(cause, err)
		}
		skillErr := i.removeLegacySkills()
		finishErr := finish(l, s, r)
		if postgres {
			return errors.Join(cause, skillErr, finishErr)
		}
		if cause != nil || inspectErr != nil {
			return errors.Join(recoveryError(db, r.Build.Version, actual, errors.Join(cause, inspectErr)), skillErr, finishErr)
		}
		return errors.Join(skillErr, finishErr)
	}
	if s.Current == nil {
		if err := i.removeIntegrations(ctx, l, reg, service); err != nil {
			return errors.Join(cause, err)
		}
	}
	if err := placeApp(l, s.Current, p, s.Current); err != nil {
		return errors.Join(cause, err)
	}
	if s.Current != nil {
		if l.desktop {
			if err := reg.Install(ctx); err != nil {
				return errors.Join(cause, err)
			}
		}
		if p.Restart {
			if err := service.UseBuild(s.Current.Build); err != nil {
				return errors.Join(cause, err)
			}
			if err := service.Register(); err != nil {
				return errors.Join(cause, err)
			}
			if err := startVersion(service, s.Current); err != nil {
				// The compatible files are already restored. The journal
				// remains until the recovery can restore the service too.
				return errors.Join(cause, fmt.Errorf("restart restored Arto %s: %w", s.Current.Build.Version, err))
			}
		}
		if cause != nil {
			cause = fmt.Errorf("restored Arto %s: %w", s.Current.Build.Version, cause)
		}
	}
	return errors.Join(cause, finish(l, s, s.Current))
}

func (i Installer) Uninstall(ctx context.Context) error {
	if err := i.valid(); err != nil {
		return err
	}
	root := localservice.InstallRoot(i.Home, i.Build.Identity)
	if _, err := os.Lstat(root); errors.Is(err, fs.ErrNotExist) {
		fmt.Fprintln(i.Out, "Arto is already uninstalled.")
		return nil
	}
	return i.locked(func(s *state) error {
		if err := i.recover(ctx, s); err != nil {
			return err
		}
		r := s.Current
		if r == nil {
			fmt.Fprintln(i.Out, "Arto is already uninstalled.")
			return nil
		}
		l := installLayout(i.Home, i.Build.Identity, r.Desktop)
		if err := checkApp(l.app, r); err != nil {
			return err
		}
		reg, err := newDesktopRegistration(i.Home, i.Build.Identity, l.app)
		if err != nil && l.desktop {
			return err
		}
		return i.maintain(ctx, l, r, func(service *localservice.Maintenance) error {
			stage, err := os.MkdirTemp(filepath.Dir(l.app), ".arto-activation-")
			if err != nil {
				return err
			}
			if err := syncDir(filepath.Dir(stage)); err != nil {
				_ = os.Remove(stage)
				return err
			}
			s.Pending = &transaction{Stage: filepath.Base(stage)}
			if err := s.save(l.root); err != nil {
				return err
			}
			if err := service.Stop(); err != nil {
				return err
			}
			return i.remove(ctx, l, s, reg, service)
		})
	})
}

func (i Installer) remove(ctx context.Context, l layout, s *state, reg desktopRegistration, service *localservice.Maintenance) error {
	r := s.Current
	live, err := appDigest(l.app, false)
	if err != nil {
		return err
	}
	if live != "" && live != r.AppDigest {
		return fmt.Errorf("application at %s no longer matches the uninstall journal", l.app)
	}
	if err := i.removeIntegrations(ctx, l, reg, service); err != nil {
		return err
	}
	if err := placeApp(l, r, s.Pending, nil); err != nil {
		return err
	}
	skillErr := i.removeLegacySkills()
	if err := finish(l, s, nil); err != nil {
		return errors.Join(skillErr, err)
	}
	fmt.Fprintf(i.Out, "Uninstalled Arto %s. Data and backups kept at %s.\n", r.Build.Version, r.Paths.DataDir)
	return skillErr
}

func (i Installer) removeIntegrations(ctx context.Context, l layout, reg desktopRegistration, service *localservice.Maintenance) error {
	if err := service.Remove(); err != nil {
		return err
	}
	if l.desktop {
		if err := reg.Remove(ctx); err != nil {
			return err
		}
	}
	return l.removeLink()
}

func stagePath(l layout, p *transaction) string {
	return filepath.Join(filepath.Dir(l.app), p.Stage)
}

// placeApp is idempotent if the last activation stopped on either side of
// the rename (or after cleanup). Only the two recorded payloads are moved.
func placeApp(l layout, old *record, p *transaction, want *record) error {
	stage := stagePath(l, p)
	if err := installDir(stage, false); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	side := stagedApp(l, stage)
	live, err := appDigest(l.app, false)
	if err != nil {
		return err
	}
	staged, err := appDigest(side, false)
	if err != nil {
		return err
	}
	oldDigest, nextDigest := recordDigest(old), recordDigest(p.Next)
	if (live != oldDigest && live != nextDigest) ||
		(staged != "" && staged != oldDigest && staged != nextDigest) {
		return errors.New("installation journal does not match the applications on disk")
	}
	target := recordDigest(want)
	switch {
	case live == target:
		return nil
	case staged != target:
		return errors.New("the staged application needed for recovery is missing")
	case live == "":
		err = os.Rename(side, l.app)
	case staged == "":
		err = os.Rename(l.app, side)
	default:
		err = exchangeApps(l.app, side)
	}
	if err != nil {
		return fmt.Errorf("activate application atomically at %s: %w", l.app, err)
	}
	return errors.Join(syncDir(stage), syncDir(filepath.Dir(l.app)))
}

func finish(l layout, s *state, current *record) error {
	if err := checkApp(l.app, current); err != nil {
		return err
	}
	stage := stagePath(l, s.Pending)
	if err := os.RemoveAll(stage); err != nil {
		return err
	}
	if err := syncDir(filepath.Dir(stage)); err != nil {
		return err
	}
	s.Current, s.Pending = current, nil
	return s.save(l.root)
}
