package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/oauth2"
)

type hostedSession struct {
	Origin    string        `json:"origin"`
	ClientID  string        `json:"client_id"`
	TokenURL  string        `json:"token_url"`
	RevokeURL string        `json:"revoke_url"`
	Token     *oauth2.Token `json:"token"`
}

type hostedSessionFile struct {
	root   *os.Root
	name   string
	origin string
}

// Serialize login, refresh and logout for each origin across CLI processes.
func withHostedSession(ctx context.Context, origin string, create bool, fn func(hostedSessionFile) error) error {
	base, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	dir := filepath.Join(base, identity, "hosted")
	if create {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || !hostedFileOwner(info) || info.Mode().Perm() != 0o700 {
		return errors.New("hosted credential directory must be owned by this user with mode 0700")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	actual, err := root.Stat(".")
	if err != nil {
		return err
	}
	if !os.SameFile(info, actual) {
		return errors.New("hosted credential directory changed during open")
	}
	key := sha256.Sum256([]byte(origin))
	name := hex.EncodeToString(key[:])
	lock, err := openHostedFile(root, name+".lock", os.O_RDWR|os.O_CREATE)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := lockHostedFile(ctx, lock); err != nil {
		return err
	}
	return fn(hostedSessionFile{root: root, name: name + ".json", origin: origin})
}

func lockHostedFile(ctx context.Context, file *os.File) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	wait := time.NewTicker(50 * time.Millisecond)
	defer wait.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("hosted credentials are busy: %w", err)
		}
		switch err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); {
		case err == nil:
			return nil
		case errors.Is(err, syscall.EWOULDBLOCK), errors.Is(err, syscall.EINTR):
		default:
			return err
		}
		select {
		case <-wait.C:
		case <-ctx.Done():
		}
	}
}

func hostedFileOwner(info fs.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(stat.Uid) == os.Geteuid()
}

func openHostedFile(root *os.Root, name string, flags int) (*os.File, error) {
	f, err := root.OpenFile(name, flags|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0o600)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err == nil {
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 || !hostedFileOwner(info) || !ok || stat.Nlink != 1 {
			err = errors.New("hosted credential files must be private regular files owned by this user with mode 0600 and a single hard link")
		}
	}
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

func (f hostedSessionFile) read() (hostedSession, error) {
	file, err := openHostedFile(f.root, f.name, os.O_RDONLY)
	if err != nil {
		return hostedSession{}, err
	}
	defer file.Close()
	var session hostedSession
	if err := readHostedJSON(file, &session); err != nil || session.Origin != f.origin || session.ClientID == "" ||
		!hostedEndpoint(f.origin, session.TokenURL) || !hostedEndpoint(f.origin, session.RevokeURL) || !usableHostedToken(session.Token) {
		return hostedSession{}, errors.New("invalid hosted credentials")
	}
	return session, nil
}

func (f hostedSessionFile) save(session hostedSession) error {
	name := ".session-" + rand.Text()
	file, err := openHostedFile(f.root, name, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err != nil {
		return err
	}
	defer f.root.Remove(name)
	err = json.NewEncoder(file).Encode(session)
	if err == nil {
		err = file.Sync()
	}
	if err := errors.Join(err, file.Close()); err != nil {
		return err
	}
	if err := f.root.Rename(name, f.name); err != nil {
		return err
	}
	return f.sync()
}

func (f hostedSessionFile) remove() error {
	if err := f.root.Remove(f.name); err != nil {
		return err
	}
	return f.sync()
}

func (f hostedSessionFile) sync() error {
	dir, err := f.root.Open(".")
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func readHostedJSON(r io.Reader, value any) error {
	decoder := json.NewDecoder(io.LimitReader(r, (64<<10)+1))
	if err := decoder.Decode(value); err != nil {
		return errors.New("invalid OAuth response")
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) || decoder.InputOffset() > 64<<10 {
		return errors.New("invalid OAuth response")
	}
	return nil
}
