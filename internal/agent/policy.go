package agent

// allowedFileExtensions defines the file extensions eligible for autonomous repair.
// It covers application source code, database migrations (.sql), configurations (.json, .yaml),
// frontend markup/styles (.html, .css), and documentation (.md).
var allowedFileExtensions = map[string]struct{}{
	".c":     {},
	".cjs":   {},
	".cpp":   {},
	".cs":    {},
	".css":   {},
	".go":    {},
	".h":     {},
	".html":  {},
	".java":  {},
	".js":    {},
	".json":  {},
	".jsx":   {},
	".kt":    {},
	".md":    {},
	".mjs":   {},
	".php":   {},
	".py":    {},
	".rb":    {},
	".rs":    {},
	".scala": {},
	".sql":   {},
	".swift": {},
	".ts":    {},
	".tsx":   {},
	".yaml":  {},
	".yml":   {},
}

// manifestFiles defines dependency and project manifest filenames.
var manifestFiles = map[string]struct{}{
	"build.gradle":     {},
	"build.gradle.kts": {},
	"Cargo.toml":       {},
	"composer.json":    {},
	"go.mod":           {},
	"package.json":     {},
	"pom.xml":          {},
	"pyproject.toml":   {},
	"requirements.txt": {},
}

// locklistFiles defines dependency lockfiles which receive higher diff size allowances.
var locklistFiles = map[string]struct{}{
	"Cargo.lock":        {},
	"composer.lock":     {},
	"go.sum":            {},
	"package-lock.json": {},
	"pnpm-lock.yaml":    {},
	"poetry.lock":       {},
	"yarn.lock":         {},
}

// blockedDirNames defines directory names skipped during workspace scanning.
// These are typical build caches, dependency trees, and package artifacts.
var blockedDirNames = map[string]struct{}{
	"__pycache__":   {},
	"build":         {},
	"coverage":      {},
	"dist":          {},
	"node_modules":  {},
	"target":        {},
	"vendor":        {},
}

// sandboxSystemPaths defines host OS paths mounted read-only into the bwrap sandbox.
var sandboxSystemPaths = []string{
	"/bin", "/sbin", "/lib", "/lib64", "/snap",
	"/etc/ssl", "/etc/ca-certificates", "/etc/pki",
	"/etc/resolv.conf", "/etc/hosts", "/etc/nsswitch.conf",
	"/etc/passwd", "/etc/group", "/etc/localtime",
	"/etc/alternatives", "/etc/maven",
}

// sandboxSystemPathGlobs defines versioned host config directories mounted read-only when present.
var sandboxSystemPathGlobs = []string{
	"/etc/java-*",
}

// sandboxBinPaths defines the default executable search path inside the bwrap sandbox.
var sandboxBinPaths = []string{
	"/usr/local/go/bin",
	"/usr/local/bin",
	"/usr/bin",
	"/bin",
	"/snap/bin",
}

type sandboxCacheMount struct {
	subdir  string
	dest    string
	envName string
}

// sandboxCaches defines dedicated host cache directories bound into the sandbox.
var sandboxCaches = []sandboxCacheMount{
	{"go-build", sandboxHome + "/.cache/go-build", "GOCACHE"},
	{"go-mod", sandboxHome + "/go/pkg/mod", "GOMODCACHE"},
	{"npm", sandboxHome + "/.cache/npm", "NPM_CONFIG_CACHE"},
	{"uv", sandboxHome + "/.cache/uv", "UV_CACHE_DIR"},
	{"m2", sandboxHome + "/.m2", ""},
}

// sandboxAuthEnvKeys defines host environment variables forwarded to the agent sandbox.
var sandboxAuthEnvKeys = []string{
	"OPENAI_API_KEY",
	"GEMINI_API_KEY",
	"GOOGLE_API_KEY",
	"SSL_CERT_FILE",
	"SSL_CERT_DIR",
}
