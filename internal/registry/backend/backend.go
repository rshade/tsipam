// Package backend selects and opens a registry store from a registry URL.
package backend

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/rshade/tsipam/internal/diagnostics"
	"github.com/rshade/tsipam/internal/registry"
	"github.com/rshade/tsipam/internal/registry/hujsonstore"
	"github.com/rshade/tsipam/internal/registry/sqlitestore"
)

const (
	schemeFile   = "file"
	schemeSQLite = "sqlite"
)

// errInvalidURL does not echo the URL: it may hold another system's
// credentials.
var errInvalidURL = errors.New("registry URL must be file://<directory> or sqlite://<path>")

// Selector names one registry storage location.
type Selector struct {
	scheme string
	path   string
}

// File selects the directory dir of HuJSON registry files.
func File(dir string) Selector {
	return Selector{scheme: schemeFile, path: dir}
}

// Parse reads a registry URL. Everything after "://" is the path, verbatim: a
// URL parser would read "./x" as a host and mangle a Windows path.
func Parse(raw string) (Selector, error) {
	scheme, path, found := strings.Cut(raw, "://")
	if !found || path == "" || (scheme != schemeFile && scheme != schemeSQLite) {
		return Selector{}, errInvalidURL
	}
	return Selector{scheme: scheme, path: path}, nil
}

// Open returns the selected store. It does not touch storage. A store that
// holds resources also implements [io.Closer].
func Open(selector Selector, logger diagnostics.Logger) (registry.Store, error) {
	switch selector.scheme {
	case schemeFile:
		return hujsonstore.New(selector.path, logger), nil
	case schemeSQLite:
		return sqlitestore.Open(selector.path, logger)
	default:
		return nil, fmt.Errorf("unknown registry scheme %q", selector.scheme)
	}
}

// Owns reports whether writing a file at path, by renaming another over it,
// would replace a file the selected registry keeps. Beside a file registry
// that is the registry file of any tailnet or its lock, and for SQLite the
// database or one of its sidecar files, as SQLite names them from the opened
// path or from the file it leads to. A rename replaces the directory entry it is given, even a symlink, so
// both the entry and the file a symlinked one leads to are protected. Entries
// compare by identity, so another spelling, a symlinked directory, or a
// case-insensitive filesystem names the same one.
func (s Selector) Owns(path string) bool {
	output := entryPath(path)
	if s.scheme == schemeSQLite {
		return s.ownsDatabaseFile(output)
	}
	return s.ownsRegistryFile(output)
}

// ownsDatabaseFile protects the database and its sidecars. Whether SQLite
// names the sidecars from the path it was given or from the file a symlinked
// one leads to, both are protected.
func (s Selector) ownsDatabaseFile(output string) bool {
	database, err := filepath.Abs(s.path)
	if err != nil {
		database = filepath.Clean(s.path)
	}
	bases := []string{database}
	if resolved, resolveErr := filepath.EvalSymlinks(database); resolveErr == nil {
		bases = append(bases, resolved)
	}
	for _, base := range bases {
		for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
			if protects(output, base+suffix) {
				return true
			}
		}
	}
	return false
}

// ownsRegistryFile protects every registry-shaped name in the registry
// directory, written or not, and the file each existing one leads to.
func (s Selector) ownsRegistryFile(output string) bool {
	// The directory is where entries live, so it resolves fully, as the
	// output's own directory does.
	dir := entryPath(s.path)
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	if sameEntry(filepath.Dir(output), dir) && registryName(filepath.Base(output)) {
		return true
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if registryName(entry.Name()) && protects(output, filepath.Join(dir, entry.Name())) {
			return true
		}
	}
	return false
}

// registryName reports a registry file or lock name, in any case.
func registryName(name string) bool {
	name = strings.ToLower(name)
	return strings.HasSuffix(name, hujsonstore.FileSuffix) || strings.HasSuffix(name, hujsonstore.FileSuffix+".lock")
}

// protects reports whether output is kept's directory entry, or the file a
// symlink at kept leads to.
func protects(output, kept string) bool {
	if sameEntry(output, entryPath(kept)) {
		return true
	}
	target, err := filepath.EvalSymlinks(kept)
	return err == nil && sameEntry(output, entryPath(target))
}

// entryPath names the directory entry path stands for: absolute, with its
// directories' symlinks resolved, and its last element as given.
func entryPath(path string) string {
	absolute, err := filepath.Abs(path)
	if err != nil {
		absolute = filepath.Clean(path)
	}
	if dir, dirErr := filepath.EvalSymlinks(filepath.Dir(absolute)); dirErr == nil {
		return filepath.Join(dir, filepath.Base(absolute))
	}
	return absolute
}

// sameEntry compares two entry paths, by identity when both exist.
func sameEntry(left, right string) bool {
	if left == right {
		return true
	}
	leftInfo, leftErr := os.Lstat(left)
	rightInfo, rightErr := os.Lstat(right)
	return leftErr == nil && rightErr == nil && os.SameFile(leftInfo, rightInfo)
}

// Locations returns the filesystem names that identify the selected registry
// of tailnet, for a sanitizer to redact.
func (s Selector) Locations(tailnet string) []string {
	if s.scheme == schemeSQLite {
		return []string{s.path, filepath.Base(s.path)}
	}
	return []string{s.path, hujsonstore.Path(s.path, tailnet), hujsonstore.FileName(tailnet)}
}
