// Package desktopnotify delivers notifications through an installed desktop's
// native identity. The local user service owns the backend's lifetime.
package desktopnotify

import (
	"context"
	"regexp"
)

type Installation struct {
	Identity, Name, AppID, Executable, Launcher string
}

type Notice struct {
	ArtifactID, Title string
}

type Permission string

const (
	Unavailable      Permission = "unavailable"
	Denied           Permission = "denied"
	Prompt           Permission = "prompt"
	Authorized       Permission = "authorized"
	ManagedByDesktop Permission = "managed-by-desktop"
)

type Backend interface {
	Permission(context.Context) (Permission, error)
	Request(context.Context) (Permission, error)
	Show(context.Context, Notice) error
	Clear(context.Context) error
	Close()
}

var artifactIDPattern = regexp.MustCompile(`^[a-z0-9]{1,64}$`)

func validArtifactID(id string) bool { return artifactIDPattern.MatchString(id) }
