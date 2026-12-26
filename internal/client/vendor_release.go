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

// Only the bundled catalog supplies release origins and asset names.
type githubSource struct {
	Repo, Asset, Kind string
	VersionPrefix     string `toml:"version_prefix"`
	Env               []string
	PathEnv           string `toml:"path_env"`
}

func (s githubSource) assetName(tag string) string {
	return strings.ReplaceAll(s.Asset, "{version}", strings.TrimPrefix(tag, "v"))
}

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

func (c softwareCatalog) vendorRelease(home, name string, check, verbose bool) error {
	exe := name
	name = filepath.Base(exe)
	source := c.GitHub[name]
	if source == nil || source.VersionPrefix == "" {
		return fmt.Errorf("missing release definition for %s", name)
	}
	repo, prefix := source.Repo, source.VersionPrefix
	cmd := exec.Command(exe, "--version")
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
	asset := source.assetName(r.Tag)
	data, err := r.fetch(repo, asset, 256<<20)
	if err != nil {
		return err
	}
	if source.Kind == "signed-pkg" {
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
		terminal.Say("    Finish the %s update in Installer. Package saved to %s", name, path)
		return nil
	}
	cmd = exec.Command("/bin/sh")
	cmd.Dir = home
	cmd.Env = append(cmd.Environ(), source.Env...)
	cmd.Stdin = strings.NewReader(string(data))
	if err = terminal.RunCommand(cmd, name, verbose); err != nil {
		return err
	}
	cmd = exec.Command(exe, "--version")
	cmd.Dir = home
	b, err = cmd.Output()
	if err != nil || strings.TrimSpace(string(b)) != prefix+latest {
		return fmt.Errorf("%s installer completed but PATH does not resolve the new release", name)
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
