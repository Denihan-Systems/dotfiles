package client

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/Denihan-Systems/dotfiles/internal/protocol"
	"github.com/Denihan-Systems/dotfiles/internal/terminal"
)

// The two standalone distribution channels without an update subcommand.
// The asset origin, repository and filename are fixed by the client.
type release struct {
	Tag    string `json:"tag_name"`
	Assets []struct{ Name, Digest string }
}

var releaseClient = &http.Client{Timeout: 2 * time.Minute, CheckRedirect: func(req *http.Request, via []*http.Request) error {
	if req.URL.Scheme != "https" || len(via) > 5 {
		return errors.New("invalid release redirect")
	}
	return nil
}}

func download(url string, max int64, label string) (data []byte, err error) {
	meter := terminal.StartDownload(label)
	defer func() { meter.Finish(err == nil) }()
	res, err := releaseClient.Get(url)
	if err != nil {
		return nil, errors.New("cannot fetch release over HTTPS")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("release request returned HTTP %d", res.StatusCode)
	}
	return meter.Read(res, max)
}

var stable = regexp.MustCompile(`^v?([0-9]+\.[0-9]+\.[0-9]+)$`)

func (r release) asset(name string, data []byte) error {
	for _, a := range r.Assets {
		if a.Name == name && a.Digest == "sha256:"+digest(data) {
			return nil
		}
	}
	return errors.New("missing or mismatched publisher SHA-256. Installer rejected")
}
func vendorRelease(home, name string, check, verbose bool) error {
	repo, prefix := "laravel/cli-releases", "Laravel CLI "
	if name == "container" {
		repo, prefix = "apple/container", "container CLI version "
	}
	cmd := exec.Command(name, "--version")
	cmd.Dir = home
	b, err := cmd.Output()
	if err != nil {
		return err
	}
	current, ok := strings.CutPrefix(string(b), prefix)
	fields := strings.Fields(current)
	if !ok || len(fields) == 0 || !stable.MatchString(fields[0]) {
		return errors.New("unexpected CLI version, check PATH and installation method")
	}
	current = strings.TrimPrefix(fields[0], "v")
	clear := terminal.Status(name, check || verbose)
	r, err := latestRelease(repo)
	clear()
	if err != nil {
		return err
	}
	latest := strings.TrimPrefix(r.Tag, "v")
	if check || verbose || protocol.Newer(current, latest) {
		terminal.Say("    %s · installed %s · latest %s", name, current, latest)
	}
	if check || !protocol.Newer(current, latest) {
		return nil
	}
	asset := "laravel-cli-installer.sh"
	if name == "container" {
		asset = "container-" + latest + "-installer-signed.pkg"
	}
	data, err := r.fetch(repo, asset, 256<<20)
	if err != nil {
		return err
	}
	if name == "container" {
		path := filepath.Join(home, "Downloads", asset)
		if err = atomicFile(path, data, false); err != nil {
			return err
		}
		if err = exec.Command("/usr/sbin/pkgutil", "--check-signature", path).Run(); err != nil {
			return errors.New("package signature check failed")
		}
		if err = exec.Command("/usr/bin/open", path).Run(); err != nil {
			return err
		}
		terminal.Say("    Finish the Apple Container update in Installer. Package saved to %s", path)
		return nil
	}
	cmd = exec.Command("/bin/sh")
	cmd.Dir = home
	cmd.Env = append(cmd.Environ(), "LARAVEL_CLI_NO_MODIFY_PATH=1")
	cmd.Stdin = strings.NewReader(string(data))
	if err = terminal.RunCommand(cmd, name, verbose); err != nil {
		return err
	}
	cmd = exec.Command(name, "--version")
	cmd.Dir = home
	b, err = cmd.Output()
	if err != nil || strings.TrimSpace(string(b)) != prefix+latest {
		return errors.New("Laravel installer completed but PATH does not resolve the new release")
	}
	return nil
}

func latestRelease(repo string) (release, error) {
	b, err := download("https://api.github.com/repos/"+repo+"/releases/latest", 2<<20, "")
	if err != nil {
		return release{}, err
	}
	var r release
	if json.Unmarshal(b, &r) != nil || !stable.MatchString(r.Tag) {
		return release{}, errors.New("invalid stable release metadata")
	}
	return r, nil
}
func (r release) fetch(repo, asset string, limit int64) ([]byte, error) {
	data, err := download("https://github.com/"+repo+"/releases/download/"+r.Tag+"/"+asset, limit, asset)
	if err != nil {
		return nil, err
	}
	if err = r.asset(asset, data); err != nil {
		return nil, err
	}
	return data, nil
}
