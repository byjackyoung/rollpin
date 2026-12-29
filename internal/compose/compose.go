package compose

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

var defaultComposeFilenames = []string{
	"compose.yaml",
	"compose.yml",
	"docker-compose.yaml",
	"docker-compose.yml",
}

// Project represents a parsed Docker Compose project.
type Project struct {
	Name        string        `json:"name"`
	Dir         string        `json:"dir"`
	ComposeFile string        `json:"compose_file"`
	EnvFile     string        `json:"env_file,omitempty"`
	Services    []ServiceSpec `json:"services"`
}

// VarRef describes a ${VAR} or ${VAR:-default} reference inside an image field.
type VarRef struct {
	Name       string `json:"name"`
	HasDefault bool   `json:"has_default"`
	Default    string `json:"default,omitempty"`
	FromEnv    bool   `json:"from_env"`
}

// ServiceSpec describes a single service extracted from a Compose file.
type ServiceSpec struct {
	Name           string   `json:"name"`
	ContainerName  string   `json:"container_name,omitempty"`
	RawImage       string   `json:"raw_image"`
	ResolvedImage  string   `json:"resolved_image"`
	ImageLine      int      `json:"image_line"` // 1-based line number in ComposeFile
	TagVar         *VarRef  `json:"tag_var,omitempty"`
	HasHealthcheck bool     `json:"has_healthcheck"`
	DependsOn      []string `json:"depends_on,omitempty"`
	NetworkMode    string   `json:"network_mode,omitempty"`
	Profiles       []string `json:"profiles,omitempty"`
}

// FindComposeFile locates the standard Compose file inside dir (or returns dir directly if it's a file).
func FindComposeFile(pathOrDir string) (string, error) {
	info, err := os.Stat(pathOrDir)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return pathOrDir, nil
	}
	for _, name := range defaultComposeFilenames {
		candidate := filepath.Join(pathOrDir, name)
		if st, err := os.Stat(candidate); err == nil && !st.IsDir() {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("no compose file found in %s", pathOrDir)
}

// LoadProject parses a Compose file (and optional .env file) using yaml.v3 AST
// so exact line numbers are captured without altering formatting or anchors.
func LoadProject(name, pathOrDir, explicitEnvFile string) (*Project, error) {
	composeFile, err := FindComposeFile(pathOrDir)
	if err != nil {
		return nil, err
	}
	absCompose, err := filepath.Abs(composeFile)
	if err != nil {
		return nil, err
	}
	dir := filepath.Dir(absCompose)

	envFile := explicitEnvFile
	if envFile == "" {
		candidate := filepath.Join(dir, ".env")
		if st, err := os.Stat(candidate); err == nil && !st.IsDir() {
			envFile = candidate
		}
	} else if !filepath.IsAbs(envFile) {
		envFile = filepath.Join(dir, envFile)
	}

	envVars := map[string]string{}
	if envFile != "" {
		if parsed, err := ParseEnvFile(envFile); err == nil {
			envVars = parsed
		}
	}

	data, err := os.ReadFile(absCompose)
	if err != nil {
		return nil, fmt.Errorf("read compose file %s: %w", absCompose, err)
	}

	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("parse YAML %s: %w", absCompose, err)
	}

	proj := &Project{
		Name:        name,
		Dir:         dir,
		ComposeFile: absCompose,
		EnvFile:     envFile,
	}

	if len(doc.Content) == 0 {
		return proj, nil
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%s: expected YAML mapping at document root", absCompose)
	}

	// Read top-level name if caller didn't override it.
	if proj.Name == "" {
		if nameNode := mapLookup(root, "name"); nameNode != nil && nameNode.Value != "" {
			proj.Name = nameNode.Value
		} else {
			proj.Name = filepath.Base(dir)
		}
	}

	servicesNode := mapLookup(root, "services")
	if servicesNode == nil || servicesNode.Kind != yaml.MappingNode {
		return proj, nil
	}

	for i := 0; i+1 < len(servicesNode.Content); i += 2 {
		svcKey := servicesNode.Content[i]
		svcVal := servicesNode.Content[i+1]
		if svcVal.Kind != yaml.MappingNode {
			continue
		}

		spec := ServiceSpec{
			Name: svcKey.Value,
		}

		if imgNode := mapLookup(svcVal, "image"); imgNode != nil && imgNode.Kind == yaml.ScalarNode {
			spec.RawImage = imgNode.Value
			spec.ImageLine = imgNode.Line
			resolved, tagVar := resolveImageVars(imgNode.Value, envVars)
			spec.ResolvedImage = resolved
			spec.TagVar = tagVar
		}

		if cn := mapLookup(svcVal, "container_name"); cn != nil && cn.Kind == yaml.ScalarNode {
			spec.ContainerName = cn.Value
		}
		if hc := mapLookup(svcVal, "healthcheck"); hc != nil {
			spec.HasHealthcheck = true
		}
		if nm := mapLookup(svcVal, "network_mode"); nm != nil && nm.Kind == yaml.ScalarNode {
			spec.NetworkMode = nm.Value
		}
		if deps := mapLookup(svcVal, "depends_on"); deps != nil {
			switch deps.Kind {
			case yaml.SequenceNode:
				for _, item := range deps.Content {
					if item.Kind == yaml.ScalarNode {
						spec.DependsOn = append(spec.DependsOn, item.Value)
					}
				}
			case yaml.MappingNode:
				for j := 0; j+1 < len(deps.Content); j += 2 {
					spec.DependsOn = append(spec.DependsOn, deps.Content[j].Value)
				}
			}
		}
		if profs := mapLookup(svcVal, "profiles"); profs != nil {
			if profs.Kind == yaml.AliasNode && profs.Alias != nil {
				profs = profs.Alias
			}
			switch profs.Kind {
			case yaml.SequenceNode:
				for _, item := range profs.Content {
					if item.Kind == yaml.AliasNode && item.Alias != nil {
						item = item.Alias
					}
					if item.Kind == yaml.ScalarNode && item.Value != "" {
						spec.Profiles = append(spec.Profiles, item.Value)
					}
				}
			case yaml.ScalarNode:
				if profs.Value != "" {
					spec.Profiles = append(spec.Profiles, profs.Value)
				}
			}
		}

		if spec.RawImage != "" {
			proj.Services = append(proj.Services, spec)
		}
	}

	return proj, nil
}

