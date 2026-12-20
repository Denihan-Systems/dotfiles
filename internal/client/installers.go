package client

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// Vendor installers do not inherit credentials, installer URL overrides,
// project settings or shell startup hooks from the invoking process.
func vendorEnv(home, exe string) []string {
	path := "/usr/bin:/bin:/usr/sbin:/sbin"
	if exe != "/bin/bash" && exe != "/bin/sh" {
		path = filepath.Dir(exe) + ":" + path
	}
	return []string{"HOME=" + home, "PATH=" + path, "SHELL=/bin/zsh", "CI=1"}
}
func runVendor(home, exe string, args []string, script []byte, vars []string) error {
	cmd := exec.Command(exe, args...)
	cmd.Dir = home
	cmd.Env = append(vendorEnv(home, exe), vars...)
	cmd.Stdin = bytes.NewReader(script)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s: %w", exe, err)
	}
	return nil
}

const viteScriptSHA = "f201b225fbbecca99e351d92b75f1c1c42d94783c86f7616dcee576fcd6b7dc1"
const passBase = "https://proton.me/download/pass-cli/"

func passAsset(b []byte, platform, arch string) (string, string, error) {
	var manifest struct {
		FormatVersion   int
		PassCliVersions struct {
			Version string
			URLs    map[string]map[string]struct{ URL, Hash string }
		}
	}
	if json.Unmarshal(b, &manifest) != nil || manifest.FormatVersion != 1 {
		return "", "", errors.New("unsupported Proton manifest")
	}
	p := manifest.PassCliVersions
	asset := p.URLs[platform][arch]
	if !stable.MatchString(p.Version) || !validKey(asset.Hash) || asset.URL != passBase+p.Version+"/pass-cli-"+platform+"-"+arch {
		return "", "", errors.New("unexpected Proton release URL or SHA-256")
	}
	return asset.URL, asset.Hash, nil
}

func fetchVerified(url, sha string, max int64, label string) ([]byte, error) {
	data, err := download(url, max, label)
	if err != nil {
		return nil, err
	}
	if digest(data) != sha {
		return nil, errors.New("installer checksum mismatch. Review vendor changes before updating the pin")
	}
	return data, nil
}

func publishExecutable(path string, data []byte) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".standalone-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Chmod(0755)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Link(f.Name(), path)
}

func (e Engine) installStandalone(m migration) error {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		return errors.New("unsupported platform")
	}
	dir := filepath.Dir(m.path)
	root, err := os.OpenRoot(e.Home)
	if err != nil {
		return err
	}
	defer root.Close()
	if err = root.MkdirAll(filepath.Dir(m.spec.path), 0700); err != nil {
		return err
	}
	if err = independentDir(e.Home, dir); err != nil {
		return err
	}
	switch m.label {
	case "vite-plus":
		data, err := fetchVerified("https://vite.plus", viteScriptSHA, 1<<20, "Vite+ installer")
		if err != nil {
			return err
		}
		return runVendor(e.Home, "/bin/bash", nil, data, []string{"VP_NODE_MANAGER=yes"})
	case "mise", "laravel":
		repo, name := "laravel/cli-releases", "laravel-cli-installer.sh"
		vars := []string{"LARAVEL_CLI_NO_MODIFY_PATH=1"}
		if m.label == "mise" {
			repo, name = "jdx/mise", "install.sh"
			vars = []string{"MISE_INSTALL_PATH=" + m.path}
		}
		rel, err := latestRelease(repo)
		if err != nil {
			return err
		}
		data, err := rel.fetch(repo, name, 2<<20)
		if err != nil {
			return err
		}
		return runVendor(e.Home, "/bin/sh", nil, data, vars)
	default:
		x := e.Installers[m.label]
		if m.label == "proton-pass-cli" {
			platform := map[string]string{"darwin": "macos", "linux": "linux"}[runtime.GOOS]
			arch := map[string]string{"arm64": "aarch64", "amd64": "x86_64"}[runtime.GOARCH]
			meta, err := download(passBase+"versions.json", 1<<20, "")
			if err != nil {
				return err
			}
			x.URL, x.SHA256, err = passAsset(meta, platform, arch)
			if err != nil {
				return err
			}
		}
		data, err := fetchVerified(x.URL, x.SHA256, 256<<20, m.spec.command)
		if err != nil {
			return err
		}
		return publishExecutable(m.path, data)
	}
}
func independentDir(home, dir string) error {
	base, err := filepath.EvalSymlinks(home)
	if err != nil {
		return err
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(base, real)
	if err != nil || !filepath.IsLocal(rel) {
		return errors.New("installer destination outside home")
	}
	return nil
}
