package client

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"slices"

	"strings"
	"unicode/utf8"
)

// The normal JSON selector treats child values as opaque. Here they can
// affect merges, so reject duplicate keys at every level before decoding.
func t3Decode(data []byte, out any) error {
	if !utf8.Valid(data) || !json.Valid(data) {
		return errors.New("invalid JSON")
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	var walk func(int) error
	walk = func(depth int) error {
		if depth > 64 {
			return errors.New("excessive nesting")
		}
		tok, err := d.Token()
		if err != nil {
			return err
		}
		delim, ok := tok.(json.Delim)
		if !ok {
			return nil
		}
		seen := map[string]bool{}
		for d.More() {
			if delim == '{' {
				name, err := d.Token()
				if err != nil {
					return err
				}
				k := name.(string)
				if seen[k] {
					return errors.New("duplicate JSON key")
				}
				seen[k] = true
			}
			if err := walk(depth + 1); err != nil {
				return err
			}
		}
		_, err = d.Token()
		return err
	}
	if err := walk(0); err != nil {
		return err
	}
	d = json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	d.UseNumber()
	if err := d.Decode(out); err != nil {
		return err
	}
	return nil
}

type t3Model struct{ Provider, Model string }
type t3ModelPrefs struct{ HiddenModels, ModelOrder []string }
type t3Viewport struct {
	Tag           string `json:"_tag"`
	Width, Height int
	PresetID      string
}
type t3Price struct{ InputCostPerMillionTokens, OutputCostPerMillionTokens, CacheReadCostPerMillionTokens, CacheWriteCostPerMillionTokens float64 }
type t3Snooze struct {
	Kind, Day, Time string
	Minutes         int
}
type t3Word struct {
	Term    string
	Aliases []string
}

// Restrict compound values to reviewed shapes. Do not pass future fields
// through simply because their parent setting was portable in this version.
func t3Shape(key, def string) any {
	switch key {
	case "browserDefaultViewport":
		return new(t3Viewport)
	case "sidebarRowLayout":
		return new(map[string][]string)
	case "threadDetailsItems":
		return new(map[string]bool)
	case "threadDetailsOrder", "hiddenThreadTags", "disabledAgentMcpServers":
		return new([]string)
	case "favorites":
		return new([]t3Model)
	case "providerModelPreferences":
		return new(map[string]t3ModelPrefs)
	case "speechCustomWords":
		return new([]t3Word)
	case "usageModelFilter":
		return new(struct{ Include, Exclude []t3Model })
	case "usagePriceOverrides":
		return new(map[string]t3Price)
	case "usageModelAliases":
		return new(map[string]string)
	case "snoozePresets":
		return new([]t3Snooze)
	}
	switch def[0] {
	case 't', 'f':
		return new(bool)
	case '"', 'n':
		return new(string)
	default:
		return new(float64)
	}
}

func t3Value(key, def string, raw json.RawMessage) (string, error) {
	invalid := errors.New("invalid T3 Code preference")
	if string(raw) == "null" {
		if def == "null" || key == "sidebarAutoSettleAfterDays" {
			return "null", nil
		}
		return "", invalid
	}
	shape := t3Shape(key, def)
	if err := t3Decode(raw, shape); err != nil {
		return "", invalid
	}
	// Normalize JSON ordering without converting large nested integers.
	var value any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return "", invalid
	}
	switch v := shape.(type) {
	case *float64:
		if limits, ok := t3Range[key]; ok && (*v < limits[0] || *v > limits[1] || math.Trunc(*v) != *v) {
			return "", invalid
		}
		switch key {
		case "browserRecordingFrameRate":
			if *v != 30 && *v != 60 {
				return "", invalid
			}
		case "readAloud.speed":
			if *v < 0.7 || *v > 1.5 {
				return "", invalid
			}
		case "browserDefaultZoomFactor":
			if !slices.Contains([]float64{.25, .33, .5, .67, .75, .8, .9, 1, 1.1, 1.25, 1.5, 1.75, 2, 2.5, 3, 4, 5}, *v) {
				return "", invalid
			}
		}
		value = *v
	case *string:
		if key == "browserSearchEngine" && *v == "custom" {
			return "", errors.New("custom search URLs are device-specific. Review browser search before syncing")
		}
		if modes := t3Modes[key]; modes != "" && !slices.Contains(strings.Fields(modes), *v) {
			return "", invalid
		}
	}
	out, err := json.Marshal(value)
	return string(out), err
}

var t3Range = map[string][2]float64{
	"fontSizeCode":               {10, 18},
	"fontSizePrompt":             {12, 20},
	"fontSizeInterface":          {12, 20},
	"fontSizeTerminal":           {8, 20},
	"panelAnimationDurationMs":   {0, 400},
	"appearanceContrast":         {50, 200},
	"glassOpacity":               {40, 100},
	"sidebarAutoSettleAfterDays": {1, 90},
}
var t3Modes = map[string]string{
	"browserDefaultAppearance":        "system light dark",
	"browserLinkTarget":               "system app",
	"browserSearchEngine":             "duckduckgo google bing brave kagi ecosia",
	"chatWidth":                       "comfortable wide full",
	"confirmQuit":                     "direct hold double-click",
	"diffColorScheme":                 "red-green blue-orange",
	"diffLayout":                      "stacked split",
	"effortDisplay":                   "label bars",
	"environmentIdentificationMode":   "artwork nightly-artwork dev-artwork pill none",
	"followUpBehavior":                "queue steer",
	"htmlPreviewWidth":                "chat wide full",
	"screenReaderAnnouncements":       "status messages everything",
	"sendShortcut":                    "enter mod-enter-multiline mod-enter",
	"sideThreadOpenTarget":            "main panel",
	"sidebarProjectGroupingMode":      "repository repository_path separate",
	"sidebarThreadSortOrder":          "updated_at created_at",
	"sidebarProjectSortOrder":         "updated_at created_at manual",
	"snapShotSound":                   "soft-pop camera-shutter",
	"timestampFormat":                 "locale 12-hour 24-hour",
	"toolCallVisibility":              "showAll hideSuccessful hideAll zen",
	"voiceShortcutMode":               "auto hold toggle",
	"responseStreamingMode":           "turn paragraph",
	"idleCompaction":                  "onReturn beforeCacheExpires off",
	"defaultRuntimeMode":              "full-access auto auto-accept-edits approval-required",
	"defaultThreadEnvMode":            "local worktree",
	"worktreeSubmodules":              "none recursive top-level",
	"pullRequestMergeMethod":          "merge squash rebase fast-forward",
	"branchNamingMode":                "static semantic custom",
	"sourceControlWritingStyle.mode":  "repo_conventions conventional_commits custom",
	"speechPostProcessingPrompt.mode": "default custom",
	"notificationMode":                "off sound notifications notifications-and-sound",
}