// ServiceByName looks up a service by name in the project.
func (p *Project) ServiceByName(name string) (*ServiceSpec, bool) {
	for i := range p.Services {
		if p.Services[i].Name == name {
			return &p.Services[i], true
		}
	}
	return nil, false
}

// CoupledServices returns any sibling services in the same Compose project that
// share the same TagVar (e.g., Authentik server + worker sharing AUTHENTIK_TAG).
func (p *Project) CoupledServices(serviceName string) []string {
	svc, ok := p.ServiceByName(serviceName)
	if !ok || svc.TagVar == nil {
		return nil
	}
	var out []string
	for _, other := range p.Services {
		if other.Name == serviceName {
			continue
		}
		if other.TagVar != nil && other.TagVar.Name == svc.TagVar.Name {
			out = append(out, other.Name)
		}
	}
	return out
}

func mapLookup(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

var composeVarRe = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)(?:(:-|-)([^}]*))?\}`)

// resolveImageVars expands ${VAR:-default} references using envVars and
// identifies the variable controlling the tag portion (after the last ':'), if any.
func resolveImageVars(raw string, envVars map[string]string) (string, *VarRef) {
	var tagVar *VarRef

	// Determine whether a variable expression is in the tag position (after the last ':' outside ${...}).
	// Example: ${AUTHENTIK_IMAGE:-ghcr.io/goauthentik/server}:${AUTHENTIK_TAG:-2026.11.0}
	matches := composeVarRe.FindAllStringSubmatchIndex(raw, -1)
	if len(matches) == 0 {
		return raw, nil
	}

	var b strings.Builder
	lastEnd := 0
	for _, idx := range matches {
		b.WriteString(raw[lastEnd:idx[0]])
		varName := raw[idx[2]:idx[3]]
		hasDefault := idx[4] >= 0
		defaultVal := ""
		if idx[6] >= 0 {
			defaultVal = raw[idx[6]:idx[7]]
		}

		val, inEnv := envVars[varName]
		if !inEnv || (val == "" && hasDefault && raw[idx[4]:idx[5]] == ":-") {
			if hasDefault {
				val = defaultVal
			} else if envOS, ok := os.LookupEnv(varName); ok {
				val = envOS
			}
		}
		b.WriteString(val)

		// If the match sits at the end of the image string right after ':', it controls the tag!
		prefixBefore := raw[:idx[0]]
		suffixAfter := raw[idx[1]:]
		if suffixAfter == "" && strings.HasSuffix(prefixBefore, ":") {
			tagVar = &VarRef{
				Name:       varName,
				HasDefault: hasDefault,
				Default:    defaultVal,
				FromEnv:    inEnv && envVars[varName] != "",
			}
		}
		lastEnd = idx[1]
	}
	b.WriteString(raw[lastEnd:])
	return b.String(), tagVar
}

// ParseEnvFile parses a dotenv file into a key/value map.
func ParseEnvFile(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	out := make(map[string]string)
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if len(v) >= 2 && ((v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'')) {
			v = v[1 : len(v)-1]
		}
		out[k] = v
	}
	return out, sc.Err()
}

// FilePatch describes a planned or applied surgical file modification.
type FilePatch struct {
	Path        string `json:"path"`
	OldContent  []byte `json:"-"`
	NewContent  []byte `json:"-"`
	UnifiedDiff string `json:"unified_diff"`
}

// PatchResult contains all file changes needed to update a service's pinned image.
type PatchResult struct {
	Files            []FilePatch `json:"files"`
	AffectedServices []string    `json:"affected_services"`
	OldImage         string      `json:"old_image"`
	NewImage         string      `json:"new_image"`
}

// PlanImageUpdate computes exact, format-preserving file patches for updating
// serviceName to newImage (and newTag when updating a tag variable).
// It does NOT write to disk.
func PlanImageUpdate(proj *Project, serviceName, newImage, newTag string) (*PatchResult, error) {
	svc, ok := proj.ServiceByName(serviceName)
	if !ok {
		return nil, fmt.Errorf("service %q not found in project %q", serviceName, proj.Name)
	}

	result := &PatchResult{
		AffectedServices: []string{serviceName},
		OldImage:         svc.ResolvedImage,
		NewImage:         newImage,
	}

	// Case 1: Image tag is controlled by a variable in .env.
	if svc.TagVar != nil && svc.TagVar.FromEnv && proj.EnvFile != "" && newTag != "" {
		coupled := proj.CoupledServices(serviceName)
		result.AffectedServices = append(result.AffectedServices, coupled...)

		oldBytes, err := os.ReadFile(proj.EnvFile)
		if err != nil {
			return nil, fmt.Errorf("read env file %s: %w", proj.EnvFile, err)
		}
		newBytes, err := patchEnvVarBytes(oldBytes, svc.TagVar.Name, newTag)
		if err != nil {
			return nil, err
		}
		result.Files = append(result.Files, FilePatch{
			Path:        proj.EnvFile,
			OldContent:  oldBytes,
			NewContent:  newBytes,
			UnifiedDiff: BuildUnifiedDiff(proj.EnvFile, oldBytes, newBytes),
		})
		return result, nil
	}

	oldBytes, err := os.ReadFile(proj.ComposeFile)
	if err != nil {
		return nil, fmt.Errorf("read compose file %s: %w", proj.ComposeFile, err)
	}

	// Case 2: Image tag uses ${VAR:-default} in the Compose file (not overridden in .env).
	// Update every service in the same Compose file that references the same ${VAR:-default}.
	if svc.TagVar != nil && svc.TagVar.HasDefault && newTag != "" {
		coupled := proj.CoupledServices(serviceName)
		result.AffectedServices = append(result.AffectedServices, coupled...)

		linesToPatch := []int{svc.ImageLine}
		for _, otherName := range coupled {
			if other, ok := proj.ServiceByName(otherName); ok {
				linesToPatch = append(linesToPatch, other.ImageLine)
			}
		}

		newBytes, err := patchComposeVarDefaultBytes(oldBytes, linesToPatch, svc.TagVar.Name, svc.TagVar.Default, newTag)
		if err != nil {
			return nil, err
		}
		result.Files = append(result.Files, FilePatch{
			Path:        proj.ComposeFile,
			OldContent:  oldBytes,
			NewContent:  newBytes,
			UnifiedDiff: BuildUnifiedDiff(proj.ComposeFile, oldBytes, newBytes),
		})
		return result, nil
	}

	// Case 3: Direct inline `image: repo:tag` (or `image: repo@sha256:...`).
	newBytes, err := patchComposeImageLineBytes(oldBytes, svc.ImageLine, svc.RawImage, newImage)
	if err != nil {
		return nil, err
	}
	result.Files = append(result.Files, FilePatch{
		Path:        proj.ComposeFile,
		OldContent:  oldBytes,
		NewContent:  newBytes,
		UnifiedDiff: BuildUnifiedDiff(proj.ComposeFile, oldBytes, newBytes),
	})
	return result, nil
}

// ApplyPatch writes all patched files atomically, preserving file modes.
func ApplyPatch(pr *PatchResult) error {
	for _, fp := range pr.Files {
		if err := WriteFileAtomic(fp.Path, fp.NewContent); err != nil {
			return err
		}
	}
	return nil
}

// RestorePatch reverts all files in PatchResult back to their exact OldContent.
func RestorePatch(pr *PatchResult) error {
	var firstErr error
	for _, fp := range pr.Files {
		if err := WriteFileAtomic(fp.Path, fp.OldContent); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// WriteFileAtomic writes content to a temporary file in the same directory,
// preserves existing file permissions, and renames it into place.
func WriteFileAtomic(path string, content []byte) error {
	mode := os.FileMode(0o644)
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
	}
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".rollpin-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp file for %s: %w", path, err)
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }

	if _, err := tmp.Write(content); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("write temp file for %s: %w", path, err)
	}
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("chmod temp file for %s: %w", path, err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("sync temp file for %s: %w", path, err)
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return fmt.Errorf("close temp file for %s: %w", path, err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		cleanup()
		return fmt.Errorf("rename temp file into %s: %w", path, err)
	}
	return nil
}

func patchComposeImageLineBytes(content []byte, lineNum int, oldImage, newImage string) ([]byte, error) {
	lines := splitLinesPreserveEOL(content)
	if lineNum < 1 || lineNum > len(lines) {
		return nil, fmt.Errorf("image line %d out of range (1..%d)", lineNum, len(lines))
	}
	origLine := lines[lineNum-1]
	idx := strings.Index(origLine, oldImage)
	if idx < 0 {
		return nil, fmt.Errorf("expected image %q not found on line %d: %q", oldImage, lineNum, strings.TrimSpace(origLine))
	}
	// Replace only the exact image occurrence (preserves indentation, quotes, and trailing comments).
	lines[lineNum-1] = origLine[:idx] + newImage + origLine[idx+len(oldImage):]
	return []byte(strings.Join(lines, "")), nil
}

func patchComposeVarDefaultBytes(content []byte, lineNums []int, varName, oldDefault, newTag string) ([]byte, error) {
	lines := splitLinesPreserveEOL(content)
	needle1 := fmt.Sprintf("${%s:-%s}", varName, oldDefault)
	repl1 := fmt.Sprintf("${%s:-%s}", varName, newTag)
	needle2 := fmt.Sprintf("${%s-%s}", varName, oldDefault)
	repl2 := fmt.Sprintf("${%s-%s}", varName, newTag)

	for _, ln := range lineNums {
		if ln < 1 || ln > len(lines) {
			return nil, fmt.Errorf("line %d out of range", ln)
		}
		orig := lines[ln-1]
		switch {
		case strings.Contains(orig, needle1):
			lines[ln-1] = strings.Replace(orig, needle1, repl1, 1)
		case strings.Contains(orig, needle2):
			lines[ln-1] = strings.Replace(orig, needle2, repl2, 1)
		default:
			return nil, fmt.Errorf("variable default %s not found on line %d", needle1, ln)
		}
	}
	return []byte(strings.Join(lines, "")), nil
}

func patchEnvVarBytes(content []byte, varName, newValue string) ([]byte, error) {
	lines := splitLinesPreserveEOL(content)
	envLineRe := regexp.MustCompile(`^(\s*(?:export\s+)?` + regexp.QuoteMeta(varName) + `\s*=\s*)(["']?)([^"'\r\n#]*?)(\s*(?:#.*)?)$`)
	patched := false
	for i, line := range lines {
		eol := ""
		body := line
		if strings.HasSuffix(body, "\r\n") {
			eol = "\r\n"
			body = body[:len(body)-2]
		} else if strings.HasSuffix(body, "\n") {
			eol = "\n"
			body = body[:len(body)-1]
		}
		if m := envLineRe.FindStringSubmatch(body); m != nil {
			quote := m[2]
			valPart := m[3]
			tail := m[4]
			closeQuote := ""
			if quote != "" && strings.HasSuffix(valPart, quote) {
				closeQuote = quote
			}
			lines[i] = m[1] + quote + newValue + closeQuote + tail + eol
			patched = true
			break
		}
	}
	if !patched {
		return nil, fmt.Errorf("env variable %s not found in .env file", varName)
	}
	return []byte(strings.Join(lines, "")), nil
}

func splitLinesPreserveEOL(b []byte) []string {
	var out []string
	start := 0
	for i := 0; i < len(b); i++ {
		if b[i] == '\n' {
			out = append(out, string(b[start:i+1]))
			start = i + 1
		}
	}
	if start < len(b) {
		out = append(out, string(b[start:]))
	}
	return out
}

// BuildUnifiedDiff produces a concise unified diff with 3 lines of context
// suitable for CLI preview, Discord embeds, and web UI inspection.
func BuildUnifiedDiff(path string, oldBytes, newBytes []byte) string {
	if bytes.Equal(oldBytes, newBytes) {
		return ""
	}
	oldLines := strings.Split(strings.TrimSuffix(string(oldBytes), "\n"), "\n")
	newLines := strings.Split(strings.TrimSuffix(string(newBytes), "\n"), "\n")

	var b strings.Builder
	fmt.Fprintf(&b, "--- a/%s\n+++ b/%s\n", filepath.Base(path), filepath.Base(path))

	maxLen := len(oldLines)
	if len(newLines) > maxLen {
		maxLen = len(newLines)
	}

	// Collect changed line indices (line-preserving surgical patches keep line count equal).
	var changed []int
	for i := 0; i < maxLen; i++ {
		ol, nl := "", ""
		if i < len(oldLines) {
			ol = oldLines[i]
		}
		if i < len(newLines) {
			nl = newLines[i]
		}
		if ol != nl {
			changed = append(changed, i)
		}
	}
	if len(changed) == 0 {
		return ""
	}

	// Group changed lines into hunks with 3 lines of context.
	const ctx = 3
	type hunk struct{ start, end int }
	var hunks []hunk
	for _, idx := range changed {
		s := idx - ctx
		if s < 0 {
			s = 0
		}
		e := idx + ctx
		if e >= maxLen {
			e = maxLen - 1
		}
		if len(hunks) > 0 && s <= hunks[len(hunks)-1].end+1 {
			hunks[len(hunks)-1].end = e
		} else {
			hunks = append(hunks, hunk{start: s, end: e})
		}
	}

	for _, h := range hunks {
		count := h.end - h.start + 1
		fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@\n", h.start+1, count, h.start+1, count)
		for i := h.start; i <= h.end; i++ {
			ol, nl := "", ""
			if i < len(oldLines) {
				ol = oldLines[i]
			}
			if i < len(newLines) {
				nl = newLines[i]
			}
			if ol == nl {
				fmt.Fprintf(&b, " %s\n", ol)
			} else {
				if i < len(oldLines) {
					fmt.Fprintf(&b, "-%s\n", ol)
				}
				if i < len(newLines) {
					fmt.Fprintf(&b, "+%s\n", nl)
				}
			}
		}
	}
	return b.String()
}
