package client

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

type t3Binding struct {
	Key     string `json:"key"`
	Command string `json:"command"`
	When    string `json:"when,omitempty"`
}

// Shortcut precedence depends on order. Treat the patch as one conflict
// unit so concurrent edits cannot silently claim the same key/context.
type shortcutEdit struct {
	At   int       `json:"at"`
	Rule t3Binding `json:"rule"`
}
type shortcutPatch struct {
	Base   string         `json:"base"`
	Order  []int          `json:"order,omitempty"`
	Remove []int          `json:"remove,omitempty"`
	Add    []shortcutEdit `json:"add,omitempty"`
}

func shortcutBase() string {
	data, _ := json.Marshal(t3Shortcuts)
	return digest(data)
}

func projectT3Keys(f file) (map[string]string, error) {
	if !f.Exists {
		return nil, nil
	}
	var rules []t3Binding
	if err := t3Decode([]byte(f.Text), &rules); err != nil || len(rules) == 0 || len(rules) > 256 {
		return nil, fmt.Errorf("%s: invalid or empty shortcut list", t3Keys)
	}
	patch := shortcutPatch{Base: shortcutBase()}
	// T3 can prepend new built-ins. Represent reordered defaults by
	// index, never by uploading the stock rules as user settings.
	// An explicit unassignment (when="false") is an ordinary edit.
	remaining := make(map[t3Binding]int, len(t3Shortcuts))
	for i, rule := range t3Shortcuts {
		remaining[rule] = i
	}
	var order []int
	for i, rule := range rules {
		if strings.TrimSpace(rule.Key) == "" || len(rule.Key) > 64 || strings.TrimSpace(rule.Command) == "" || len(rule.When) > 256 {
			return nil, fmt.Errorf("%s: invalid shortcut at index %d", t3Keys, i)
		}
		if j, ok := remaining[rule]; ok {
			order = append(order, j)
			delete(remaining, rule)
		} else {
			patch.Add = append(patch.Add, shortcutEdit{i, rule})
		}
	}
	if !slices.IsSorted(order) {
		patch.Order = order
	} else {
		for i, rule := range t3Shortcuts {
			if _, ok := remaining[rule]; ok {
				patch.Remove = append(patch.Remove, i)
			}
		}
	}
	if len(patch.Add)+len(patch.Remove)+len(patch.Order) == 0 {
		return nil, nil
	}
	data, err := json.Marshal(patch)
	if err != nil {
		return nil, err
	}
	if err = validateText(t3KeyDelta, string(data)); err != nil {
		return nil, err
	}
	return map[string]string{t3KeyDelta: string(data)}, nil
}

func renderT3Keys(value string) (string, error) {
	rules := slices.Clone(t3Shortcuts)
	if value != "" {
		var patch shortcutPatch
		if t3Decode([]byte(value), &patch) != nil || patch.Base != shortcutBase() || len(patch.Remove) > len(rules) || len(patch.Add) > 256 {
			return "", errors.New("invalid or incompatible T3 Code shortcut patch")
		}
		if len(patch.Order) > 0 {
			if len(patch.Order) > len(t3Shortcuts) || len(patch.Remove) > 0 {
				return "", errors.New("invalid T3 Code shortcut order")
			}
			rules = rules[:0]
			for _, i := range patch.Order {
				if i < 0 || i >= len(t3Shortcuts) {
					return "", errors.New("invalid T3 Code shortcut index")
				}
				rules = append(rules, t3Shortcuts[i])
			}
		}
		for _, j := range slices.Backward(patch.Remove) {
			if j < 0 || j >= len(rules) {
				return "", errors.New("invalid T3 Code shortcut removal")
			}
			rules = slices.Delete(rules, j, j+1)
		}
		for _, edit := range patch.Add {
			if edit.At < 0 || edit.At > len(rules) {
				return "", errors.New("invalid T3 Code shortcut insertion")
			}
			rules = slices.Insert(rules, edit.At, edit.Rule)
		}
	}
	out, err := json.MarshalIndent(rules, "", "  ")
	return string(out) + "\n", err
}
