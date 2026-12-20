package routes

import (
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"

	"go.laravel.com/web"

	"github.com/Denihan-Systems/dotfiles/internal/protocol"
)

type Bundle struct {
	protocol.Manifest
	dir string
	raw []byte
}

// The signed release has its own version, independent of the server build.
// Verify all artifact hashes at boot. Clients verify the maintainer signature.
func LoadBundle(dir string) (*Bundle, error) {
	raw, err := protocol.ReadLimited(filepath.Join(dir, "release.json"), protocol.ManifestLimit)
	if err != nil {
		return nil, err
	}
	m, _, err := protocol.ParseRelease(raw)
	if err != nil {
		return nil, err
	}
	for platform, want := range m.Hashes {
		f, err := os.Open(filepath.Join(dir, "dotfiles-"+platform))
		if err != nil {
			return nil, err
		}
		h := sha256.New()
		n, err := io.Copy(h, io.LimitReader(f, protocol.BinaryLimit+1))
		f.Close()
		if err != nil || n > protocol.BinaryLimit || fmt.Sprintf("%x", h.Sum(nil)) != want {
			return nil, fmt.Errorf("bad release artifact %s", platform)
		}
	}
	return &Bundle{m, dir, raw}, nil
}

func (api API) manifest(*web.Request) *web.Response {
	if api.Releases == nil {
		return status(http.StatusNotFound)
	}
	return &web.Response{Status: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: api.Releases.raw}
}

func (api API) binary(r *web.Request) *web.Response {
	b := api.Releases
	if b == nil || r.PathValue("version") != b.Version {
		return status(http.StatusNotFound)
	}
	platform := r.PathValue("platform")
	if _, ok := b.Hashes[platform]; !ok {
		return status(http.StatusNotFound)
	}
	return web.File(filepath.Join(b.dir, "dotfiles-"+platform)).WithHeader("Content-Type", "application/octet-stream")
}

func (api API) compatibility(r *web.Request, next web.Next) *web.Response {
	b := api.Releases
	if b == nil {
		return next(r)
	}
	v := r.Header.Get(protocol.ClientVersionHeader)
	if v == "" {
		v = "2.3.1"
	} // Last generation without version negotiation.
	var response *web.Response
	if !protocol.ClientVersion(v) || protocol.Newer(v, b.Minimum) {
		response = status(http.StatusUpgradeRequired)
	} else {
		response = next(r)
	}
	return response.WithHeader(protocol.LatestHeader, b.Version).WithHeader(protocol.MinimumHeader, b.Minimum)
}
