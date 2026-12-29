package config

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var envKeyRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// ParseEnvFile parses a dotenv file into a key/value map.
// Blank lines, comments (# ...), optional `export ` prefixes, single/double quoted
// values, and inline comments on unquoted values are supported. Malformed lines
// without '=' or with invalid variable names are skipped safely.
func ParseEnvFile(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return parseEnvReader(f)
}

func parseEnvReader(r io.Reader) (map[string]string, error) {
	out := make(map[string]string)
	sc := bufio.NewScanner(r)
	// Allow long secret values/tokens up to 1 MiB per line.
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	firstLine := true
	for sc.Scan() {
		rawLine := sc.Text()
		if firstLine {
			// Strip UTF-8 BOM before trimming whitespace so BOM + leading spaces parse cleanly.
			rawLine = strings.TrimPrefix(rawLine, "\uFEFF")
			firstLine = false
		}
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "export") && len(line) > 6 && (line[6] == ' ' || line[6] == '\t') {
			line = strings.TrimSpace(line[6:])
		}
		k, rawVal, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		if !envKeyRe.MatchString(k) {
			continue
		}
		out[k] = parseEnvValue(rawVal)
	}
	return out, sc.Err()
}

func parseEnvValue(rawVal string) string {
	// Preserve whether leading whitespace preceded '#' before trimming so
	// `KEY= # comment` yields "" while `KEY=#literal` stays "#literal".
	trimmedLeft := strings.TrimLeft(rawVal, " \t")
	hadLeadingSpace := len(trimmedLeft) < len(rawVal)
	raw := strings.TrimRight(trimmedLeft, " \t\r")
	if raw == "" {
		return ""
	}
	if raw[0] == '#' && hadLeadingSpace {
		return ""
	}
	if raw[0] == '"' {
		var b strings.Builder
		escaped := false
		for i := 1; i < len(raw); i++ {
			ch := raw[i]
			if escaped {
				switch ch {
				case 'n':
					b.WriteByte('\n')
				case 'r':
					b.WriteByte('\r')
				case 't':
					b.WriteByte('\t')
				case '"', '\\', '$':
					b.WriteByte(ch)
				default:
					b.WriteByte('\\')
					b.WriteByte(ch)
				}
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
				continue
			}
			if ch == '"' {
				return b.String()
			}
			b.WriteByte(ch)
		}
		// Unclosed double quote: preserve raw content safely without crashing.
		return raw
	}
	if raw[0] == '\'' {
		if end := strings.IndexByte(raw[1:], '\''); end >= 0 {
			return raw[1 : 1+end]
		}
		// Unclosed single quote: preserve raw content safely without crashing.
		return raw
	}

	// Unquoted value: strip trailing inline comment preceded by whitespace.
	for i := 0; i < len(raw); i++ {
		if raw[i] == '#' && i > 0 && (raw[i-1] == ' ' || raw[i-1] == '\t') {
			return strings.TrimRight(raw[:i], " \t")
		}
	}
	return raw
}

// loadEnvLookup loads optional dotenv variables according to LoadOptions and
// returns a lookup function where already-exported process environment variables
// always take precedence over file values.
func loadEnvLookup(configPath string, opts LoadOptions) (func(string) (string, bool), error) {
	var fileEnv map[string]string

	switch {
	case opts.EnvFile != "":
		parsed, err := ParseEnvFile(opts.EnvFile)
		if err != nil {
			return nil, fmt.Errorf("read env file %s: %w", opts.EnvFile, err)
		}
		fileEnv = parsed
	case !opts.DisableAutoEnv:
		sibling := filepath.Join(filepath.Dir(configPath), ".env")
		if st, err := os.Stat(sibling); err == nil && !st.IsDir() {
			parsed, err := ParseEnvFile(sibling)
			if err != nil {
				// Systemd deployments may use a root-only 0600 EnvironmentFile next to
				// rollpin.yaml while running rollpin as a non-root user; skip EACCES/ENOENT
				// silently on auto-discovery so process env still works cleanly.
				if !errors.Is(err, os.ErrNotExist) && !errors.Is(err, os.ErrPermission) {
					return nil, fmt.Errorf("read sibling env file %s: %w", sibling, err)
				}
			} else {
				fileEnv = parsed
			}
		}
	}

	return func(key string) (string, bool) {
		if val, ok := os.LookupEnv(key); ok {
			return val, true
		}
		if fileEnv != nil {
			if val, ok := fileEnv[key]; ok {
				return val, true
			}
		}
		return "", false
	}, nil
}
