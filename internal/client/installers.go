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
	"slices"
	"strings"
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

// A versioned JSON manifest indexes executable URLs and digests by OS and
// architecture. Never trust a URL outside the catalog's exact asset template.
type binaryManifest struct {
	URL, Key, Asset string
	OS, Arch        map[string]string
}

func (m binaryManifest) resolve(b []byte, goos, goarch string) (string, string, error) {
	platform, arch := m.OS[goos], m.Arch[goarch]
	var doc map[string]json.RawMessage
	var format int
	var entry struct {
		Version string
		URLs    map[string]map[string]struct{ URL, Hash string }
	}
	if platform == "" || arch == "" || json.Unmarshal(b, &doc) != nil ||
		json.Unmarshal(doc["formatVersion"], &format) != nil || format != 1 ||
		json.Unmarshal(doc[m.Key], &entry) != nil || !stable.MatchString(entry.Version) {
		return "", "", errors.New("unsupported release manifest or platform")
	}
	asset := entry.URLs[platform][arch]
	expected := strings.NewReplacer("{version}", entry.Version, "{os}", platform, "{arch}", arch).Replace(m.Asset)
	if !validKey(asset.Hash) || asset.URL != expected {
		return "", "", errors.New("unexpected release URL or SHA-256")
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
	if err = root.MkdirAll(filepath.Dir(m.spec.Path), 0700); err != nil {
		return err
	}
	if err = independentDir(e.Home, dir); err != nil {
		return err
	}
	if argv := helperArgs(e.Home, m.spec.Install); len(argv) > 0 {
		return runVendor(e.Home, argv[0], argv[1:], nil, nil)
	}
	if m.spec.Script != "" {
		data, err := fetchVerified(m.spec.URL, m.spec.SHA256, 1<<20, m.label+" installer")
		if err != nil {
			return err
		}
		// Include the destination last so installers can detect PATH coverage
		// without rewriting shell profiles or shadowing system utilities.
		vars := append([]string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin:" + dir}, m.spec.Env...)
		return runVendor(e.Home, "/bin/"+m.spec.Script, nil, data, vars)
	}
	if source := m.spec.github; source != nil {
		rel, err := latestRelease(source.Repo)
		if err != nil {
			return err
		}
		data, err := rel.fetch(source.Repo, source.assetName(rel.Tag), 2<<20)
		if err != nil {
			return err
		}
		vars := slices.Clone(source.Env)
		if source.PathEnv != "" {
			vars = append(vars, source.PathEnv+"="+m.path)
		}
		return runVendor(e.Home, "/bin/sh", nil, data, vars)
	}
	x := m.spec.Installer
	if manifest := m.spec.Manifest; manifest != nil {
		meta, err := download(manifest.URL, 1<<20, "")
		if err != nil {
			return err
		}
		x.URL, x.SHA256, err = manifest.resolve(meta, runtime.GOOS, runtime.GOARCH)
		if err != nil {
			return err
		}
	}
	data, err := fetchVerified(x.URL, x.SHA256, 256<<20, m.spec.Command)
	if err != nil {
		return err
	}
	return publishExecutable(m.path, data)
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
