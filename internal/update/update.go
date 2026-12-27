// Package update checks and installs standalone lazydb releases on explicit request.
package update

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"runtime"
	"time"

	"golang.org/x/mod/semver"
)

// Set by make dist only. A stable module version can also come from go install.
var standalone string

const (
	releases = "https://github.com/LeAlencar/lazydb/releases"
	manual   = "use your original package manager or build method, or install a verified archive from " + releases + "/latest manually"
)

type Result struct {
	Current  string `json:"current_version"`
	Latest   string `json:"latest_version"`
	Asset    string `json:"asset"`
	Status   string `json:"status"`
	NextStep string `json:"next_step,omitempty"`
}

type platform struct {
	os, arch string
}

func (p platform) marker(version string) string {
	return "lazydb-standalone/" + version + "/" + p.os + "-" + p.arch + "/"
}

func (p platform) archive(version string) string {
	ext := ".tar.gz"
	if p.os == "windows" {
		ext = ".zip"
	}
	return "lazydb_" + version + "_" + p.os + "_" + p.arch + ext
}

func stable(v string) bool {
	return len(v) <= 64 && semver.IsValid(v) && semver.Canonical(v) == v && semver.Prerelease(v) == ""
}

// Run is the only entry point. Neither the repository nor the executable
// destination can be selected through a flag, configuration or a release body.
func Run(ctx context.Context, current string, apply bool) (Result, error) {
	p := platform{runtime.GOOS, runtime.GOARCH}
	if !stable(current) || standalone != p.marker(current) {
		return Result{}, errors.New("update requires a stable standalone release. Please " + manual)
	}
	if (p.os != "linux" && p.os != "darwin" && p.os != "windows") || (p.arch != "amd64" && p.arch != "arm64") {
		return Result{}, errors.New("unsupported platform. Please " + manual)
	}
	return p.run(ctx, current, apply, installedBinary(), nil)
}

func (p platform) run(ctx context.Context, current string, apply bool, target *installation, transport http.RoundTripper) (Result, error) {
	fallback := ""
	switch {
	case p.os == "windows":
		fallback = "Windows supports checks only. Close running copies of lazydb.exe and " + manual
	case target == nil:
		fallback = "Automatic replacement requires a user-owned standalone lazydb in ~/bin or ~/.local/bin. Please " + manual
	}
	if apply && fallback != "" {
		return Result{}, errors.New(fallback)
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	client := &http.Client{Transport: transport, CheckRedirect: redirect}
	release, err := p.latest(ctx, client)
	if err != nil {
		return Result{}, err
	}
	result := Result{Current: current, Latest: release.tag, Asset: release.archive.Name}
	switch semver.Compare(release.tag, current) {
	case -1:
		return Result{}, fmt.Errorf("refusing to downgrade lazydb from %s to %s", current, release.tag)
	case 0:
		result.Status = "current"
		return result, nil
	}
	if !apply {
		result.Status = "available"
		result.NextStep = "Run lazydb update --apply to install the latest stable release."
		if fallback != "" {
			result.NextStep = fallback
		}
		return result, nil
	}
	data, err := release.download(ctx, client)
	if err != nil {
		return Result{}, err
	}
	binary, err := p.unpack(ctx, data, release.tag)
	if err != nil {
		return Result{}, err
	}
	if err := target.replace(ctx, binary); err != nil {
		return Result{}, err
	}
	result.Status = "updated"
	return result, nil
}
