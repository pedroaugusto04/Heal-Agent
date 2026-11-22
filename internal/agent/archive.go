package agent

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

func unpackRepairArchive(repo string, archive []byte, entries map[string]repairFile) (err error) {
	compressed, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, compressed.Close()) }()
	const maxUnpacked = 1024 << 20
	limited := &io.LimitedReader{R: compressed, N: maxUnpacked + 1}
	tarball := tar.NewReader(limited)
	var root string
	for count := 0; count <= 50000; count++ {
		header, err := tarball.Next()
		if errors.Is(err, io.EOF) && limited.N > 0 && root != "" {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read repository archive: %w", err)
		}
		if header.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		top, relative, _ := strings.Cut(strings.TrimSuffix(header.Name, "/"), "/")
		if root == "" {
			root = top
		}
		if top != root || top == "" || top == "." || top == ".." {
			return errors.New("invalid repository archive root")
		}
		if relative == "" && header.Typeflag == tar.TypeDir {
			continue
		}
		if !validArchivePath(relative) {
			return errors.New("invalid path in repository archive")
		}
		if isGitInternalPath(relative) {
			if err := unpackGitInternalEntry(repo, relative, header, tarball); err != nil {
				return err
			}
			continue
		}
		if header.Typeflag == tar.TypeDir {
			entries[relative] = repairFile{mode: "040000"}
			continue
		}
		if (header.Typeflag != tar.TypeReg && header.Typeflag != tar.TypeRegA) || ignoredArchivePath(relative) {
			entries[relative] = repairFile{}
			continue
		}
		file, err := readRepairArchiveFile(repo, relative, header, tarball)
		if err != nil {
			return err
		}
		entries[relative] = file
	}
	return errors.New("repository archive exceeds the entry limit")
}

func isGitInternalPath(name string) bool {
	return name == ".git" || strings.HasPrefix(name, ".git/")
}

func unpackGitInternalEntry(repo, relative string, header *tar.Header, contents io.Reader) error {
	if repo == "" || relative == ".git/hooks" || strings.HasPrefix(relative, ".git/hooks/") {
		return nil
	}
	target := filepath.Join(repo, filepath.FromSlash(relative))
	if header.Typeflag == tar.TypeDir {
		return os.MkdirAll(target, 0755)
	}
	if header.Typeflag != tar.TypeReg && header.Typeflag != tar.TypeRegA {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
		return err
	}
	file, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	_, copyErr := io.CopyN(file, contents, header.Size)
	return errors.Join(copyErr, file.Close())
}

func validArchivePath(name string) bool {
	return filepath.IsLocal(name) && path.Clean(name) == name && name != "." && !strings.Contains(name, "\\")
}

func ignoredArchivePath(name string) bool {
	for part := range strings.SplitSeq(name, "/") {
		lower := strings.ToLower(part)
		if lower == ".git" || lower == ".codex" || lower == ".agents" || lower == ".gemini" ||
			lower == ".env" || strings.HasPrefix(lower, ".env.") {
			return true
		}
	}
	return false
}

func readRepairArchiveFile(repo, name string, header *tar.Header, contents io.Reader) (_ repairFile, err error) {
	mode := os.FileMode(0644 | (header.Mode & 0111))
	hash := sha256.New()
	if repo == "" {
		_, err := io.CopyN(hash, contents, header.Size)
		return repairFile{digest: [sha256.Size]byte(hash.Sum(nil)), mode: gitFileMode(mode)}, err
	}
	target := filepath.Join(repo, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
		return repairFile{}, err
	}
	file, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return repairFile{}, err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	if _, err := io.CopyN(io.MultiWriter(file, hash), contents, header.Size); err != nil {
		return repairFile{}, err
	}
	return repairFile{digest: [sha256.Size]byte(hash.Sum(nil)), mode: gitFileMode(mode)}, nil
}
