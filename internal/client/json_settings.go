package client

import (
	"encoding/json"
	"fmt"
	"strings"
)

// A leading slash explicitly selects a nested path. Existing keys containing
// dots remain literal. Arrays and selected subtrees are atomic values.
func nestedSelector(key string) bool {
	parts, ok := strings.CutPrefix(key, "/")
	if !ok || !strings.Contains(parts, "/") || strings.Count(parts, "/") >= 64 {
		return false
	}
	for _, name := range strings.Split(parts, "/") {
		if !simple(name) {
			return false
		}
	}
	return true
}

type jsonFields = map[string]json.RawMessage

func jsonObject(path string, f file) (jsonFields, error) {
	obj := jsonFields{}
	if !f.Exists {
		return obj, nil
	}
	data := []byte(f.Text)
	if err := validateJSON(data); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if json.Unmarshal(data, &obj) != nil || obj == nil {
		return nil, fmt.Errorf("%s: expected a single JSON object", path)
	}
	return obj, nil
}

// Decode only the objects on the selected path. RawMessage keeps unselected
// numbers lossless. A missing parent may be created, a scalar cannot be replaced.
func jsonLeaf(obj jsonFields, key string, edit *value) (json.RawMessage, error) {
	name, rest, nested := strings.Cut(key, "/")
	if !nested {
		if edit == nil {
			return obj[name], nil
		}
		if !edit.present {
			delete(obj, name)
		} else {
			if err := validateJSON([]byte(edit.text)); err != nil {
				return nil, err
			}
			obj[name] = json.RawMessage(edit.text)
		}
		return nil, nil
	}
	child := jsonFields{}
	if raw, ok := obj[name]; ok {
		if json.Unmarshal(raw, &child) != nil || child == nil {
			return nil, fmt.Errorf("expected object at %s", name)
		}
	} else if edit == nil || !edit.present {
		return nil, nil
	}
	raw, err := jsonLeaf(child, rest, edit)
	if err == nil && edit != nil {
		obj[name], err = json.Marshal(child)
	}
	return raw, err
}

func projectJSON(path string, f file, keys []string) (map[string]string, error) {
	obj, err := jsonObject(path, f)
	if err != nil {
		return nil, err
	}
	values := map[string]string{}
	for _, key := range keys {
		id := path + "#" + key
		raw, err := jsonLeaf(obj, strings.TrimPrefix(key, "/"), nil)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", id, err)
		}
		if raw == nil {
			continue
		}
		compact, err := json.Marshal(raw)
		if err != nil {
			return nil, err
		}
		if err := validateText(id, key+"="+string(compact)); err != nil {
			return nil, err
		}
		values[id] = string(compact)
	}
	return values, nil
}

func renderJSON(path string, f file, keys []string, edits map[string]value) (string, error) {
	obj, err := jsonObject(path, f)
	if err != nil {
		return "", err
	}
	for _, key := range keys {
		id := path + "#" + key
		if v, ok := edits[id]; ok {
			if _, err := jsonLeaf(obj, strings.TrimPrefix(key, "/"), &v); err != nil {
				return "", fmt.Errorf("%s: %w", id, err)
			}
		}
	}
	out, err := json.MarshalIndent(obj, "", "  ")
	if err != nil || len(out) >= 1<<20 {
		return "", fmt.Errorf("%s: invalid or oversized JSON", path)
	}
	return string(out) + "\n", nil
}
