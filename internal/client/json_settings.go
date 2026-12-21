package client

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"
)

// RawMessage keeps numbers lossless and leaves unselected subtrees opaque.
// Reject duplicate names instead of silently choosing a value when merging.
func jsonObject(path string, f file) (map[string]json.RawMessage, error) {
	obj := make(map[string]json.RawMessage)
	if !f.Exists {
		return obj, nil
	}
	dec := json.NewDecoder(strings.NewReader(f.Text))
	start, err := dec.Token()
	if err != nil || start != json.Delim('{') || !utf8.ValidString(f.Text) || !json.Valid([]byte(f.Text)) {
		return nil, fmt.Errorf("%s: expected a single JSON object", path)
	}
	for dec.More() {
		name, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, ok := name.(string)
		if !ok {
			return nil, fmt.Errorf("%s: expected a JSON key", path)
		}
		if _, exists := obj[key]; exists {
			return nil, fmt.Errorf("%s: duplicate JSON key %q", path, key)
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, err
		}
		obj[key] = value
	}
	return obj, nil
}

func projectJSON(path string, f file, keys []string) (map[string]string, error) {
	obj, err := jsonObject(path, f)
	if err != nil {
		return nil, err
	}
	values := map[string]string{}
	for _, key := range keys {
		v, ok := obj[key]
		if !ok {
			continue
		}
		compact, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		id := path + "#" + key
		// Include the key in credential detection, but only share its value.
		if err := validateText(id, key+"="+string(compact)); err != nil {
			return nil, err
		}
		values[id] = string(compact)
	}
	return values, nil
}

func renderJSON(path string, f file, keys []string, edits map[string]string) (string, error) {
	obj, err := jsonObject(path, f)
	if err != nil {
		return "", err
	}
	for _, key := range keys {
		if value, ok := edits[path+"#"+key]; ok {
			if !json.Valid([]byte(value)) {
				return "", fmt.Errorf("%s#%s: invalid JSON setting", path, key)
			}
			obj[key] = json.RawMessage(value)
		}
	}
	out, err := json.MarshalIndent(obj, "", "  ")
	if err != nil {
		return "", err
	}
	return string(out) + "\n", nil
}
