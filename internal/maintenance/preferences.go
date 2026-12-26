package maintenance

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"os/exec"
	"slices"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"
)

// Only portable scalar UI preferences. Never read whole domains, Dock items,
// recent documents, shortcuts, paths, login items or per-host preferences.
type preferenceGroup struct {
	name, domain, keys string
}

const trackpadKeys = "Clicking TrackpadThreeFingerDrag TrackpadRightClick TrackpadRotate TrackpadPinch TrackpadMomentumScroll TrackpadTwoFingerDoubleTapGesture"

var preferenceGroups = []preferenceGroup{
	{"dock", "com.apple.dock", "autohide autohide-delay autohide-time-modifier orientation tilesize magnification largesize show-recents mru-spaces mineffect minimize-to-application expose-group-apps"},
	{"finder", "com.apple.finder", "AppleShowAllFiles ShowPathbar ShowStatusBar ShowSidebar FXEnableExtensionChangeWarning _FXSortFoldersFirst FXPreferredViewStyle ShowHardDrivesOnDesktop ShowExternalHardDrivesOnDesktop ShowRemovableMediaOnDesktop ShowMountedServersOnDesktop"},
	{"finder", "NSGlobalDomain", "AppleShowAllExtensions NSDocumentSaveNewDocumentsToCloud NSNavPanelExpandedStateForSaveMode NSNavPanelExpandedStateForSaveMode2 com.apple.springing.enabled com.apple.springing.delay"},
	{"keyboard", "NSGlobalDomain", "KeyRepeat InitialKeyRepeat ApplePressAndHoldEnabled NSAutomaticCapitalizationEnabled NSAutomaticSpellingCorrectionEnabled NSAutomaticDashSubstitutionEnabled NSAutomaticQuoteSubstitutionEnabled NSAutomaticPeriodSubstitutionEnabled com.apple.keyboard.fnState"},
	{"trackpad", "com.apple.AppleMultitouchTrackpad", trackpadKeys},
	{"trackpad", "com.apple.driver.AppleBluetoothMultitouch.trackpad", trackpadKeys},
	{"trackpad", "NSGlobalDomain", "com.apple.swipescrolldirection com.apple.trackpad.forceClick"},
	{"clock", "com.apple.menuextra.clock", "ShowAMPM ShowDate ShowDayOfWeek ShowSeconds FlashDateSeparators"},
	{"screenshots", "com.apple.screencapture", "type disable-shadow show-thumbnail include-date"},
}

type preference struct{ Domain, Key string }

func capturePreferences(home string, groups []string, out io.Writer) error {
	for _, name := range groups {
		if !slices.ContainsFunc(preferenceGroups, func(g preferenceGroup) bool { return g.name == name }) {
			return fmt.Errorf("unknown preference group %q. See dotfiles help mise", name)
		}
	}
	data, err := miseCommand(home, "bootstrap macos defaults status --json").Output()
	if err != nil {
		return fmt.Errorf("read mise macOS preferences: %w", err)
	}
	return preferenceTOML(out, data, groups, readPreference)
}

func preferenceTOML(out io.Writer, status []byte, groups []string, read func(preference) (any, error)) error {
	// mise omits macos_defaults when no defaults are declared. A preference
	// that differs or is unset is still managed, so never export it again.
	var report struct {
		Defaults *struct {
			Available bool
			Entries   []preference
		} `json:"macos_defaults"`
		Power json.RawMessage `json:"macos_power"`
	}
	if err := json.Unmarshal(status, &report); err != nil || (report.Defaults == nil && report.Power == nil) {
		return errors.New("unexpected mise macOS status. Check your mise version")
	}
	managed := make(map[preference]bool)
	if report.Defaults != nil {
		if !report.Defaults.Available || report.Defaults.Entries == nil {
			return errors.New("mise cannot inspect macOS defaults")
		}
		for _, p := range report.Defaults.Entries {
			if p.Domain == "" || p.Key == "" {
				return errors.New("invalid mise preference entry")
			}
			managed[p] = true
		}
	}
	values := make(map[string]map[string]any)
	for _, g := range preferenceGroups {
		if len(groups) != 0 && !slices.Contains(groups, g.name) {
			continue
		}
		for _, key := range strings.Fields(g.keys) {
			p := preference{g.domain, key}
			if managed[p] {
				continue
			}
			v, err := read(p)
			if err != nil {
				return fmt.Errorf("read %s %s: %w", p.Domain, p.Key, err)
			}
			if v != nil {
				if values[p.Domain] == nil {
					values[p.Domain] = make(map[string]any)
				}
				values[p.Domain][key] = v
			}
		}
	}
	if len(values) == 0 {
		_, err := fmt.Fprintln(out, "# No additional supported preferences found.")
		return err
	}
	var buf bytes.Buffer
	for _, domain := range slices.Sorted(maps.Keys(values)) {
		fmt.Fprintf(&buf, "[bootstrap.settings.macos.defaults.%q]\n", domain)
		if err := toml.NewEncoder(&buf).Encode(values[domain]); err != nil {
			return err
		}
		buf.WriteByte('\n')
	}
	_, err := buf.WriteTo(out)
	return err
}

func readPreference(p preference) (any, error) {
	run := func(verb string) ([]byte, error) {
		cmd := exec.Command("/usr/bin/defaults", verb, p.Domain, p.Key)
		cmd.Env = append(cmd.Environ(), "LC_ALL=C")
		return cmd.CombinedOutput()
	}
	kind, err := run("read-type")
	if err != nil {
		if bytes.Contains(kind, []byte("Could not find key")) || bytes.Contains(kind, []byte("does not exist")) {
			return nil, nil
		}
		return nil, err
	}
	value, err := run("read")
	if err != nil {
		return nil, err
	}
	return scalarPreference(p.Key, strings.TrimSpace(string(kind)), strings.TrimSpace(string(value))), nil
}

// defaults prints both booleans and integers as 0/1. Preserve the stored
// type and never turn arbitrary strings into mise templates.
func scalarPreference(key, kind, raw string) any {
	switch kind {
	case "Type is boolean":
		if raw == "0" || raw == "1" {
			return raw == "1"
		}
	case "Type is integer":
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil {
			return n
		}
	case "Type is float":
		if f, err := strconv.ParseFloat(raw, 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
			return f
		}
	case "Type is string":
		choices := map[string][]string{
			"orientation":          {"bottom", "left", "right"},
			"mineffect":            {"genie", "scale"},
			"FXPreferredViewStyle": {"icnv", "Nlsv", "clmv", "glyv"},
			"type":                 {"png", "jpg", "pdf", "tiff", "gif"},
		}
		if slices.Contains(choices[key], raw) {
			return raw
		}
	}
	return nil
}
