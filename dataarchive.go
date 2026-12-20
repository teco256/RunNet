package main

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Port of data_archive.py: a timestamped .tar.gz of data/ under archives/
// every 12 hours, skipping the derived avatar cache and backups/, pruning
// to the newest ARCHIVE_KEEP archives after each successful run.

const archArchiveInterval = 12 * time.Hour

// Paths under data/ that need no backup (python ARCHIVE_SKIP).
var archSkipPrefixes = []string{"data/cdn/avatar", "data/backups"}

// arch_keepCount mirrors _keep_count(): ARCHIVE_KEEP env, default 5,
// invalid -> warn and 5, negative clamped to 0 (= keep all). Python reads
// the env once at import; Go reads it per run, so the startup env applies.
func arch_keepCount() int {
	raw, present := os.LookupEnv("ARCHIVE_KEEP")
	if !present {
		raw = "5"
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 5
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Ignoring invalid ARCHIVE_KEEP='%s'; keeping 5\n", raw)
		return 5
	}
	if n < 0 {
		return 0
	}
	return n
}

func arch_shouldSkip(name string) bool {
	name = strings.TrimRight(name, "/")
	for _, prefix := range archSkipPrefixes {
		if name == prefix || strings.HasPrefix(name, prefix+"/") {
			return true
		}
	}
	return false
}

// arch_pruneArchives deletes all but the newest ARCHIVE_KEEP archives and
// returns the removed paths (python returns [] when keeping everything).
func arch_pruneArchives() []string {
	keep := arch_keepCount()
	if keep <= 0 {
		return []string{}
	}
	entries, err := os.ReadDir(ArchivesDir)
	if err != nil {
		return []string{}
	}
	names := []string{}
	for _, e := range entries {
		if matched, _ := filepath.Match("data-*.tar.gz", e.Name()); matched {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	if len(names) <= keep {
		return []string{}
	}
	stale := names[:len(names)-keep]
	removed := []string{}
	for _, name := range stale {
		path := filepath.Join(ArchivesDir, name)
		if err := os.Remove(path); err != nil {
			fmt.Fprintf(os.Stderr, "Could not prune archive %s: %v\n", path, err)
			continue
		}
		removed = append(removed, path)
	}
	return removed
}

// arch_writeTar walks DataDir (filepath.Walk visits entries in lexical
// order) adding each member as "data/...".
func arch_writeTar(tw *tar.Writer) error {
	parent := filepath.Dir(DataDir)
	return filepath.Walk(DataDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(parent, path)
		if err != nil {
			return err
		}
		arcname := filepath.ToSlash(rel)
		if arch_shouldSkip(arcname) {
			if info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		var link string
		if info.Mode()&os.ModeSymlink != 0 {
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			link = target
		}
		header, err := tar.FileInfoHeader(info, link)
		if err != nil {
			return err
		}
		header.Name = arcname
		if err := tw.WriteHeader(header); err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(tw, f)
		_ = f.Close()
		return copyErr
	})
}

// arch_archiveData is python archive_data with an explicit error:
// ("", false, nil) when there is no data directory, ("", false, err) on
// failure (tmp removed, like python's except path), (target, true, nil)
// on success.
func arch_archiveData() (string, bool, error) {
	if _, err := os.Stat(DataDir); err != nil {
		return "", false, nil
	}
	if err := os.MkdirAll(ArchivesDir, 0o755); err != nil {
		return "", false, err
	}
	stamp := Strftime(NowUTC(), "%Y%m%d-%H%M%S")
	target := filepath.Join(ArchivesDir, fmt.Sprintf("data-%s.tar.gz", stamp))
	// python: target.with_suffix(...) on "data-<stamp>.tar.gz" -> append ".tmp".
	tmp := target + ".tmp"

	tmpFile, err := os.Create(tmp)
	if err != nil {
		return "", false, err
	}
	gzWriter := gzip.NewWriter(tmpFile)
	tarWriter := tar.NewWriter(gzWriter)

	walkErr := arch_writeTar(tarWriter)
	tarErr := tarWriter.Close()
	gzErr := gzWriter.Close()
	fileErr := tmpFile.Close()
	for _, e := range []error{walkErr, tarErr, gzErr, fileErr} {
		if e != nil {
			_ = os.Remove(tmp)
			return "", false, e
		}
	}
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		return "", false, err
	}

	fmt.Printf("Archived %s to %s\n", DataDir, target)
	_ = arch_pruneArchives()
	return target, true, nil
}

// ArchiveData writes one timestamped tar.gz of data/ and returns its path,
// or ("", false) when there is no data directory (or the write failed;
// StartArchiveLoop surfaces failures via the internal helper).
func ArchiveData() (string, bool) {
	path, ok, _ := arch_archiveData()
	return path, ok
}

// StartArchiveLoop archives immediately, then every 12 hours until ctx is
// done (python _archive_loop with a stop event).
func StartArchiveLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		if _, _, err := arch_archiveData(); err != nil {
			fmt.Fprintf(os.Stderr, "Data archive failed: %v\n", err)
		}
		timer := time.NewTimer(archArchiveInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}
