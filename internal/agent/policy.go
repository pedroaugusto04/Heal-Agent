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
