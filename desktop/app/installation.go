package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/egoist/mygo"
	"github.com/flexdinesh/arto/internal/localservice"
)

type installation struct {
	identity string
	name     string
	appID    string
}

func installationFor(identity string) (installation, error) {
	switch identity {
	case "arto":
		return installation{identity: identity, name: "Arto", appID: "io.github.flexdinesh.arto.desktop"}, nil
	case "arto-dev":
		return installation{identity: identity, name: "Arto Dev", appID: "io.github.flexdinesh.arto-dev.desktop"}, nil
	default:
		return installation{}, fmt.Errorf("unknown Arto desktop identity %q", identity)
	}
}

func (i installation) build() localservice.Build {
	return localservice.Build{Identity: i.identity, Version: version, Commit: commit, Protocol: localservice.Protocol}
}

func (i installation) cli(resources string) string {
	if resources == "" {
		return ""
	}
	return filepath.Join(resources, "bin", i.identity)
}

type checkResult struct {
	AppID     string             `json:"appId"`
	Name      string             `json:"name"`
	Scheme    string             `json:"scheme"`
	Resources string             `json:"resources"`
	CLI       string             `json:"cli"`
	Desktop   localservice.Build `json:"desktop"`
	CLIBuild  localservice.Build `json:"cliBuild"`
}

func selfCheck(w io.Writer, app installation) error {
	resources, err := mygo.App.Path(mygo.PathResources)
	if err != nil {
		return err
	}
	info := checkResult{
		AppID: app.appID, Name: app.name, Scheme: app.identity, Resources: resources,
		CLI: app.cli(resources), Desktop: app.build(),
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, info.CLI, "version", "--json").Output()
	if err != nil {
		return fmt.Errorf("check bundled CLI %q: %w", info.CLI, err)
	}
	if err := json.Unmarshal(out, &info.CLIBuild); err != nil {
		return fmt.Errorf("decode bundled CLI version: %w", err)
	}
	if info.CLIBuild.Identity != info.Scheme || info.CLIBuild.Protocol != info.Desktop.Protocol ||
		info.CLIBuild.Version != info.Desktop.Version ||
		(info.Desktop.Commit != "" && info.CLIBuild.Commit != info.Desktop.Commit) {
		return fmt.Errorf("bundled CLI build %+v does not match desktop build %+v", info.CLIBuild, info.Desktop)
	}
	return json.NewEncoder(w).Encode(info)
}
