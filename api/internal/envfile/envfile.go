// Package envfile loads a .env file for local command-line tools.
//
// The server never uses this: Docker passes real environment variables. It
// exists so `go run ./cmd/...` works from the api directory without extra
// tooling. A variable already present in the environment always wins, which
// matches Compose's behaviour for explicitly exported values.
package envfile

import (
	"os"
	"strings"
)

// Load reads the first readable file in paths and sets any unset variables.
// Missing files are ignored.
func Load(paths ...string) {
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(raw), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			key, value, ok := strings.Cut(line, "=")
			if !ok {
				continue
			}
			key = strings.TrimSpace(key)
			value = strings.Trim(strings.TrimSpace(value), `"'`)
			if key == "" {
				continue
			}
			if _, exists := os.LookupEnv(key); exists {
				continue
			}
			_ = os.Setenv(key, value)
		}
	}
}
