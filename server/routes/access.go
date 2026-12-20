package routes

import (
	"encoding/json/v2"
	"errors"
	"io"
	"os"
	"regexp"
	"strings"
)

var userID = regexp.MustCompile(`^userid:[1-9][0-9]*$`)

// The operator atomically replaces this small file. Never keep stale grants
// in memory if the file disappears, is invalid or becomes unreadable.
func readAccess(file string) (map[string]bool, error) {
	invalid := errors.New("invalid tailnet access file")
	f, err := os.Open(file)
	if err != nil {
		return nil, invalid
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 65537))
	var entries map[string]string
	if err != nil || len(data) > 65536 || json.Unmarshal(data, &entries) != nil || entries == nil {
		return nil, invalid
	}
	allowed := map[string]bool{}
	seen := map[string]bool{}
	for sub, login := range entries {
		key := strings.ToLower(login)
		if !userID.MatchString(sub) || login == "" || strings.ContainsAny(login, " ,\n\r\t") || seen[key] {
			return nil, invalid
		}
		allowed[login] = true
		seen[key] = true
	}
	return allowed, nil
}

func ValidateAccess(file string) error {
	_, err := readAccess(file)
	return err
}

func allowedLogin(file, login string) bool {
	if file == "" {
		return true
	}
	allowed, err := readAccess(file)
	return err == nil && allowed[login]
}
