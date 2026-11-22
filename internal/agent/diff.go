package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"heal-agent/internal/domain"
)

const (
	maxChangedFiles         = 24
	maxSourceOrManifestSize = 128 << 10
	maxLockfileSize         = 4 << 20
	maxNonLockfileDiffBytes = 256 << 10
	maxTotalDiffBytes       = 6 << 20
)

type repairFile struct {
	digest [sha256.Size]byte
	mode   string
}

func collectRepairChanges(ctx context.Context, repo string, original map[string]repairFile) ([]domain.RepairChange, error) {
	diff := workspaceDiff{original: original, seen: make(map[string]bool)}
	err := fs.WalkDir(os.DirFS(repo), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		diff.entries++
		if diff.entries > 40000 {
			return errors.New("repair workspace contains too many entries")
		}
		if entry.IsDir() && skipRepairDir(entry.Name()) {
			return fs.SkipDir
		}
		if entry.IsDir() || !allowedRepairPath(name) {
			return nil
		}
		return diff.inspect(filepath.Join(repo, name), name, entry)
	})
	if err != nil {
		return nil, err
	}
	for name, file := range original {
		if (file.mode == "100644" || file.mode == "100755") && allowedRepairPath(name) && !diff.seen[name] {
			if err := diff.add(domain.RepairChange{Path: name, Mode: file.mode, Delete: true}); err != nil {
				return nil, err
			}
		}
	}
	slices.SortFunc(diff.changes, func(a, b domain.RepairChange) int { return strings.Compare(a.Path, b.Path) })
	return diff.changes, nil
}

type workspaceDiff struct {
	original         map[string]repairFile
	seen             map[string]bool
	changes          []domain.RepairChange
	totalBytes       int
	nonLockfileBytes int
	entries          int
}

func (d *workspaceDiff) inspect(filename, name string, entry fs.DirEntry) error {
	previous, existed := d.original[name]
	if existed && (previous.mode == "" || previous.mode == "040000") {
		return fmt.Errorf("repair replaces an unsupported repository entry: %s", name)
	}
	if !entry.Type().IsRegular() {
		return fmt.Errorf("repair creates a non-regular file: %s", name)
	}
	d.seen[name] = true
	info, err := entry.Info()
	if err != nil {
		return err
	}
	fileLimit := int64(maxSourceOrManifestSize)
	if isLockfile(name) {
		fileLimit = maxLockfileSize
	}
	if info.Size() > fileLimit {
		if !existed || info.Size() > 256<<20 {
			return fmt.Errorf("repair file is too large: %s", name)
		}
		return checkLargeUnmodifiedFile(filename, previous, info.Mode(), fileLimit)
	}
	data, err := os.ReadFile(filename)
	if err != nil {
		return err
	}
	current := repairFile{digest: sha256.Sum256(data), mode: gitFileMode(info.Mode())}
	if current == previous {
		return nil
	}
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return fmt.Errorf("repair file must be UTF-8 text: %s", name)
	}
	return d.add(domain.RepairChange{Path: name, Mode: current.mode, Content: string(data)})
}

func checkLargeUnmodifiedFile(filename string, previous repairFile, mode fs.FileMode, limit int64) error {
	file, err := os.Open(filename)
	if err != nil {
		return err
	}
	hash := sha256.New()
	_, err = io.Copy(hash, file)
	if err := errors.Join(err, file.Close()); err != nil {
		return err
	}
	if previous.digest != [sha256.Size]byte(hash.Sum(nil)) || previous.mode != gitFileMode(mode) {
		return fmt.Errorf("repair modifies a file larger than %d bytes", limit)
	}
	return nil
}

func (d *workspaceDiff) add(change domain.RepairChange) error {
	size := len(change.Content)
	d.totalBytes += size
	if !isLockfile(change.Path) {
		d.nonLockfileBytes += size
	}
	if len(d.changes) >= maxChangedFiles || d.totalBytes > maxTotalDiffBytes || d.nonLockfileBytes > maxNonLockfileDiffBytes {
		return errors.New("repair changes exceed the file count or byte limit")
	}
	d.changes = append(d.changes, change)
	return nil
}

func checkRepairBase(original, base map[string]repairFile, changes []domain.RepairChange) error {
	for _, change := range changes {
		before, existed := original[change.Path]
		current, exists := base[change.Path]
		if before != current || existed != exists {
			return fmt.Errorf("the proposed path differs between the target revision and the PR base: %s", change.Path)
		}
		for parent := path.Dir(change.Path); parent != "."; parent = path.Dir(parent) {
			if original[parent] != base[parent] {
				return fmt.Errorf("the proposed path has an incompatible parent on the PR base: %s", parent)
			}
		}
	}
	return nil
}

func gitFileMode(mode fs.FileMode) string {
	if mode&0100 != 0 {
		return "100755"
	}
	return "100644"
}

func skipRepairDir(name string) bool {
	if strings.HasPrefix(name, ".") && name != "." {
		return true
	}
	_, blocked := blockedDirNames[name]
	return blocked
}

func allowedRepairPath(name string) bool {
	if !validArchivePath(name) {
		return false
	}
	for part := range strings.SplitSeq(name, "/") {
		if skipRepairDir(part) {
			return false
		}
	}
	base := path.Base(name)
	lowerBase := strings.ToLower(base)
	if strings.HasPrefix(lowerBase, "dockerfile") ||
		(strings.HasPrefix(lowerBase, "compose") && (strings.HasSuffix(lowerBase, ".yaml") || strings.HasSuffix(lowerBase, ".yml"))) ||
		(strings.HasPrefix(lowerBase, "docker-compose") && (strings.HasSuffix(lowerBase, ".yaml") || strings.HasSuffix(lowerBase, ".yml"))) {
		return false
	}
	if isManifest(base) || isLockfile(base) {
		return true
	}
	_, allowed := allowedFileExtensions[path.Ext(name)]
	return allowed
}

func isManifest(name string) bool {
	_, ok := manifestFiles[path.Base(name)]
	return ok
}

func isLockfile(name string) bool {
	_, ok := locklistFiles[path.Base(name)]
	return ok
}
